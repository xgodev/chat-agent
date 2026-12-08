package command

import (
	"context"
	"strings"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// Command is the chat command that makes and revokes the webhook tokens.
const Command = "webhook"

// Path is where systems post their messages.
const Path = "/webhook"

// revoke is the word of /webhook revoke <system>.
const revoke = "revoke"

type service struct {
	bot    message.Receiver
	sender sender.Sender
	url    string
	texts  entity.Texts
}

// New provides the receiver of the doors: /webhook here, the rest to the bot.
// @Provide(index=0)
// @Inject(name=bot, index=0)
func New(bot message.Receiver, webhook sender.Sender, o *Options, command *entity.Command) message.Receiver {
	return &service{bot: bot, sender: webhook, url: strings.TrimRight(o.PublicURL, "/") + Path, texts: command.Texts}
}

// Receive answers /webhook and sends the rest to the bot; a direct message also records the
// person's direct message space for the webhook.
func (s *service) Receive(ctx context.Context, request entity.ChatRequest) entity.Reply {
	if request.Direct {
		s.sender.RememberDM(ctx, request.User, request.Space)
	}
	if request.Command != Command {
		return s.bot.Receive(ctx, request)
	}
	text, err := s.command(ctx, request)
	if errors.IsBadRequest(err) {
		return entity.Reply{Text: s.texts.Say(entity.MsgWebhookBadSystem)}
	}
	if err != nil {
		return entity.Reply{Text: s.texts.Say(entity.MsgWebhookStoreFailed, "error", err.Error())}
	}
	return entity.Reply{Text: text}
}

func (s *service) command(ctx context.Context, request entity.ChatRequest) (string, error) {
	words := strings.Fields(request.Question)
	if len(words) > 0 && words[0] == revoke {
		system := ""
		if len(words) > 1 {
			system = words[1]
		}
		return s.texts.Say(entity.MsgWebhookRevoked, "system", system), s.sender.Revoke(ctx, system, request.User)
	}
	if len(words) == 0 {
		if request.Direct {
			return s.texts.Say(entity.MsgWebhookHelp), nil
		}
		return s.texts.Say(entity.MsgWebhookSpaceID, "space", request.Space), nil
	}
	system := words[0]
	if !request.Direct {
		return s.texts.Say(entity.MsgWebhookPrivateOnly, "system", system), nil
	}
	token, err := s.sender.Issue(ctx, system, request.User)
	return s.texts.Say(entity.MsgWebhookIssued, "system", system, "token", token, "url", s.url), err
}
