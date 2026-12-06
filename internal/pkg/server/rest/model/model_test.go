package model

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func event(t *testing.T, raw string) Event {
	t.Helper()
	var e Event
	require.NoError(t, json.Unmarshal([]byte(raw), &e))
	return e
}

func TestOtherEvents(t *testing.T) {
	_, ok, err := event(t, `{"type": "ADDED_TO_SPACE"}`).Request()
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestIncompleteMessage(t *testing.T) {
	for _, raw := range []string{
		`{"type": "MESSAGE"}`,
		`{"type": "MESSAGE", "space": {"name": "spaces/a"}, "user": {"email": "ana"}, "message": {}}`,
		`{"type": "MESSAGE", "space": {"name": "spaces/a"}, "message": {"thread": {"name": "t"}}}`,
		`{"type": "MESSAGE", "user": {"email": "ana"}, "message": {"thread": {"name": "t"}}}`,
	} {
		_, ok, err := event(t, raw).Request()
		assert.False(t, ok)
		assert.True(t, errors.IsBadRequest(err), raw)
	}
}

func TestDirectMessage(t *testing.T) {
	request, ok, err := event(t, `{"type": "MESSAGE",
		"space": {"name": "spaces/dm", "spaceType": "DIRECT_MESSAGE"},
		"user": {"email": "ana@example.com"},
		"message": {"thread": {"name": "spaces/dm/threads/t"}, "argumentText": "  hello  ",
			"attachment": [
				{"contentName": "a.png", "contentType": "image/png", "attachmentDataRef": {"resourceName": "r1"}},
				{"contentName": "doc", "contentType": "application/pdf", "driveDataRef": {"driveFileId": "d1"}}
			]}}`).Request()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, entity.ChatRequest{
		Space: "spaces/dm", User: "ana@example.com", Direct: true, Question: "hello",
		Attachments: []entity.Attachment{
			{Name: "a.png", ContentType: "image/png", Resource: "r1"},
			{Name: "doc", ContentType: "application/pdf", DriveFile: "d1"},
		},
	}, request)
}

func TestThread(t *testing.T) {
	raw := `{"type": "MESSAGE", "space": {"name": "spaces/s", "spaceType": "%s"}, "user": {"email": "ana"},
		"message": {"thread": {"name": "spaces/s/threads/t"}, "threadReply": %t}}`
	for _, c := range []struct {
		kind  string
		reply bool
		want  string
	}{
		{"DIRECT_MESSAGE", false, ""},
		{"DIRECT_MESSAGE", true, "spaces/s/threads/t"},
		{"SPACE", false, "spaces/s/threads/t"},
	} {
		request, _, err := event(t, fmt.Sprintf(raw, c.kind, c.reply)).Request()
		require.NoError(t, err)
		assert.Equal(t, c.want, request.Thread)
	}
}

func TestCommandAndQuestion(t *testing.T) {
	slash := func(name string) []Annotation {
		return []Annotation{{Type: "USER_MENTION"}, {Type: "SLASH_COMMAND", SlashCommand: &SlashCommand{CommandName: name}}}
	}
	for _, c := range []struct {
		message           Message
		command, question string
	}{
		{Message{ArgumentText: " claude abc ", Annotations: slash("/token")}, "token", "claude abc"},
		{Message{ArgumentText: "hi", Annotations: []Annotation{{Type: "SLASH_COMMAND"}}}, "", "hi"},
		{Message{ArgumentText: " /token  claude abc"}, "token", "claude abc"},
		{Message{ArgumentText: "/new"}, "new", ""},
		{Message{ArgumentText: "/ "}, "", ""},
		{Message{ArgumentText: "what is /x"}, "", "what is /x"},
	} {
		command, question := commandAndQuestion(c.message)
		assert.Equal(t, c.command, command, c.message.ArgumentText)
		assert.Equal(t, c.question, question, c.message.ArgumentText)
	}
}

func TestNewReply(t *testing.T) {
	text := func(r Reply) string {
		data, _ := json.Marshal(r)
		return string(data)
	}
	assert.JSONEq(t, `{"text": "hi"}`, text(NewReply(entity.Reply{Text: "hi"})))
	assert.JSONEq(t, `{"text": ""}`, text(NewReply(entity.Reply{})))
	card := `{"cardId": "buttons", "card": {"sections": [{"widgets": [{"buttonList": {"buttons": [
		{"text": "Log in", "onClick": {"openLink": {"url": "https://x"}}}]}}]}]}}`
	buttons := []entity.Button{{Label: "Log in", Link: "https://x"}}
	assert.JSONEq(t, `{"text": "go", "cardsV2": [`+card+`]}`, text(NewReply(entity.Reply{Text: "go", Buttons: buttons})))
	assert.JSONEq(t, `{"cardsV2": [`+card+`]}`, text(NewReply(entity.Reply{Buttons: buttons})))
}
