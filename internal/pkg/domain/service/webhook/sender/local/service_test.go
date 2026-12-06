package local

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	credentials "github.com/xgodev/chat-agent/internal/pkg/datastore/credential/memory"
	outboxes "github.com/xgodev/chat-agent/internal/pkg/datastore/outbox/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/outbox"
)

// store is the memory credential store with failures on demand.
type store struct {
	credential.Repository
	getErr, saveErr error
	gets            int
}

func (s *store) Get(ctx context.Context, user, kind string) (string, error) {
	s.gets++
	if s.getErr != nil {
		return "", s.getErr
	}
	return s.Repository.Get(ctx, user, kind)
}

func (s *store) Save(ctx context.Context, user, kind, token string) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	return s.Repository.Save(ctx, user, kind, token)
}

type post struct{ space, thread, text string }

type fakeReplier struct {
	posts []post
	err   error
}

func (r *fakeReplier) Post(_ context.Context, space, thread, text string, _ []entity.Button) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	r.posts = append(r.posts, post{space, thread, text})
	return space + "/messages/1", nil
}

func (*fakeReplier) Update(context.Context, string, entity.Update) error { return nil }

type failingOutbox struct{ outbox.Repository }

func (failingOutbox) Add(context.Context, string, string) error { return errors.New("full") }

type fixture struct {
	store   *store
	replier *fakeReplier
	outbox  outbox.Repository
	ctx     context.Context
}

func setup() (*fixture, *service) {
	f := &fixture{
		store:   &store{Repository: credentials.New()},
		replier: &fakeReplier{},
		outbox:  outboxes.New(),
		ctx:     context.Background(),
	}
	s := NewWith(f.store, f.replier, f.outbox, func() string { return "secret" }).(*service)
	return f, s
}

func TestIssueAndSend(t *testing.T) {
	f, s := setup()
	token, err := s.Issue(f.ctx, "alerts", "ana@example.com")
	require.NoError(t, err)
	assert.Equal(t, "alerts.secret", token)

	message, err := s.Send(f.ctx, token, "spaces/a", "disk full")
	require.NoError(t, err)
	assert.Equal(t, "spaces/a/messages/1", message)
	assert.Equal(t, []post{{"spaces/a", "", "disk full"}}, f.replier.posts)
	sent, _ := f.outbox.Take(f.ctx, "spaces/a")
	assert.Equal(t, []string{"disk full"}, sent)
}

func TestIssueBadSystem(t *testing.T) {
	f, s := setup()
	_, err := s.Issue(f.ctx, "Bad System", "ana")
	assert.True(t, errors.IsBadRequest(err))
	assert.True(t, errors.IsBadRequest(s.Revoke(f.ctx, "-x", "ana")))
}

func TestStoreFailure(t *testing.T) {
	f, s := setup()
	f.store.saveErr = errors.NewServiceUnavailable(nil, "down")
	_, err := s.Issue(f.ctx, "alerts", "ana")
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.True(t, errors.IsServiceUnavailable(s.Revoke(f.ctx, "alerts", "ana")))
}

func TestRevoke(t *testing.T) {
	f, s := setup()
	token, _ := s.Issue(f.ctx, "alerts", "ana")
	require.NoError(t, s.Revoke(f.ctx, "alerts", "ana"))
	_, err := s.Send(f.ctx, token, "spaces/a", "hi")
	assert.True(t, errors.IsUnauthorized(err))
}

func TestSendBadToken(t *testing.T) {
	f, s := setup()
	_, _ = s.Issue(f.ctx, "alerts", "ana")
	for _, token := range []string{"", "alerts", "alerts.", "Bad.secret", "alerts.other", "unknown.secret"} {
		_, err := s.Send(f.ctx, token, "spaces/a", "hi")
		assert.True(t, errors.IsUnauthorized(err), token)
	}
	f.store.getErr = errors.NewServiceUnavailable(nil, "down")
	_, err := s.Send(f.ctx, "alerts.secret", "spaces/a", "hi")
	assert.True(t, errors.IsServiceUnavailable(err))
}

func TestSendInvalid(t *testing.T) {
	f, s := setup()
	token, _ := s.Issue(f.ctx, "alerts", "ana")
	_, err := s.Send(f.ctx, token, "spaces/a", "  ")
	assert.True(t, errors.IsNotValid(err))
	_, err = s.Send(f.ctx, token, "nobody", "hi")
	assert.True(t, errors.IsNotValid(err))
	_, err = s.Send(f.ctx, token, "bob@example.com", "hi")
	assert.True(t, errors.IsNotFound(err))
}

func TestSendRefused(t *testing.T) {
	f, s := setup()
	token, _ := s.Issue(f.ctx, "alerts", "ana")
	f.replier.err = errors.New("403")
	_, err := s.Send(f.ctx, token, "spaces/a", "hi")
	assert.True(t, errors.IsInternal(err))
	assert.Contains(t, err.Error(), "403")
}

func TestOutboxOptional(t *testing.T) {
	f, _ := setup()
	s := NewWith(f.store, f.replier, nil, func() string { return "secret" })
	token, _ := s.Issue(f.ctx, "alerts", "ana")
	_, err := s.Send(f.ctx, token, "spaces/a", "hi")
	require.NoError(t, err)

	s = NewWith(f.store, f.replier, failingOutbox{}, func() string { return "secret" })
	_, err = s.Send(f.ctx, token, "spaces/a", "hi")
	require.NoError(t, err)
}

func TestRememberDMAndForward(t *testing.T) {
	f, s := setup()
	s.RememberDM(f.ctx, "Bob@Example.com", "spaces/dm1")
	gets := f.store.gets
	s.RememberDM(f.ctx, "bob@example.com", "spaces/dm1")
	assert.Equal(t, gets, f.store.gets, "a known space is not read again")

	message, err := s.Forward(f.ctx, "ana@example.com", "BOB@example.com", "lunch?")
	require.NoError(t, err)
	assert.Equal(t, "spaces/dm1/messages/1", message)
	assert.Equal(t, "*Message from ana@example.com*:\nlunch?", f.replier.posts[0].text)

	_, err = s.Forward(f.ctx, "ana", "bob@example.com", " ")
	assert.True(t, errors.IsNotValid(err))

	s.RememberDM(f.ctx, "bob@example.com", "spaces/dm2")
	saved, _ := f.store.Get(f.ctx, "bob@example.com", DMKind)
	assert.Equal(t, "spaces/dm2", saved)

	other := NewWith(f.store, f.replier, nil, newSecret).(*service)
	other.RememberDM(f.ctx, "bob@example.com", "spaces/dm2")
	assert.Equal(t, "spaces/dm2", other.knownDMs["bob@example.com"])
}

func TestRememberDMFailure(t *testing.T) {
	f, s := setup()
	f.store.getErr = errors.New("down")
	s.RememberDM(f.ctx, "bob@example.com", "spaces/dm1")
	assert.Empty(t, s.knownDMs)
}

func TestNew(t *testing.T) {
	f, _ := setup()
	token, err := New(f.store, f.replier, nil).Issue(f.ctx, "alerts", "ana")
	require.NoError(t, err)
	secret := strings.TrimPrefix(token, "alerts.")
	assert.Len(t, secret, 43)
}
