package command

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

type bot struct{ got []entity.ChatRequest }

func (b *bot) Receive(_ context.Context, request entity.ChatRequest) entity.Reply {
	b.got = append(b.got, request)
	return entity.Reply{Text: "bot"}
}

type fakeSender struct {
	err     error
	dms     map[string]string
	issued  []string
	revoked []string
}

func (s *fakeSender) Issue(_ context.Context, system, creator string) (string, error) {
	s.issued = append(s.issued, system+" by "+creator)
	return system + ".token", s.err
}

func (s *fakeSender) Revoke(_ context.Context, system, by string) error {
	s.revoked = append(s.revoked, system+" by "+by)
	return s.err
}

func (*fakeSender) Send(context.Context, string, string, string) (string, error) { return "", nil }

func (*fakeSender) Forward(context.Context, string, string, string) (string, error) { return "", nil }

func (s *fakeSender) RememberDM(_ context.Context, user, space string) { s.dms[user] = space }

var say = entity.Texts(nil).Say

func setup() (*bot, *fakeSender, *service) {
	b, s := &bot{}, &fakeSender{dms: map[string]string{}}
	return b, s, New(b, s, &Options{PublicURL: "https://bot.example.com/"}, &entity.Command{}).(*service)
}

func dm(question string) entity.ChatRequest {
	return entity.ChatRequest{Space: "spaces/dm", Command: Command, Question: question, User: "ana", Direct: true}
}

func TestOthersGoToTheBot(t *testing.T) {
	b, s, c := setup()
	reply := c.Receive(context.Background(), entity.ChatRequest{Space: "spaces/dm", User: "ana", Direct: true, Question: "hi"})
	assert.Equal(t, "bot", reply.Text)
	assert.Len(t, b.got, 1)
	assert.Equal(t, "spaces/dm", s.dms["ana"])
}

func TestHelpAndSpaceID(t *testing.T) {
	_, s, c := setup()
	ctx := context.Background()
	assert.Equal(t, say(entity.MsgWebhookHelp), c.Receive(ctx, dm("")).Text)
	group := entity.ChatRequest{Space: "spaces/g", Command: Command, User: "ana"}
	assert.Equal(t, say(entity.MsgWebhookSpaceID, "space", "spaces/g"), c.Receive(ctx, group).Text)
	group.Question = "alerts"
	assert.Equal(t, say(entity.MsgWebhookPrivateOnly, "system", "alerts"), c.Receive(ctx, group).Text)
	assert.Equal(t, map[string]string{"ana": "spaces/dm"}, s.dms, "only the DM is remembered")
	assert.Empty(t, s.issued)
}

func TestIssue(t *testing.T) {
	_, s, c := setup()
	reply := c.Receive(context.Background(), dm("alerts"))
	assert.Equal(t, say(entity.MsgWebhookIssued, "system", "alerts", "token", "alerts.token", "url", "https://bot.example.com/webhook"), reply.Text)
	assert.Equal(t, []string{"alerts by ana"}, s.issued)
}

func TestRevoke(t *testing.T) {
	_, s, c := setup()
	ctx := context.Background()
	assert.Equal(t, say(entity.MsgWebhookRevoked, "system", "alerts"), c.Receive(ctx, dm("revoke alerts")).Text)
	c.Receive(ctx, dm("revoke"))
	assert.Equal(t, []string{"alerts by ana", " by ana"}, s.revoked)
}

func TestFailures(t *testing.T) {
	_, s, c := setup()
	ctx := context.Background()
	s.err = errors.NewBadRequest(nil, "invalid system")
	assert.Equal(t, say(entity.MsgWebhookBadSystem), c.Receive(ctx, dm("Bad")).Text)
	s.err = errors.NewServiceUnavailable(nil, "down")
	assert.Equal(t, say(entity.MsgWebhookStoreFailed, "error", "down"), c.Receive(ctx, dm("alerts")).Text)
}
