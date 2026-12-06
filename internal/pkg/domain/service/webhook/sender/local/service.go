// Package local issues the webhook tokens in the credentials store and posts through the
// replier.
//
// A token is <system>.<secret>; the store keeps only the sha256 of the secret and who issued
// it, so issuing again replaces the old token. A person is reached by email through the direct
// message space recorded by RememberDM, because the chat API with app auth cannot find a
// direct message by email. Each message posted goes to the outbox, so the next question in
// that chat knows what the bot sent there.
package local

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/outbox"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// TokenKind is the credentials kind of a system's token; the "user" is the system name.
const TokenKind = "webhook"

// DMKind is the credentials kind of a person's direct message space with the bot.
const DMKind = "dm"

// spacePrefix starts the name of a chat space.
const spacePrefix = "spaces/"

// secretBytes is the size of a token's secret.
const secretBytes = 32

// System is a system name: it is part of the token, before the dot.
var System = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

type stored struct {
	SHA256 string `json:"sha256"`
	By     string `json:"by"`
}

type service struct {
	credentials credential.Repository
	replier     replier.Replier
	outbox      outbox.Repository
	newSecret   func() string
	mu          sync.Mutex
	knownDMs    map[string]string
}

// New provides the sender.
// @Provide(index=0)
func New(credentials credential.Repository, replies replier.Replier, sent outbox.Repository) sender.Sender {
	return NewWith(credentials, replies, sent, newSecret)
}

// NewWith returns the sender with newSecret making the secrets; a nil outbox keeps nothing.
func NewWith(credentials credential.Repository, replies replier.Replier, sent outbox.Repository,
	newSecret func() string) sender.Sender {
	return &service{credentials: credentials, replier: replies, outbox: sent, newSecret: newSecret,
		knownDMs: map[string]string{}}
}

func newSecret() string {
	secret := make([]byte, secretBytes)
	_, _ = rand.Read(secret)
	return base64.RawURLEncoding.EncodeToString(secret)
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func checkSystem(system string) error {
	if !System.MatchString(system) {
		return errors.NewBadRequest(nil, "invalid system "+system)
	}
	return nil
}

// Issue makes the token of system, replacing the one it had, and keeps only its digest.
func (s *service) Issue(ctx context.Context, system, creator string) (string, error) {
	if err := checkSystem(system); err != nil {
		return "", err
	}
	secret := s.newSecret()
	if err := s.store(ctx, system, digest(secret), creator); err != nil {
		return "", err
	}
	log.FromContext(ctx).Infof("webhook token issued system=%s by=%s", system, creator)
	return system + "." + secret, nil
}

// Revoke turns off the token of system.
func (s *service) Revoke(ctx context.Context, system, by string) error {
	if err := checkSystem(system); err != nil {
		return err
	}
	if err := s.store(ctx, system, "", by); err != nil {
		return err
	}
	log.FromContext(ctx).Infof("webhook token revoked system=%s by=%s", system, by)
	return nil
}

// Send posts text to a space or a person for the system that owns token.
func (s *service) Send(ctx context.Context, token, to, text string) (string, error) {
	system, err := s.system(ctx, token)
	if err != nil {
		return "", err
	}
	return s.post(ctx, "system="+system, to, text)
}

// Forward posts text to a space or a person on behalf of requester, who is named in it.
func (s *service) Forward(ctx context.Context, requester, to, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.NewNotValid(nil, "empty text")
	}
	return s.post(ctx, "requester="+requester, to, "*Message from "+requester+"*:\n"+text)
}

func (s *service) post(ctx context.Context, origin, to, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.NewNotValid(nil, "empty text")
	}
	space, err := s.space(ctx, to)
	if err != nil {
		return "", err
	}
	message, err := s.replier.Post(ctx, space, "", text, nil)
	if err != nil {
		log.FromContext(ctx).Warnf("webhook refused %s to=%s: %s", origin, to, err.Error())
		return "", errors.NewInternal(err, "")
	}
	log.FromContext(ctx).Infof("webhook sent %s to=%s message=%s", origin, to, message)
	s.keep(ctx, space, text)
	return message, nil
}

// keep adds text to the outbox; the message is already posted, so a failure only costs its
// context.
func (s *service) keep(ctx context.Context, space, text string) {
	if s.outbox == nil {
		return
	}
	if err := s.outbox.Add(ctx, space, text); err != nil {
		log.FromContext(ctx).WithError(err).Errorf("outbox write failed space=%s", space)
	}
}

// RememberDM records space as the direct message space of user; a failure is only logged.
func (s *service) RememberDM(ctx context.Context, user, space string) {
	user = strings.ToLower(user)
	s.mu.Lock()
	known := s.knownDMs[user] == space
	s.mu.Unlock()
	if known {
		return
	}
	saved, err := s.credentials.Get(ctx, user, DMKind)
	if errors.IsNotFound(err) || (err == nil && saved != space) {
		err = s.credentials.Save(ctx, user, DMKind, space)
	}
	if err != nil {
		log.FromContext(ctx).WithError(err).Errorf("dm record failed")
		return
	}
	s.mu.Lock()
	s.knownDMs[user] = space
	s.mu.Unlock()
}

func (s *service) store(ctx context.Context, system, sum, by string) error {
	payload, _ := json.Marshal(stored{SHA256: sum, By: by})
	return s.credentials.Save(ctx, system, TokenKind, string(payload))
}

func (s *service) system(ctx context.Context, token string) (string, error) {
	system, secret, _ := strings.Cut(token, ".")
	if secret == "" || !System.MatchString(system) {
		return "", errors.Unauthorizedf("invalid token")
	}
	saved, err := s.credentials.Get(ctx, system, TokenKind)
	if err != nil && !errors.IsNotFound(err) {
		return "", err
	}
	var expected stored
	_ = json.Unmarshal([]byte(saved), &expected)
	if expected.SHA256 == "" ||
		subtle.ConstantTimeCompare([]byte(expected.SHA256), []byte(digest(secret))) != 1 {
		return "", errors.Unauthorizedf("invalid token")
	}
	return system, nil
}

func (s *service) space(ctx context.Context, to string) (string, error) {
	if strings.HasPrefix(to, spacePrefix) {
		return to, nil
	}
	if !strings.Contains(to, "@") {
		return "", errors.NewNotValid(nil, "'to' must be spaces/... or an email")
	}
	space, err := s.credentials.Get(ctx, strings.ToLower(to), DMKind)
	if errors.IsNotFound(err) {
		return "", errors.NewNotFound(nil, to)
	}
	return space, err
}
