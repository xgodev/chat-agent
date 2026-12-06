// Package index keeps the docs of the newest marketplace commit embedded and answers the
// searches: the indexer's side of search_docs.
//
// The vectors are kept by the model's name and the hash of the section's text, saved as they
// are made: a restart or a new commit embeds only what is missing, and another model embeds
// everything again.
package index

import (
	"context"
	"math"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

// Checkpoint is how many sections are embedded between two saves.
const Checkpoint = 32

// Snippet is how many characters of a section a hit shows.
const Snippet = 400

type loaded struct {
	root     string
	sections []docs.Section
	vectors  [][]float32
}

// Index is the index of the newest marketplace commit.
type Index struct {
	embed      docs.Embedder
	store      store
	docs       string
	checkpoint int
	update     sync.Mutex
	mu         sync.RWMutex
	current    *loaded
}

// New returns the index of the docs folder (relative to the marketplace root), with the
// vectors under folder.
func New(embed docs.Embedder, folder, docsPath string, checkpoint int) *Index {
	return &Index{embed: embed, store: newStore(folder, embed.Name()), docs: docsPath, checkpoint: checkpoint}
}

// Update embeds what root has that the store does not; from then on the search uses it (until
// then, the previous commit's).
func (x *Index) Update(ctx context.Context, root string) error {
	x.update.Lock()
	defer x.update.Unlock()
	x.mu.RLock()
	same := x.current != nil && x.current.root == root
	x.mu.RUnlock()
	if same {
		return nil
	}
	built, err := x.build(ctx, root)
	if err != nil {
		return err
	}
	x.mu.Lock()
	x.current = built
	x.mu.Unlock()
	log.FromContext(ctx).Infof("docs index of %s", root)
	return nil
}

func (x *Index) build(ctx context.Context, root string) (*loaded, error) {
	found, err := docs.Sections(filepath.Join(root, x.docs))
	if err != nil {
		return nil, err
	}
	known, err := x.store.load()
	if err != nil {
		return nil, err
	}
	var missing []docs.Section
	seen := map[string]bool{}
	for _, section := range found {
		digest := section.Digest()
		if _, ok := known[digest]; !ok && !seen[digest] {
			seen[digest] = true
			missing = append(missing, section)
		}
	}
	logger := log.FromContext(ctx)
	logger.Infof("docs: %d sections, %d without a vector", len(found), len(missing))
	for start := 0; start < len(missing); start += x.checkpoint {
		batch := missing[start:min(start+x.checkpoint, len(missing))]
		texts := make([]string, len(batch))
		digests := make([]string, len(batch))
		for i, section := range batch {
			texts[i], digests[i] = section.Content(), section.Digest()
		}
		vectors, err := x.embed.Embed(ctx, texts, docs.Document)
		if err != nil {
			return nil, err
		}
		if len(vectors) != len(batch) {
			return nil, errors.Internalf("the model gave %d vectors for %d texts", len(vectors), len(batch))
		}
		for i := range vectors {
			vectors[i] = normal(vectors[i])
			known[digests[i]] = vectors[i]
		}
		if err := x.store.add(digests, vectors); err != nil {
			return nil, err
		}
		logger.Infof("docs: %d of %d", start+len(batch), len(missing))
	}
	built := &loaded{root: root, sections: found, vectors: make([][]float32, len(found))}
	for i, section := range found {
		built.vectors[i] = known[section.Digest()]
	}
	return built, nil
}

// Search returns the limit best files, each with its best section.
func (x *Index) Search(ctx context.Context, question string, limit int) ([]docs.Hit, error) {
	x.mu.RLock()
	current := x.current
	x.mu.RUnlock()
	if current == nil {
		return nil, errors.NewServiceUnavailable(nil, docs.NotReady)
	}
	if len(current.sections) == 0 {
		return []docs.Hit{}, nil
	}
	vectors, err := x.embed.Embed(ctx, []string{question}, docs.Query)
	if err != nil {
		return nil, err
	}
	if len(vectors) != 1 {
		return nil, errors.Internalf("the model gave %d vectors for 1 text", len(vectors))
	}
	query := normal(vectors[0])
	scores := make([]float64, len(current.sections))
	order := make([]int, len(current.sections))
	for i, vector := range current.vectors {
		order[i] = i
		for j := range min(len(vector), len(query)) {
			scores[i] += float64(vector[j]) * float64(query[j])
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
	hits := []docs.Hit{}
	seen := map[string]bool{}
	for _, row := range order {
		section := current.sections[row]
		if seen[section.File] {
			continue
		}
		seen[section.File] = true
		snippet := []rune(section.Text)
		hits = append(hits, docs.Hit{Path: filepath.Join(current.root, x.docs, section.File), File: section.File,
			Trail: section.Trail, Snippet: string(snippet[:min(len(snippet), Snippet)]), Score: scores[row]})
		if len(hits) == limit {
			break
		}
	}
	return hits, nil
}

func normal(vector []float32) []float32 {
	var sum float64
	for _, value := range vector {
		sum += float64(value) * float64(value)
	}
	if sum == 0 {
		return vector
	}
	norm := math.Sqrt(sum)
	out := make([]float32, len(vector))
	for i, value := range vector {
		out[i] = float32(float64(value) / norm)
	}
	return out
}

// Keep indexes the marketplace loaded now, then checks for a new commit every period, until
// ctx ends; a failure is logged and the old index stays.
func Keep(ctx context.Context, index *Index, root func() string, period time.Duration) {
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	for {
		if err := index.Update(ctx, root()); err != nil {
			log.FromContext(ctx).WithError(err).Errorf("docs index failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
