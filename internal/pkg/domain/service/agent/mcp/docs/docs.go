// Package docs is the docs MCP server: search_docs, answered where the index is.
package docs

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

// Name is the server name.
const Name = "docs"

// Nothing is the reply when no file answers.
const Nothing = "Nothing found."

// Server returns the docs server on index.
func Server(index docs.Searcher) mcp.Server {
	return mcp.Server{Name: Name, Tools: []mcp.Tool{{
		Name: "search_docs",
		Description: "Finds the company docs files that answer the question, even in other words." +
			" Returns each file's path (read it with Read), the section titles and a snippet.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"question": map[string]string{"type": "string"},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
			},
			"required": []string{"question"},
		},
		Call: func(ctx context.Context, _ string, args map[string]any) mcp.Result {
			question, _ := args["question"].(string)
			limit, _ := strconv.Atoi(fmt.Sprint(args["limit"]))
			if limit < 1 {
				limit = 5
			}
			hits, err := index.Search(ctx, question, limit)
			if err != nil {
				return mcp.Result{Text: err.Error(), Error: true}
			}
			parts := make([]string, len(hits))
			for i, hit := range hits {
				parts[i] = hit.Path + "\n" + hit.Trail + "\n" + hit.Snippet
			}
			if len(parts) == 0 {
				return mcp.Result{Text: Nothing}
			}
			return mcp.Result{Text: strings.Join(parts, "\n\n")}
		},
	}}}
}
