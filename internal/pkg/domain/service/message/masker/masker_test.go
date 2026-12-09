package masker

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSecrets(t *testing.T) {
	login := `{"access_token":"ya29.access-value","refresh_token":"1//refresh-value","scopes":["a"],"n":1}`
	got := Secrets("glpat-stored", " short ", "glpat-stored", login, `["inside-list"]`)
	assert.ElementsMatch(t, []string{"glpat-stored", login, "ya29.access-value",
		"1//refresh-value", "inside-list", `["inside-list"]`}, got)
	assert.Empty(t, Secrets("abc", ""))
}

func TestMaskSecrets(t *testing.T) {
	assert.Equal(t, "key [masked] and [masked]!",
		Mask("key abcdef-123 and abcdef-123-long!", []string{"abcdef-123", "abcdef-123-long", "abc"}))
}

func TestMaskShapes(t *testing.T) {
	for _, key := range []string{
		"-----BEGIN PRIVATE KEY-----\nMIIE\n-----END PRIVATE KEY-----",
		"sk-ant-oat01-AAAAAAAAAAAAAAAAAAAA",
		"sk-proj" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"glpat-AAAAAAAAAAAAAAAAAAAA",
		"ghp_" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"github_pat_" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"ya29.a0AfH6SMBAAAAAAAAAAAAAAAAA",
		"1//0gAAAAAAAAAAAAAAAAAAAA",
		"AIza" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"xoxb-1234567890-abc",
		"ATATT" + "AAAAAAAAAAAAAAAAAAAAAAAA",
		"AKIA" + "AAAAAAAAAAAAAAAA",
		"eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.c2lnbmF0dXJlMTIz",
	} {
		assert.Equal(t, "x "+Masked+" y", Mask("x "+key+" y", nil), key)
	}
	assert.Equal(t, "x "+Masked, Mask("x -----BEGIN RSA PRIVATE KEY-----\nMIIE cut", nil), "a cut key is masked to the end")
	assert.Equal(t, "Authorization: Bearer "+Masked, Mask("Authorization: Bearer abcdefghijklmnopqrstuvwxyz", nil))
	assert.Equal(t, `{"refresh_token": "`+Masked+`"}`, Mask(`{"refresh_token": "abcdefghijkl"}`, nil))
	assert.Equal(t, "password="+Masked, Mask("password=hunter2hunter2", nil))
	assert.Equal(t, "an ordinary sentence with sk- and a token word", Mask("an ordinary sentence with sk- and a token word", nil))
}

func TestContent(t *testing.T) {
	got, ok := Content([]byte("token abcdef-123"), []string{"abcdef-123"})
	assert.True(t, ok)
	assert.Equal(t, "token "+Masked, string(got))

	binary := []byte{0xff, 0xfe, 'a', 'b', 'c', 'd', 'e', 'f', '-', '1'}
	got, ok = Content(binary, []string{"abc", "abcdef-1"})
	assert.False(t, ok)
	assert.Nil(t, got)

	got, ok = Content(binary, []string{"zzzzzzzz"})
	assert.True(t, ok)
	assert.Equal(t, binary, got)
}
