// Package gitlab is the learning queue as issues of a GitLab project, opened with the bot's own
// token.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
)

// Page is how many issues or notes one GitLab page holds.
const Page = 100

// Options say where the queue is.
// @Config
type Options struct {
	URL     string        `default:"https://gitlab.com" desc:"the GitLab server of the learning queue"`
	Token   string        `default:"" desc:"the bot's GitLab token; empty turns the learning queue off"`
	Timeout time.Duration `default:"30s" desc:"how long one call to GitLab may take"`
}

// Provide provides the queue in the tenant's issues project; nil when the tenant has no project
// or there is no token.
// @Provide(index=0)
func Provide(o *Options, command *entity.Command) queue.Queue {
	if o.Token == "" || command.IssuesProject == "" {
		return nil
	}
	return New(o.URL, command.IssuesProject, o.Token, &http.Client{Timeout: o.Timeout})
}

// GitLab searches, opens and comments issues of one project.
type GitLab struct {
	api, web, token string
	client          *http.Client
}

// New returns the queue in project of the GitLab at base.
func New(base, project, token string, client *http.Client) *GitLab {
	base = strings.TrimRight(base, "/")
	return &GitLab{api: base + "/api/v4/projects/" + url.PathEscape(project), web: base + "/" + project + "/-/work_items",
		token: token, client: client}
}

// Link returns the page of item iid.
func (g *GitLab) Link(iid int) string {
	return fmt.Sprintf("%s/%d", g.web, iid)
}

// Search returns the open and closed issues matching terms.
func (g *GitLab) Search(ctx context.Context, terms string) ([]queue.Item, error) {
	var found []queue.Item
	query := url.Values{"state": {"all"}, "search": {terms}, "per_page": {"20"}}
	return found, g.call(ctx, http.MethodGet, "issues?"+query.Encode(), nil, &found)
}

// issue is the part of a GitLab issue the notice reads.
type issue struct {
	IID         int     `json:"iid"`
	Title       string  `json:"title"`
	ClosedAt    string  `json:"closed_at"`
	Description *string `json:"description"`
	ClosedBy    *struct {
		Name string `json:"name"`
	} `json:"closed_by"`
	MovedToID *int `json:"moved_to_id"`
}

// ClosedSince returns the closed issues updated after after, oldest update first, every page.
func (g *GitLab) ClosedSince(ctx context.Context, after string) ([]queue.Closed, error) {
	var found []queue.Closed
	for page := 1; ; page++ {
		query := url.Values{"state": {"closed"}, "updated_after": {after}, "order_by": {"updated_at"}, "sort": {"asc"},
			"per_page": {fmt.Sprint(Page)}, "page": {fmt.Sprint(page)}}
		var batch []issue
		if err := g.call(ctx, http.MethodGet, "issues?"+query.Encode(), nil, &batch); err != nil {
			return nil, err
		}
		for _, item := range batch {
			closed := queue.Closed{IID: item.IID, Title: item.Title, ClosedAt: item.ClosedAt, Moved: item.MovedToID != nil}
			if item.Description != nil {
				closed.Description = *item.Description
			}
			if item.ClosedBy != nil {
				closed.Closer = item.ClosedBy.Name
			}
			found = append(found, closed)
		}
		if len(batch) < Page {
			return found, nil
		}
	}
}

// Comments returns the comment texts of issue iid, oldest first, without GitLab's system notes.
func (g *GitLab) Comments(ctx context.Context, iid int) ([]string, error) {
	var notes []struct {
		Body   string `json:"body"`
		System bool   `json:"system"`
	}
	query := url.Values{"sort": {"asc"}, "order_by": {"created_at"}, "per_page": {fmt.Sprint(Page)}}
	if err := g.call(ctx, http.MethodGet, fmt.Sprintf("issues/%d/notes?%s", iid, query.Encode()), nil, &notes); err != nil {
		return nil, err
	}
	var texts []string
	for _, note := range notes {
		if !note.System {
			texts = append(texts, note.Body)
		}
	}
	return texts, nil
}

// Open opens an issue and returns its iid.
func (g *GitLab) Open(ctx context.Context, title, description string) (int, error) {
	var created struct {
		IID int `json:"iid"`
	}
	err := g.call(ctx, http.MethodPost, "issues", map[string]string{"title": title, "description": description}, &created)
	return created.IID, err
}

// Comment adds text to issue iid.
func (g *GitLab) Comment(ctx context.Context, iid int, text string) error {
	var note any
	return g.call(ctx, http.MethodPost, fmt.Sprintf("issues/%d/notes", iid), map[string]string{"body": text}, &note)
}

func (g *GitLab) call(ctx context.Context, method, path string, body any, into any) error {
	var reader io.Reader
	if body != nil {
		content, _ := json.Marshal(body)
		reader = bytes.NewReader(content)
	}
	request, err := http.NewRequestWithContext(ctx, method, g.api+"/"+path, reader)
	if err != nil {
		return errors.NewServiceUnavailable(err, "GitLab")
	}
	request.Header.Set("PRIVATE-TOKEN", g.token)
	request.Header.Set("Content-Type", "application/json")
	response, err := g.client.Do(request)
	if err != nil {
		return errors.NewServiceUnavailable(err, "GitLab")
	}
	defer func() { _ = response.Body.Close() }()
	content, _ := io.ReadAll(response.Body)
	if response.StatusCode >= http.StatusBadRequest {
		return errors.ServiceUnavailablef("GitLab: HTTP %d", response.StatusCode)
	}
	if err := json.Unmarshal(content, into); err != nil {
		return errors.NewServiceUnavailable(err, "GitLab: the answer is not JSON")
	}
	return nil
}
