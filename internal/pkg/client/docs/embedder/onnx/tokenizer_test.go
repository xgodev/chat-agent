package onnx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

// tokenizerJSON is a tiny tokenizer.json; change edits its map before it is written.
func tokenizerJSON(t *testing.T, change func(map[string]any)) []byte {
	file := map[string]any{
		"added_tokens": []any{map[string]any{"id": 10, "content": "<x"}, map[string]any{"id": 11, "content": "<xy"}},
		"pre_tokenizer": map[string]any{"type": "Sequence", "pretokenizers": []any{
			map[string]any{"type": "Split", "pattern": map[string]any{"Regex": `\s?\w+`}},
			map[string]any{"type": "ByteLevel"},
		}},
		"model": map[string]any{
			"type":   "BPE",
			"vocab":  map[string]any{"a": 0, "b": 1, "ab": 2, "Ġ": 3, "Ġab": 4, "c": 5},
			"merges": []any{[]any{"a", "b"}, "Ġ ab"},
		},
	}
	if change != nil {
		change(file)
	}
	content, err := json.Marshal(file)
	require.NoError(t, err)
	return content
}

func writeTokenizer(t *testing.T, content []byte) string {
	path := filepath.Join(t.TempDir(), "tokenizer.json")
	require.NoError(t, os.WriteFile(path, content, 0o644))
	return path
}

func TestTokenizer(t *testing.T) {
	tokenizer, err := LoadTokenizer(writeTokenizer(t, tokenizerJSON(t, nil)), 100)
	require.NoError(t, err)
	assert.Equal(t, []int64{2, 4, 11, 5, 10}, tokenizer.Encode("ab ab!<xyc<x"))
	assert.Equal(t, []int64{1, 0}, tokenizer.Encode("ba"))
	assert.Empty(t, tokenizer.Encode(""))

	short, err := LoadTokenizer(writeTokenizer(t, tokenizerJSON(t, nil)), 2)
	require.NoError(t, err)
	assert.Equal(t, []int64{2, 4}, short.Encode("ab ab ab<x"))
}

func TestTokenizerErrors(t *testing.T) {
	_, err := LoadTokenizer(filepath.Join(t.TempDir(), "none.json"), 1)
	assert.Error(t, err)
	_, err = LoadTokenizer(writeTokenizer(t, []byte("{")), 1)
	assert.Error(t, err)

	model := func(key string, value any) func(map[string]any) {
		return func(file map[string]any) { file["model"].(map[string]any)[key] = value }
	}
	split := func(regex string) func(map[string]any) {
		return func(file map[string]any) {
			file["pre_tokenizer"] = map[string]any{"pretokenizers": []any{
				map[string]any{"type": "Split", "pattern": map[string]any{"Regex": regex}}}}
		}
	}
	for change, want := range map[*func(map[string]any)]string{
		ptr(model("type", "WordPiece")):                            `the tokenizer is "WordPiece", not BPE`,
		ptr(model("merges", []any{"a"})):                           "merge 0 is not a pair",
		ptr(func(f map[string]any) { delete(f, "pre_tokenizer") }): "the tokenizer has no split regex",
	} {
		_, err = LoadTokenizer(writeTokenizer(t, tokenizerJSON(t, *change)), 1)
		assert.EqualError(t, err, want)
		assert.True(t, errors.IsNotValid(err))
	}
	_, err = LoadTokenizer(writeTokenizer(t, tokenizerJSON(t, split("("))), 1)
	assert.Error(t, err)
}

func ptr[T any](v T) *T { return &v }
