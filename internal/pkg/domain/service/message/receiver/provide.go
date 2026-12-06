package receiver

import (
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/conversation"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/outbox"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/attachment/downloader"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/file/publisher"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

// Provide provides the bot, the receiver behind the chat commands of the doors.
// @Provide(name=bot, index=0)
func Provide(command *entity.Command, answers answerer.Answerer, replies replier.Replier,
	credentials credential.Repository, conversations conversation.Repository,
	sent outbox.Repository, media downloader.Downloader, images publisher.Publisher) message.Receiver {
	return New(Deps{
		Command: command, Answerer: answers, Replier: replies, Credentials: credentials,
		Conversations: conversations, Outbox: sent, Media: media, Images: images,
	})
}
