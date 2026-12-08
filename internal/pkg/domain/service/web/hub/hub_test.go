package hub

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestPublishReachesEveryPageOfThePerson(t *testing.T) {
	h := New()
	first, stopFirst := h.Subscribe("Ana@x.com")
	second, stopSecond := h.Subscribe("ana@x.com")
	other, stopOther := h.Subscribe("bia@x.com")
	defer stopOther()

	event := entity.WebEvent{Kind: entity.ConversationEvent}
	h.Publish("ANA@x.com", event)
	assert.Equal(t, event, <-first)
	assert.Equal(t, event, <-second)
	assert.Empty(t, other)

	stopFirst()
	stopFirst()
	_, open := <-first
	assert.False(t, open, "stop closes the channel")
	stopSecond()
	assert.NotContains(t, h.subscribers, "ana@x.com")
	h.Publish("ana@x.com", event)
}

func TestPublishDropsWhatAFullPageCannotTake(t *testing.T) {
	h := New()
	events, stop := h.Subscribe("ana")
	defer stop()
	for i := 0; i < Buffer+5; i++ {
		h.Publish("ana", entity.WebEvent{Kind: entity.MessageEvent})
	}
	assert.Len(t, events, Buffer)
}
