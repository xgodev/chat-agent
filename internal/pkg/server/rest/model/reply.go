package model

import "github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"

// Reply is the synchronous answer to an event.
type Reply struct {
	// Text is the message text.
	Text *string `json:"text,omitempty"`
	// Cards are the button cards under the text.
	Cards []Card `json:"cardsV2,omitempty"`
}

// Card is a card of a message.
type Card struct {
	// CardID names the card.
	CardID string `json:"cardId"`
	// Card is the card body.
	Card CardBody `json:"card"`
}

// CardBody is the body of a card.
type CardBody struct {
	// Sections are the card sections.
	Sections []Section `json:"sections"`
}

// Section is a card section.
type Section struct {
	// Widgets are the section widgets.
	Widgets []Widget `json:"widgets"`
}

// Widget is a card widget.
type Widget struct {
	// ButtonList is a row of buttons.
	ButtonList ButtonList `json:"buttonList"`
}

// ButtonList is a row of buttons.
type ButtonList struct {
	// Buttons are the buttons.
	Buttons []Button `json:"buttons"`
}

// Button is a button that opens a link.
type Button struct {
	// Text is the label.
	Text string `json:"text"`
	// OnClick opens the link.
	OnClick OnClick `json:"onClick"`
}

// OnClick is what a button does.
type OnClick struct {
	// OpenLink is the link to open.
	OpenLink OpenLink `json:"openLink"`
}

// OpenLink is a link to open.
type OpenLink struct {
	// URL is the link.
	URL string `json:"url"`
}

// ButtonCard returns the card with a button per (label, link) that opens the link.
func ButtonCard(buttons []entity.Button) Card {
	row := make([]Button, len(buttons))
	for i, button := range buttons {
		row[i] = Button{Text: button.Label, OnClick: OnClick{OpenLink: OpenLink{URL: button.Link}}}
	}
	return Card{CardID: "buttons", Card: CardBody{Sections: []Section{{Widgets: []Widget{{ButtonList: ButtonList{Buttons: row}}}}}}}
}

// NewReply returns the synchronous answer of a reply without followup: the text, and the
// button card when there are buttons (without the text when it is empty).
func NewReply(reply entity.Reply) Reply {
	text := reply.Text
	if len(reply.Buttons) == 0 {
		return Reply{Text: &text}
	}
	answer := Reply{Cards: []Card{ButtonCard(reply.Buttons)}}
	if text != "" {
		answer.Text = &text
	}
	return answer
}
