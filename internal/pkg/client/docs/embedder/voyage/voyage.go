// Package voyage embeds on the Voyage AI embeddings API; the docs' text leaves the deployment
// to Voyage.
package voyage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"

	"github.com/xgodev/boost/model/errors"
)

// Name is the embedder's name.
const Name = "voyage"

// URL is the embeddings API.
const URL = "https://api.voyageai.com/v1/embeddings"

// Voyage makes one call per batch; the task is Voyage's input_type (document, query).
type Voyage struct {
	url, key, model string
	client          *http.Client
}

// New returns the embedder of model at url with key.
func New(url, key, model string, client *http.Client) *Voyage {
	return &Voyage{url: url, key: key, model: model, client: client}
}

// Name is voyage/<model>.
func (v *Voyage) Name() string { return Name + "/" + v.model }

// Embed returns one vector per text.
func (v *Voyage) Embed(ctx context.Context, texts []string, task string) ([][]float32, error) {
	body, _ := json.Marshal(map[string]any{"input": texts, "model": v.model, "input_type": task})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, v.url, bytes.NewReader(body))
	if err != nil {
		return nil, errors.NewInternal(err, "Voyage")
	}
	request.Header.Set("Authorization", "Bearer "+v.key)
	request.Header.Set("Content-Type", "application/json")
	response, err := v.client.Do(request)
	if err != nil {
		return nil, errors.NewInternal(err, "Voyage")
	}
	defer func() { _ = response.Body.Close() }()
	content, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		return nil, errors.Internalf("Voyage: %d %s", response.StatusCode, cut(string(content)))
	}
	var answer struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(content, &answer); err != nil {
		return nil, errors.NewInternal(err, "Voyage: the answer is not JSON")
	}
	sort.Slice(answer.Data, func(i, j int) bool { return answer.Data[i].Index < answer.Data[j].Index })
	vectors := make([][]float32, len(answer.Data))
	for i, item := range answer.Data {
		vectors[i] = item.Embedding
	}
	return vectors, nil
}

func cut(text string) string {
	runes := []rune(text)
	return fmt.Sprint(string(runes[:min(len(runes), 200)]))
}
