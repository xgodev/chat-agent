// Package docs is the contract of search_docs: it finds the doc file that answers a question
// even when its words differ from the doc's.
//
// The docs are the markdown files under the tenant's DocsPath in the marketplace. Each section
// of them (title to the next title) becomes a vector of an Embedder; the search embeds the
// question and ranks the sections by dot product, one per file.
package docs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Tasks of an embedding.
const (
	// Document embeds a section.
	Document = "document"
	// Query embeds a question.
	Query = "query"
)

// MaxChars cuts what is embedded of a section (path and titles included).
const MaxChars = 6000

// NotReady is the error text of a search before the first index.
const NotReady = "The docs index is still being built. Use grep in the docs folder."

// Embedder is an embedding model.
type Embedder interface {
	// Name tells its vectors apart from another model's.
	Name() string
	// Embed returns one vector per text; task is Document or Query.
	Embed(ctx context.Context, texts []string, task string) ([][]float32, error)
}

// Hit is a file that answers, with its best section.
type Hit struct {
	// Path is where the agent reads the file.
	Path string `json:"-"`
	// File is relative to the docs folder.
	File string `json:"file"`
	// Trail are the section's titles, outermost first, joined by " > ".
	Trail string `json:"trail"`
	// Snippet is the start of the section.
	Snippet string `json:"snippet"`
	// Score is the dot product with the question.
	Score float64 `json:"score"`
}

// Searcher answers search_docs: the index itself or the indexer, over HTTP.
type Searcher interface {
	// Search returns the limit best files; a ServiceUnavailable error (NotReady) before the
	// first index, another error when the model fails.
	Search(ctx context.Context, question string, limit int) ([]Hit, error)
}

// Section is a markdown section of the docs.
type Section struct {
	// File is relative to the docs folder.
	File string
	// Trail are its titles, outermost first, joined by " > ".
	Trail string
	// Text is its body.
	Text string
}

// Content is what is embedded.
func (s Section) Content() string {
	content := s.File + "\n" + s.Trail + "\n" + s.Text
	if runes := []rune(content); len(runes) > MaxChars {
		return string(runes[:MaxChars])
	}
	return content
}

// Digest is the hash of Content, the key of its vector.
func (s Section) Digest() string {
	sum := sha256.Sum256([]byte(s.Content()))
	return hex.EncodeToString(sum[:])
}

var title = regexp.MustCompile(`^(#{1,6})\s+(.*)`)

// Sections returns every markdown section under folder, cut at the titles outside code blocks,
// files in name order.
func Sections(folder string) ([]Section, error) {
	var files []string
	err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var found []Section
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		name, _ := filepath.Rel(folder, file)
		found = append(found, split(filepath.ToSlash(name), string(content))...)
	}
	return found, nil
}

type heading struct {
	level int
	text  string
}

func split(name, text string) []Section {
	var found []Section
	var trail []heading
	var lines []string
	code := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "```") {
			code = !code
		}
		match := title.FindStringSubmatch(line)
		if code || match == nil {
			lines = append(lines, line)
			continue
		}
		found = appendSection(found, name, trail, lines)
		lines = nil
		level := len(match[1])
		var kept []heading
		for _, each := range trail {
			if each.level < level {
				kept = append(kept, each)
			}
		}
		trail = append(kept, heading{level, strings.TrimSpace(match[2])})
	}
	return appendSection(found, name, trail, lines)
}

func appendSection(found []Section, name string, trail []heading, lines []string) []Section {
	text := strings.TrimSpace(strings.Join(lines, "\n"))
	if text == "" {
		return found
	}
	titles := make([]string, len(trail))
	for i, each := range trail {
		titles[i] = each.text
	}
	return append(found, Section{File: name, Trail: strings.Join(titles, " > "), Text: text})
}
