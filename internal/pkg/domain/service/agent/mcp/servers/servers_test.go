package servers

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/xgodev/chat-agent/internal/pkg/client/docs/remote"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
)

func TestProvide(t *testing.T) {
	for _, off := range []*learning.Learning{nil, {}} {
		endpoints, closeIt := Provide(&Options{URL: "http://bot/mcp"}, nil, off, nil, &entity.Command{}).Open("ana@x.com", 1002)
		assert.Equal(t, "http://bot/mcp/chat", endpoints["chat"].URL)
		assert.NotContains(t, endpoints, "learn")
		closeIt()
	}
	endpoints, closeIt := Provide(&Options{URL: "http://bot/mcp"}, nil, &learning.Learning{Queue: &queue.Fake{}}, remote.New("http://indexer", nil, "docs", nil), &entity.Command{}).Open("ana@x.com", 1002)
	defer closeIt()
	assert.Equal(t, "http://bot/mcp/learn", endpoints["learn"].URL)
	assert.Equal(t, "http://bot/mcp/docs", endpoints["docs"].URL)
}
