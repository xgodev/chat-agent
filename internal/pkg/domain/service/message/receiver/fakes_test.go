package receiver

import (
	"context"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/login"
)

// fakeCredentials is the memory store with failures by kind.
type fakeCredentials struct {
	credential.Repository
	getErr  map[string]error
	saveErr map[string]error
}

func (c *fakeCredentials) Get(ctx context.Context, user, kind string) (string, error) {
	if err := c.getErr[kind]; err != nil {
		return "", err
	}
	return c.Repository.Get(ctx, user, kind)
}

func (c *fakeCredentials) Save(ctx context.Context, user, kind, token string) error {
	if err := c.saveErr[kind]; err != nil {
		return err
	}
	return c.Repository.Save(ctx, user, kind, token)
}

func (c *fakeCredentials) saved(user, kind string) string {
	token, _ := c.Repository.Get(context.Background(), user, kind)
	return token
}

// fakeConversations keeps the sessions by user and subject, with failures.
type fakeConversations struct {
	saved                     map[string]entity.Saved
	now                       time.Time
	loadErr, saveErr, dropErr error
}

func newConversations(now time.Time) *fakeConversations {
	return &fakeConversations{saved: map[string]entity.Saved{}, now: now}
}

func (c *fakeConversations) Load(_ context.Context, user, subject string) (*entity.Saved, error) {
	if c.loadErr != nil {
		return nil, c.loadErr
	}
	saved, ok := c.saved[user+"|"+subject]
	if !ok {
		return nil, errors.NotFoundf("%s", subject)
	}
	return &saved, nil
}

func (c *fakeConversations) Save(_ context.Context, user, subject string, session entity.Session) error {
	if c.saveErr != nil {
		return c.saveErr
	}
	c.saved[user+"|"+subject] = entity.Saved{Session: session, Updated: c.now}
	return nil
}

func (c *fakeConversations) Drop(_ context.Context, user, subject string) error {
	if c.dropErr != nil {
		return c.dropErr
	}
	delete(c.saved, user+"|"+subject)
	return nil
}

type fakeAnswerer struct {
	questions []entity.Question
	answer    entity.Answer
	err       error
}

func (a *fakeAnswerer) Ask(_ context.Context, question entity.Question) (entity.Answer, error) {
	a.questions = append(a.questions, question)
	if a.answer.Text == "" && a.err == nil {
		return entity.Answer{Text: "answer", Session: question.Session}, nil
	}
	return a.answer, a.err
}

type fakeReplier struct {
	mu        sync.Mutex
	updates   []entity.Update
	updateErr error
}

func (r *fakeReplier) Post(context.Context, string, string, string, []entity.Button) (string, error) {
	return "", nil
}

func (r *fakeReplier) Update(_ context.Context, _ string, update entity.Update) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, update)
	return r.updateErr
}

func (r *fakeReplier) last() entity.Update {
	return r.updates[len(r.updates)-1]
}

type fakeOutbox struct {
	sent    []string
	takeErr error
}

func (o *fakeOutbox) Add(_ context.Context, _, text string) error {
	o.sent = append(o.sent, text)
	return nil
}

func (o *fakeOutbox) Take(context.Context, string) ([]string, error) {
	sent := o.sent
	o.sent = nil
	return sent, o.takeErr
}

type fakeMedia struct {
	files map[string][]byte
}

func (m fakeMedia) Download(_ context.Context, resource string) ([]byte, error) {
	content, ok := m.files[resource]
	if !ok {
		return nil, errors.NotFoundf("%s", resource)
	}
	return content, nil
}

type fakePublisher struct {
	imageErr, fileErr error
	// files gets each published file content by name; nil keeps none.
	files map[string]string
}

func (p fakePublisher) Image(_ context.Context, user string, _ []byte) (string, error) {
	return "https://files/" + user + "/image.png", p.imageErr
}

func (p fakePublisher) File(_ context.Context, user, name string, content []byte) (string, error) {
	if p.files != nil {
		p.files[name] = string(content)
	}
	return "https://files/" + user + "/" + name, p.fileErr
}

type fakeLogin struct {
	ia                string
	linkErr, tradeErr error
	token             string
}

func (l fakeLogin) Link(_ context.Context, user string) (string, error) {
	return "https://login/" + l.ia + "?u=" + user, l.linkErr
}

func (l fakeLogin) Exchange(context.Context, string, string) (string, error) {
	return l.token, l.tradeErr
}

func logins(claude, gemini fakeLogin) map[string]login.Login {
	claude.ia, gemini.ia = "claude", "gemini"
	return map[string]login.Login{"claude": claude, "gemini": gemini}
}

type fakeAuthorizer struct{ err error }

func (a fakeAuthorizer) Link(_ context.Context, user, kind string) (string, error) {
	return "https://auth/" + kind + "?u=" + user, a.err
}

type fakeRefresher struct {
	commit string
	err    error
}

func (fakeRefresher) Root() string { return "/marketplace" }

func (r fakeRefresher) Refresh(context.Context) (string, error) { return r.commit, r.err }
