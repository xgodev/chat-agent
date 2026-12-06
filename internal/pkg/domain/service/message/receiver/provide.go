package receiver

import (
	"net/http"
	"time"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/conversation"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/outbox"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/attachment/downloader"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/login"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/oauth"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/refresh"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/file/publisher"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

// refreshTimeout bounds each call to a token endpoint that renews a saved login.
const refreshTimeout = 30 * time.Second

// Provide provides the bot, the receiver behind the chat commands of the doors.
//
// The saved logins renew themselves when they expire (refresh), and the kinds an OAuth server
// signs in to are read through the authorizer; the AIs are signed in to with the logins, and
// /sync refreshes the loaded marketplace copy, which is nil when no kind uses OAuth.
// @Provide(name=bot, index=0)
func Provide(command *entity.Command, answers answerer.Answerer, replies replier.Replier,
	credentials credential.Repository, conversations conversation.Repository,
	sent outbox.Repository, media downloader.Downloader, images publisher.Publisher,
	logins map[string]login.Login, authorizer *oauth.Service, loaded *refresher.Loaded) message.Receiver {
	deps := Deps{
		Command: command, Answerer: answers, Replier: replies,
		Credentials:   refresh.New(credentials, command.Kinds(), &http.Client{Timeout: refreshTimeout}),
		Conversations: conversations, Outbox: sent, Media: media, Images: images, Logins: logins,
		Plugins: loaded.Refresher,
	}
	if authorizer != nil {
		deps.Credentials = authorizer.Wrap(deps.Credentials)
		deps.Authorizer = authorizer
	}
	return New(deps)
}
