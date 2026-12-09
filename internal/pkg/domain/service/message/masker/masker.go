// Package masker hides keys in what the bot posts to the chat. It is always on: no command,
// setting or tenant option turns it off, not even when the person asks to see their own key.
package masker

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Masked replaces each key found in a posted text.
const Masked = "[masked]"

// MinSecret is the shortest stored value masked; shorter ones would hide ordinary words.
const MinSecret = 6

// shapes are the strings that look like a key whoever owns it: OAuth access and refresh
// tokens, private keys, JWTs and the API tokens of the common providers.
var shapes = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*`),
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{16,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9_\-]{32,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_\-]{16,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{30,}`),
	regexp.MustCompile(`ya29\.[A-Za-z0-9_\-.]{16,}`),
	regexp.MustCompile(`1//[A-Za-z0-9_\-]{16,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_\-]{30,}`),
	regexp.MustCompile(`xox[abprs]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`ATATT[A-Za-z0-9_\-=]{20,}`),
	regexp.MustCompile(`A[KS]IA[0-9A-Z]{16}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`),
	regexp.MustCompile(`(?i)(bearer|basic|token)(\s+)[A-Za-z0-9._\-~+/]{20,}=*`),
	regexp.MustCompile(`(?i)("?(?:access_token|refresh_token|id_token|client_secret|private_key|api_key|apikey|password|secret)"?\s*[:=]\s*"?)[^\s",}]{8,}`),
}

// Secrets returns the values to mask of the stored credentials: each value itself and, for a
// JSON credential (a login with an access and a refresh token), each string inside it.
func Secrets(values ...string) []string {
	seen := map[string]bool{}
	var secrets []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		if len(value) >= MinSecret && !seen[value] {
			seen[value] = true
			secrets = append(secrets, value)
		}
	}
	for _, value := range values {
		add(value)
		var doc any
		if json.Unmarshal([]byte(value), &doc) == nil {
			walk(doc, add)
		}
	}
	return secrets
}

// walk calls add with each string inside doc.
func walk(doc any, add func(string)) {
	switch node := doc.(type) {
	case string:
		add(node)
	case map[string]any:
		for _, child := range node {
			walk(child, add)
		}
	case []any:
		for _, child := range node {
			walk(child, add)
		}
	}
}

// Mask returns text with each of secrets and each key-shaped string replaced by Masked.
func Mask(text string, secrets []string) string {
	ordered := append([]string{}, secrets...)
	// The longest first, so a value inside another is not masked by halves.
	sort.Slice(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
	for _, secret := range ordered {
		if len(secret) >= MinSecret {
			text = strings.ReplaceAll(text, secret, Masked)
		}
	}
	for i, shape := range shapes {
		if i >= len(shapes)-2 {
			// Keep the word before the value: "Bearer [masked]", "password: [masked]".
			text = shape.ReplaceAllString(text, "${1}${2}"+Masked)
			continue
		}
		text = shape.ReplaceAllString(text, Masked)
	}
	return text
}

// Content returns a file's content masked when it is text; binary content is kept, since a
// replacement would break it, unless it holds a secret, which drops it whole.
func Content(content []byte, secrets []string) ([]byte, bool) {
	if utf8.Valid(content) {
		return []byte(Mask(string(content), secrets)), true
	}
	for _, secret := range secrets {
		if len(secret) >= MinSecret && strings.Contains(string(content), secret) {
			return nil, false
		}
	}
	return content, true
}
