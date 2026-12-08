// Package chat posts and edits the bot's messages on the Google Chat REST API, as the app
// (scope chat.bot).
package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
)

// API is the Google Chat REST API.
const API = "https://chat.googleapis.com/v1"

type service struct {
	api   google.API
	base  string
	texts entity.Texts
}

// New provides the replier on the Chat API, in the tenant's texts.
// @Provide(index=0)
func New(o *google.Options, command *entity.Command) (replier.Replier, error) {
	client, err := google.Client(context.Background(), o.ChatServiceAccount, google.ChatScope)
	if err != nil {
		return nil, err
	}
	return &service{api: google.API{Client: client, Timeout: o.Timeout}, base: API, texts: command.Texts}, nil
}

// Post posts text in thread (a new message when empty) of space with spaces.messages.create,
// with a card of buttons under it when there are any, and returns its name.
func (s *service) Post(ctx context.Context, space, thread, text string, buttons []entity.Button) (string, error) {
	body := map[string]any{}
	if text != "" {
		body["text"] = text
	}
	if len(buttons) > 0 {
		body["cardsV2"] = []any{buttonCard(buttons)}
	}
	address := s.base + "/" + space + "/messages"
	if thread != "" {
		address += "?" + url.Values{"messageReplyOption": {"REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD"}}.Encode()
		body["thread"] = map[string]string{"name": thread}
	}
	response, err := s.call(ctx, http.MethodPost, address, body)
	if err != nil {
		return "", err
	}
	var posted struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(response, &posted)
	return posted.Name, nil
}

// Update replaces the content of message with spaces.messages.patch: a card of the images
// (links), one of the files (a button per file) and one of the buttons, when there are any.
//
// A file goes as a button because Chat does not render <link|name> in the text: it keeps |name
// inside the link and breaks its signature.
func (s *service) Update(ctx context.Context, message string, update entity.Update) error {
	body := map[string]any{"text": update.Text}
	mask := "text"
	var cards []any
	if len(update.Images) > 0 {
		cards = append(cards, s.imageCard(update.Images))
	}
	if len(update.Files) > 0 {
		cards = append(cards, s.fileCard(update.Files))
	}
	if len(update.Buttons) > 0 {
		cards = append(cards, buttonCard(update.Buttons))
	}
	if cards != nil {
		body["cardsV2"] = cards
		mask = "text,cardsV2"
	}
	address := s.base + "/" + message + "?" + url.Values{"updateMask": {mask}}.Encode()
	_, err := s.call(ctx, http.MethodPatch, address, body)
	return err
}

// call sends body as JSON; the error is Internal when Chat refuses it or cannot be reached.
func (s *service) call(ctx context.Context, method, address string, body map[string]any) ([]byte, error) {
	content, _ := json.Marshal(body)
	response, err := s.api.Do(ctx, method, address, content, map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return nil, errors.NewInternal(err, "chat API unreachable")
	}
	if response.Status >= http.StatusBadRequest {
		return nil, errors.Internalf("chat API: HTTP %d", response.Status)
	}
	return response.Body, nil
}

func openLink(label, link string) map[string]any {
	return map[string]any{"text": label, "onClick": map[string]any{"openLink": map[string]string{"url": link}}}
}

func (s *service) imageCard(images []string) map[string]any {
	widgets := make([]any, 0, len(images))
	for index, link := range images {
		widgets = append(widgets, map[string]any{"image": map[string]string{
			"imageUrl": link, "altText": s.texts.Say(entity.MsgImageAlt, "number", strconv.Itoa(index+1))}})
	}
	return map[string]any{"cardId": "images", "card": map[string]any{"sections": []any{map[string]any{"widgets": widgets}}}}
}

func (s *service) fileCard(files []entity.FileLink) map[string]any {
	buttons := make([]any, 0, len(files))
	for _, file := range files {
		buttons = append(buttons, openLink(file.Name, file.Link))
	}
	return map[string]any{"cardId": "files", "card": map[string]any{"sections": []any{map[string]any{
		"header": s.texts.Say(entity.MsgFilesHeader), "widgets": []any{map[string]any{"buttonList": map[string]any{"buttons": buttons}}}}}}}
}

func buttonCard(buttons []entity.Button) map[string]any {
	list := make([]any, 0, len(buttons))
	for _, button := range buttons {
		list = append(list, openLink(button.Label, button.Link))
	}
	return map[string]any{"cardId": "buttons", "card": map[string]any{"sections": []any{map[string]any{
		"widgets": []any{map[string]any{"buttonList": map[string]any{"buttons": list}}}}}}}
}
