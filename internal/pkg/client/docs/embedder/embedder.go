// Package embedder provides the indexer's embedding model by its name.
package embedder

import (
	"context"
	"net/http"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/docs/embedder/onnx"
	"github.com/xgodev/chat-agent/internal/pkg/client/docs/embedder/vertex"
	"github.com/xgodev/chat-agent/internal/pkg/client/docs/embedder/voyage"
	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

// Options name the model and what it needs.
// @Config
type Options struct {
	Name           string        `default:"onnx" desc:"the embedding model of the docs index: onnx (in the pod), voyage or vertex"`
	ModelDirectory string        `default:"/var/lib/chat-agent/model" desc:"where the onnx embedder keeps the model files"`
	Library        string        `default:"/usr/lib/libonnxruntime.so" desc:"the onnxruntime shared library of the onnx embedder"`
	Threads        int           `default:"1" desc:"the CPU threads of the onnx embedder"`
	ModelHub       string        `default:"https://huggingface.co" desc:"where the onnx embedder downloads the model from"`
	Model          string        `default:"" desc:"the model of the embeddings API (voyage or vertex)"`
	VoyageKey      string        `default:"" desc:"the Voyage AI API key"`
	VertexProject  string        `default:"" desc:"the Google Cloud project of Vertex AI"`
	VertexLocation string        `default:"us-central1" desc:"the Vertex AI region, or global"`
	Timeout        time.Duration `default:"2m" desc:"how long one embeddings call may take"`
}

// client is the pod's Google client (Workload Identity); tests swap it.
var client = defaultClient

func defaultClient() (*http.Client, error) {
	return google.Client(context.Background(), "", google.CloudPlatform)
}

// Provide provides the model o.Name names; a NotValid error when a setting it needs is
// missing or the name is unknown.
// @Provide(index=0)
func Provide(o *Options) (docs.Embedder, error) {
	switch o.Name {
	case onnx.Name:
		// The model files are large: the download has no timeout of its own.
		return onnx.New(o.ModelDirectory, o.Library, o.Threads, o.ModelHub, &http.Client{}, onnx.Runtime), nil
	case voyage.Name:
		if o.VoyageKey == "" || o.Model == "" {
			return nil, errors.NewNotValid(nil, "the voyage embedder needs the key and the model")
		}
		return voyage.New(voyage.URL, o.VoyageKey, o.Model, &http.Client{Timeout: o.Timeout}), nil
	case vertex.Name:
		if o.VertexProject == "" || o.Model == "" {
			return nil, errors.NewNotValid(nil, "the vertex embedder needs the project and the model")
		}
		authorized, err := client()
		if err != nil {
			return nil, err
		}
		return vertex.New(google.API{Client: authorized, Timeout: o.Timeout}, o.VertexProject, o.VertexLocation, o.Model), nil
	}
	return nil, errors.NewNotValid(nil, "unknown embedder "+o.Name+": onnx, voyage or vertex")
}
