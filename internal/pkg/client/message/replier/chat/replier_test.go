package chat

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestNew(t *testing.T) {
	googletest.Credentials(t, false)
	r, err := New(&google.Options{}, &entity.Command{})
	require.NoError(t, err)
	assert.Equal(t, API, r.(*service).base)
	googletest.Credentials(t, true)
	_, err = New(&google.Options{ChatServiceAccount: "chat@p.iam.gserviceaccount.com"}, &entity.Command{})
	assert.Error(t, err)
}

func fake(t *testing.T, replies ...googletest.Reply) (*service, *googletest.API) {
	api := googletest.Serve(t, replies...)
	return &service{api: api.Client(), base: api.Server.URL}, api
}

func TestPost(t *testing.T) {
	s, api := fake(t, googletest.Reply{Body: `{"name": "spaces/a/messages/1"}`})
	name, err := s.Post(context.Background(), "spaces/a", "spaces/a/threads/t", "hi",
		[]entity.Button{{Label: "Open", Link: "https://x"}})
	require.NoError(t, err)
	assert.Equal(t, "spaces/a/messages/1", name)
	call := api.Calls[0]
	assert.Equal(t, http.MethodPost, call.Method)
	assert.Equal(t, "/spaces/a/messages?messageReplyOption=REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD", call.URL)
	assert.Equal(t, "application/json", call.Header.Get("Content-Type"))
	assert.JSONEq(t, `{"text": "hi", "thread": {"name": "spaces/a/threads/t"}, "cardsV2": [{"cardId": "buttons",
		"card": {"sections": [{"widgets": [{"buttonList": {"buttons": [
		{"text": "Open", "onClick": {"openLink": {"url": "https://x"}}}]}}]}]}}]}`, call.Body)

	_, err = s.Post(context.Background(), "spaces/a", "", "", nil)
	require.NoError(t, err)
	assert.Equal(t, "/spaces/a/messages", api.Calls[1].URL)
	assert.JSONEq(t, `{}`, api.Calls[1].Body)
}

func TestUpdate(t *testing.T) {
	s, api := fake(t)
	require.NoError(t, s.Update(context.Background(), "spaces/a/messages/1", entity.Update{Text: "done"}))
	assert.Equal(t, http.MethodPatch, api.Calls[0].Method)
	assert.Equal(t, "/spaces/a/messages/1?updateMask=text", api.Calls[0].URL)
	assert.JSONEq(t, `{"text": "done"}`, api.Calls[0].Body)

	require.NoError(t, s.Update(context.Background(), "spaces/a/messages/1", entity.Update{Text: "done",
		Images: []string{"https://i"}, Files: []entity.FileLink{{Name: "a.csv", Link: "https://f"}},
		Buttons: []entity.Button{{Label: "B", Link: "https://b"}}}))
	assert.Equal(t, "/spaces/a/messages/1?updateMask=text%2CcardsV2", api.Calls[1].URL)
	assert.JSONEq(t, `{"text": "done", "cardsV2": [
		{"cardId": "images", "card": {"sections": [{"widgets": [{"image": {"imageUrl": "https://i", "altText": "Image 1 of the answer"}}]}]}},
		{"cardId": "files", "card": {"sections": [{"header": "Files (links last 7 days)", "widgets": [{"buttonList": {"buttons": [
			{"text": "a.csv", "onClick": {"openLink": {"url": "https://f"}}}]}}]}]}},
		{"cardId": "buttons", "card": {"sections": [{"widgets": [{"buttonList": {"buttons": [
			{"text": "B", "onClick": {"openLink": {"url": "https://b"}}}]}}]}]}}]}`, api.Calls[1].Body)
}

func TestFailures(t *testing.T) {
	s, _ := fake(t, googletest.Reply{Status: http.StatusForbidden})
	_, err := s.Post(context.Background(), "spaces/a", "", "hi", nil)
	assert.True(t, errors.IsInternal(err))
	assert.ErrorContains(t, err, "HTTP 403")
	down := &service{api: googletest.Down(t), base: "http://x"}
	err = down.Update(context.Background(), "spaces/a/messages/1", entity.Update{Text: "x"})
	assert.True(t, errors.IsInternal(err))
	assert.ErrorContains(t, err, "chat API unreachable")
}
