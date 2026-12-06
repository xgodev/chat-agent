package docs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, dir, name, text string) {
	path := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
}

func TestSections(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "b.md", "intro\r\n# Top\nbody\n## Sub\n```\n# not a title\n```\n### Deep\n\n## Other\nlast\n")
	write(t, dir, "a/x.md", "# Only\ntext")
	write(t, dir, "skip.txt", "# no")
	found, err := Sections(dir)
	require.NoError(t, err)
	assert.Equal(t, []Section{
		{File: "a/x.md", Trail: "Only", Text: "text"},
		{File: "b.md", Text: "intro"},
		{File: "b.md", Trail: "Top", Text: "body"},
		{File: "b.md", Trail: "Top > Sub", Text: "```\n# not a title\n```"},
		{File: "b.md", Trail: "Top > Other", Text: "last"},
	}, found)
}

func TestSectionsFail(t *testing.T) {
	_, err := Sections(filepath.Join(t.TempDir(), "none"))
	assert.Error(t, err)

	dir := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "broken.md")))
	_, err = Sections(dir)
	assert.Error(t, err)
}

func TestContent(t *testing.T) {
	section := Section{File: "a.md", Trail: "T", Text: "x"}
	assert.Equal(t, "a.md\nT\nx", section.Content())
	assert.Len(t, section.Digest(), 64)
	long := Section{File: "a.md", Text: strings.Repeat("é", MaxChars)}
	assert.Len(t, []rune(long.Content()), MaxChars)
}
