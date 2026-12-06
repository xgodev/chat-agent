// Package onnx embeds with voyage-4-nano in the indexer's own CPU, on onnxruntime: the docs'
// text never leaves the deployment.
package onnx

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

// The pinned model: the stored vectors only match the model that made them.
const (
	// Name is the embedder's name.
	Name = "onnx"
	// Repo is the model's Hugging Face repository.
	Repo = "onnx-community/voyage-4-nano-ONNX"
	// Revision is the model's commit.
	Revision = "fb6f32cceb63b6eac92e1fdc08e00d03c41cdf5a"
	// MaxTokens is how many tokens of a text are embedded.
	MaxTokens = 2048
)

// Files are the model files, the tokenizer first and the network second.
var Files = []string{"tokenizer.json", "onnx/model_quantized.onnx", "onnx/model_quantized.onnx_data"}

// Prompts are voyage-4-nano's prompts by task (config_sentence_transformers.json of the model).
var Prompts = map[string]string{
	docs.Document: "Represent the document for retrieval: ",
	docs.Query:    "Represent the query for retrieving supporting documents: ",
}

// Network runs the model on the ids of one text and returns its vector.
type Network interface {
	Run(ids []int64) ([]float32, error)
}

// Opener opens the network at model with the onnxruntime library and threads.
type Opener func(library, model string, threads int) (Network, error)

// Onnx downloads the pinned files into folder once, then embeds one text at a time.
type Onnx struct {
	folder, library, base string
	threads               int
	client                *http.Client
	open                  Opener
	mu                    sync.Mutex
	tokenizer             *Tokenizer
	network               Network
}

// New returns the embedder with the model files in folder, run on the onnxruntime library
// with threads CPU threads; the files come from base (Hugging Face).
func New(folder, library string, threads int, base string, client *http.Client, open Opener) *Onnx {
	return &Onnx{folder: folder, library: library, threads: threads, base: base, client: client, open: open}
}

// Name is the model at its revision.
func (o *Onnx) Name() string { return Repo + "@" + Revision }

// Embed returns one vector per text.
func (o *Onnx) Embed(ctx context.Context, texts []string, task string) ([][]float32, error) {
	tokenizer, network, err := o.ready(ctx)
	if err != nil {
		return nil, err
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		if vectors[i], err = network.Run(tokenizer.Encode(Prompts[task] + text)); err != nil {
			return nil, errors.NewInternal(err, "docs model")
		}
	}
	return vectors, nil
}

func (o *Onnx) ready(ctx context.Context) (*Tokenizer, Network, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.network == nil {
		if err := o.fetch(ctx); err != nil {
			return nil, nil, err
		}
		tokenizer, err := LoadTokenizer(filepath.Join(o.folder, Files[0]), MaxTokens)
		if err != nil {
			return nil, nil, errors.NewInternal(err, "docs model")
		}
		network, err := o.open(o.library, filepath.Join(o.folder, Files[1]), o.threads)
		if err != nil {
			return nil, nil, errors.NewInternal(err, "docs model")
		}
		o.tokenizer, o.network = tokenizer, network
	}
	return o.tokenizer, o.network, nil
}

// fetch downloads the files once; a .ready file marks them complete.
func (o *Onnx) fetch(ctx context.Context) error {
	done := filepath.Join(o.folder, ".ready")
	if _, err := os.Stat(done); err == nil {
		return nil
	}
	for _, name := range Files {
		if err := o.download(ctx, name); err != nil {
			return err
		}
	}
	if err := os.WriteFile(done, nil, 0o644); err != nil {
		return errors.NewInternal(err, "docs model")
	}
	log.FromContext(ctx).Infof("docs model at %s", o.folder)
	return nil
}

func (o *Onnx) download(ctx context.Context, name string) error {
	url := fmt.Sprintf("%s/%s/resolve/%s/%s", o.base, Repo, Revision, name)
	target := filepath.Join(o.folder, name)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return errors.NewInternal(err, "docs model")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errors.NewInternal(err, "docs model")
	}
	response, err := o.client.Do(request)
	if err != nil {
		return errors.NewInternal(err, "docs model")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return errors.Internalf("docs model: %d at %s", response.StatusCode, url)
	}
	partial := target + ".tmp"
	file, err := os.Create(partial)
	if err != nil {
		return errors.NewInternal(err, "docs model")
	}
	_, err = io.Copy(file, response.Body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(partial, target)
	}
	if err != nil {
		return errors.NewInternal(err, "docs model")
	}
	return nil
}

func errorf(format string, args ...any) error {
	return errors.NewNotValid(nil, fmt.Sprintf(format, args...))
}
