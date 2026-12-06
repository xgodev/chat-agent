// Package remote is search_docs of a chat instance: it asks the indexer and points every hit at
// the file in its own marketplace copy, since the indexer's folders do not exist here.
package remote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

// Options say where the indexer is.
// @Config
type Options struct {
	URL     string        `default:"" desc:"the indexer's base URL; empty turns search_docs off"`
	Timeout time.Duration `default:"30s" desc:"how long a search may take (the indexer embeds the question)"`
}

// Provide provides the indexer's search; nil when there is no indexer or the tenant has no
// docs.
// @Provide(index=0)
func Provide(o *Options, command *entity.Command, loaded *refresher.Loaded) docs.Searcher {
	if o.URL == "" || command.DocsPath == "" {
		return nil
	}
	return New(o.URL, loaded.Root, command.DocsPath, &http.Client{Timeout: o.Timeout})
}

// Remote is the indexer at url, seen by a chat instance as its own index.
type Remote struct {
	url    string
	root   func() string
	docs   string
	client *http.Client
}

// New returns the indexer at base; root is the marketplace copy loaded now and docsPath the
// tenant's docs folder in it.
func New(base string, root func() string, docsPath string, client *http.Client) *Remote {
	return &Remote{url: strings.TrimRight(base, "/") + "/docs/search", root: root, docs: docsPath, client: client}
}

// Search returns the indexer's hits; ServiceUnavailable while it builds, Internal otherwise.
func (r *Remote) Search(ctx context.Context, question string, limit int) ([]docs.Hit, error) {
	query := url.Values{"question": {question}, "limit": {strconv.Itoa(limit)}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url+"?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.NewInternal(err, "the docs index cannot be reached")
	}
	response, err := r.client.Do(request)
	if err != nil {
		return nil, errors.NewInternal(err, "the docs index cannot be reached")
	}
	defer func() { _ = response.Body.Close() }()
	content, _ := io.ReadAll(response.Body)
	var answer struct {
		Detail *string    `json:"detail"`
		Hits   []docs.Hit `json:"hits"`
	}
	parsed := json.Unmarshal(content, &answer) == nil
	detail := string(content)
	if parsed && answer.Detail != nil {
		detail = *answer.Detail
	}
	switch {
	case response.StatusCode == http.StatusServiceUnavailable:
		return nil, errors.NewServiceUnavailable(nil, detail)
	case response.StatusCode != http.StatusOK || !parsed:
		runes := []rune(detail)
		return nil, errors.Internalf("the docs index failed (%d): %s", response.StatusCode, string(runes[:min(len(runes), 200)]))
	}
	folder := filepath.Join(r.root(), r.docs)
	for i := range answer.Hits {
		answer.Hits[i].Path = filepath.Join(folder, answer.Hits[i].File)
	}
	return answer.Hits, nil
}
