// Package search serves GET /docs/search, where the chat instances send search_docs.
package search

import (
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs/index"
)

// DefaultLimit is how many files a search without limit returns.
const DefaultLimit = 5

// Handler answers the searches with the index.
type Handler struct {
	index docs.Searcher
}

// New provides the handler.
// @Provide(index=0)
func New(built *index.Index) *Handler {
	return &Handler{index: built}
}

// Search answers ?question=...&limit=... with 200 {"hits": [{file, trail, snippet, score}]},
// file relative to the docs folder; 503 until the first index is built, 500 when the model
// fails.
// @REST(method=GET, path=/docs/search, app=chat-agent-indexer)
func (h *Handler) Search(c echo.Context) error {
	limit, err := strconv.Atoi(c.QueryParam("limit"))
	if err != nil || limit < 1 {
		limit = DefaultLimit
	}
	hits, err := h.index.Search(c.Request().Context(), c.QueryParam("question"), limit)
	switch {
	case errors.IsServiceUnavailable(err):
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"detail": err.Error()})
	case err != nil:
		return c.JSON(http.StatusInternalServerError, map[string]string{"detail": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string][]docs.Hit{"hits": hits})
}
