// Package vertex embeds on Vertex AI text embeddings, with the indexer's own Google identity;
// the docs' text leaves the deployment to Vertex AI.
package vertex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

// Name is the embedder's name.
const Name = "vertex"

// Vertex makes one call per text: some Vertex models take a single instance per request.
type Vertex struct {
	url, model string
	api        google.API
}

// New returns the embedder of model in project and location (global or a region).
func New(api google.API, project, location, model string) *Vertex {
	host := location + "-aiplatform.googleapis.com"
	if location == "global" {
		host = "aiplatform.googleapis.com"
	}
	return &Vertex{url: fmt.Sprintf("https://%s/v1/projects/%s/locations/%s/publishers/google/models/%s:predict",
		host, project, location, model), model: model, api: api}
}

// Name is vertex/<model>.
func (v *Vertex) Name() string { return Name + "/" + v.model }

// Embed returns one vector per text.
func (v *Vertex) Embed(ctx context.Context, texts []string, task string) ([][]float32, error) {
	kind := "RETRIEVAL_QUERY"
	if task == docs.Document {
		kind = "RETRIEVAL_DOCUMENT"
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		body, _ := json.Marshal(map[string]any{"instances": []map[string]string{{"content": text, "task_type": kind}}})
		response, err := v.api.Do(ctx, http.MethodPost, v.url, body, map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return nil, errors.NewInternal(err, "Vertex AI")
		}
		if response.Status != http.StatusOK {
			runes := []rune(string(response.Body))
			return nil, errors.Internalf("Vertex AI: %d %s", response.Status, string(runes[:min(len(runes), 200)]))
		}
		var answer struct {
			Predictions []struct {
				Embeddings struct {
					Values []float32 `json:"values"`
				} `json:"embeddings"`
			} `json:"predictions"`
		}
		if err := json.Unmarshal(response.Body, &answer); err != nil || len(answer.Predictions) != 1 {
			return nil, errors.Internalf("Vertex AI: an answer without one prediction")
		}
		vectors[i] = answer.Predictions[0].Embeddings.Values
	}
	return vectors, nil
}
