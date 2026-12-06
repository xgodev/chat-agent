// Package refresh keeps the pasted logins the bot renews itself: the tenant's kinds with a
// TokenRefresh.
//
// A refresh token may be single use (renewing hands a new one and the old one is refused from
// then on), and the pasted login may be the person's own browser session, which renews it too.
// So the login is renewed once right when it is saved (the bot then keeps a refresh token
// nobody else has), the new refresh token is stored after every renewal, and only one renewal
// per user and kind runs at a time.
package refresh

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
)

// RefusalChars is how much of a refused answer goes to the log.
const RefusalChars = 200

type store struct {
	inner  credential.Repository
	kinds  map[string]entity.TokenRefresh
	client *http.Client
	now    func() time.Time
	locks  sync.Map
}

// New returns inner that also renews the kinds with a TokenRefresh, handing only their access
// token, renewed Margin seconds before it expires; inner itself when no kind has one.
//
// A refused renewal of an expired login means no token (a NotFound error: the agent then shows
// how to paste one again); while the endpoint does not answer, the saved token is kept, as it
// may still be valid.
func New(inner credential.Repository, kinds map[string]entity.CredentialKind, client *http.Client) credential.Repository {
	renewed := map[string]entity.TokenRefresh{}
	for name, kind := range kinds {
		if kind.Refresh != nil {
			renewed[name] = *kind.Refresh
		}
	}
	if len(renewed) == 0 {
		return inner
	}
	return &store{inner: inner, kinds: renewed, client: client, now: time.Now}
}

func (s *store) lock(user, kind string) func() {
	mutex, _ := s.locks.LoadOrStore(user+"\x00"+kind, &sync.Mutex{})
	mutex.(*sync.Mutex).Lock()
	return mutex.(*sync.Mutex).Unlock
}

// Get returns the access token of a refresh kind; any other kind straight from the store.
func (s *store) Get(ctx context.Context, user, kind string) (string, error) {
	if _, ok := s.kinds[kind]; !ok {
		return s.inner.Get(ctx, user, kind)
	}
	defer s.lock(user, kind)()
	raw, err := s.inner.Get(ctx, user, kind)
	if err != nil {
		return "", err
	}
	var data any
	_ = json.Unmarshal([]byte(raw), &data)
	saved := entity.Login(data)
	if saved == nil {
		return raw, nil
	}
	token := saved["access_token"].(string)
	expiresAt, timed := saved["expires_at"].(float64)
	refreshToken, _ := saved["refresh_token"].(string)
	now := float64(s.now().Unix())
	if refreshToken == "" || !timed || expiresAt-float64(s.kinds[kind].Margin) > now {
		return token, nil
	}
	login, answered := s.renew(ctx, kind, refreshToken)
	switch {
	case !answered:
		return token, nil
	case login == nil && expiresAt > now:
		return token, nil
	case login == nil:
		return "", errors.NotFoundf("%s token expired", kind)
	}
	if err := s.inner.Save(ctx, user, kind, s.stored(merge(saved, login))); err != nil {
		return "", err
	}
	return login["access_token"].(string), nil
}

// Save stores the login pasted for a refresh kind, renewed once when OnSave; any other kind as
// it is.
func (s *store) Save(ctx context.Context, user, kind, token string) error {
	refresh, ok := s.kinds[kind]
	if !ok {
		return s.inner.Save(ctx, user, kind, token)
	}
	login := refresh.Parse(token)
	if login == nil {
		login = map[string]any{"access_token": strings.TrimSpace(token)}
	}
	defer s.lock(user, kind)()
	if refreshToken, _ := login["refresh_token"].(string); refresh.OnSave && refreshToken != "" {
		renewed, _ := s.renew(ctx, kind, refreshToken)
		login = merge(login, renewed)
	}
	return s.inner.Save(ctx, user, kind, s.stored(login))
}

// stored returns login as stored: with when it expires, from expires_in.
func (s *store) stored(login map[string]any) string {
	data := merge(login, nil)
	delete(data, "expires_at")
	if seconds, err := strconv.ParseFloat(fmt.Sprint(data["expires_in"]), 64); err == nil {
		data["expires_at"] = s.now().Unix() + int64(seconds)
	}
	content, _ := json.Marshal(data)
	return string(content)
}

// renew returns the renewed login, nil when refused; answered is false when the endpoint
// failed. It never logs a token.
func (s *store) renew(ctx context.Context, kind, refreshToken string) (map[string]any, bool) {
	logger := log.FromContext(ctx)
	refresh := s.kinds[kind]
	body := refresh.Filled(refreshToken)
	content, _ := json.Marshal(body)
	contentType := "application/json"
	if refresh.Form {
		form := url.Values{}
		for key, value := range body {
			form.Set(key, fmt.Sprint(value))
		}
		content, contentType = []byte(form.Encode()), "application/x-www-form-urlencoded"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, refresh.URL, bytes.NewReader(content))
	if err == nil {
		request.Header.Set("Content-Type", contentType)
		var response *http.Response
		if response, err = s.client.Do(request); err == nil {
			defer func() { _ = response.Body.Close() }()
			return s.answer(ctx, kind, response)
		}
	}
	logger.Warnf("%s refresh failed: %T", kind, err)
	return nil, false
}

func (s *store) answer(ctx context.Context, kind string, response *http.Response) (map[string]any, bool) {
	logger := log.FromContext(ctx)
	content, _ := io.ReadAll(response.Body)
	if response.StatusCode >= http.StatusInternalServerError {
		logger.Warnf("%s refresh: HTTP %d", kind, response.StatusCode)
		return nil, false
	}
	if response.StatusCode >= http.StatusBadRequest {
		logger.Warnf("%s refresh: refused HTTP %d: %s", kind, response.StatusCode, content[:min(len(content), RefusalChars)])
		return nil, true
	}
	var answer any
	_ = json.Unmarshal(content, &answer)
	login := s.kinds[kind].Renewed(answer)
	if login == nil {
		logger.Warnf("%s refresh: answer without a login", kind)
		return nil, false
	}
	return login, true
}

func merge(base, over map[string]any) map[string]any {
	merged := make(map[string]any, len(base)+len(over))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range over {
		merged[key] = value
	}
	return merged
}
