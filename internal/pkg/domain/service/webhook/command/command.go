package command

import (
	"context"
	"fmt"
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

// The texts the user reads.
const (
	// Help answers /webhook alone in private.
	Help = "/webhook <system> (in private) makes the token a system uses to send messages" +
		" through me; /webhook revoke <system> turns it off. Inside a group, /webhook" +
		" alone shows the group id."
	// SpaceID answers /webhook alone in a group (%[1]s: the space).
	SpaceID = "This group's id for the webhook: %[1]s. The system sends" +
		` {"to": "%[1]s", "text": "..."}.`
	// PrivateOnly answers /webhook <system> in a group (%s: the system).
	PrivateOnly = "I only show webhook tokens in private: message me directly and send" +
		" /webhook %s."
	// Issued shows a new token (%[1]s: the system, %[2]s: the token, %[3]s: the URL).
	Issued = "Token of the system %[1]s (keep it now, I do not show it again; making" +
		" another one revokes this one):\n%[2]s\n\n" +
		"POST %[3]s\n" +
		"Authorization: Bearer <token>\n" +
		`{"to": "the person's email" or "spaces/...", "text": "..."}` + "\n\n" +
		"The person must have talked to me in private before; for a group, I must be" +
		" in it."
	// Revoked answers /webhook revoke <system> (%s: the system).
	Revoked = "Webhook of the system %s revoked: the old token no longer works."
	// BadSystem answers an invalid system name.
	BadSystem = "Invalid system name: use lowercase letters, digits and hyphens (up to 40), for" +
		" example monitoring-alerts."
	// StoreFailed answers a store failure (%s: the error).
	StoreFailed = "I could not store the token: %s"
)

type service struct {
	bot    message.Receiver
	sender sender.Sender
	url    string
}

// New provides the receiver of the doors: /webhook here, the rest to the bot.
// @Provide(index=0)
// @Inject(name=bot, index=0)
func New(bot message.Receiver, webhook sender.Sender, o *Options) message.Receiver {
	return &service{bot: bot, sender: webhook, url: strings.TrimRight(o.PublicURL, "/") + Path}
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
		return entity.Reply{Text: BadSystem}
	}
	if err != nil {
		return entity.Reply{Text: fmt.Sprintf(StoreFailed, err.Error())}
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
		return fmt.Sprintf(Revoked, system), s.sender.Revoke(ctx, system, request.User)
	}
	if len(words) == 0 {
		if request.Direct {
			return Help, nil
		}
		return fmt.Sprintf(SpaceID, request.Space), nil
	}
	system := words[0]
	if !request.Direct {
		return fmt.Sprintf(PrivateOnly, system), nil
	}
	token, err := s.sender.Issue(ctx, system, request.User)
	return fmt.Sprintf(Issued, system, token, s.url), err
}
