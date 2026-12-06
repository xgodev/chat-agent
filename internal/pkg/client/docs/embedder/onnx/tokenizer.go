package onnx

import (
	"encoding/json"
	"os"
	"sort"
	"strings"

	"github.com/dlclark/regexp2"
	"golang.org/x/text/unicode/norm"
)

// Tokenizer is the byte-level BPE tokenizer of a tokenizer.json (the GPT-2 family: NFC,
// a split regex, byte-level symbols, merges by rank), the part the docs model needs.
type Tokenizer struct {
	vocab   map[string]int64
	ranks   map[[2]string]int
	added   []added
	pattern *regexp2.Regexp
	max     int
}

type added struct {
	content string
	id      int64
}

// tokenizerFile is the part of tokenizer.json the Tokenizer reads.
type tokenizerFile struct {
	AddedTokens []struct {
		ID      int64  `json:"id"`
		Content string `json:"content"`
	} `json:"added_tokens"`
	PreTokenizer struct {
		Pretokenizers []struct {
			Type    string `json:"type"`
			Pattern struct {
				Regex string `json:"Regex"`
			} `json:"pattern"`
		} `json:"pretokenizers"`
	} `json:"pre_tokenizer"`
	Model struct {
		Type   string            `json:"type"`
		Vocab  map[string]int64  `json:"vocab"`
		Merges []json.RawMessage `json:"merges"`
	} `json:"model"`
}

// byteRunes maps each byte to the printable rune GPT-2 gives it.
var byteRunes = func() [256]rune {
	var table [256]rune
	next := rune(256)
	for b := 0; b < 256; b++ {
		if (b >= '!' && b <= '~') || (b >= 0xA1 && b <= 0xAC) || (b >= 0xAE && b <= 0xFF) {
			table[b] = rune(b)
		} else {
			table[b] = next
			next++
		}
	}
	return table
}()

// LoadTokenizer reads path, keeping the first max tokens of each text.
func LoadTokenizer(path string, max int) (*Tokenizer, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file tokenizerFile
	if err := json.Unmarshal(content, &file); err != nil {
		return nil, err
	}
	if file.Model.Type != "BPE" {
		return nil, errorf("the tokenizer is %q, not BPE", file.Model.Type)
	}
	t := &Tokenizer{vocab: file.Model.Vocab, ranks: map[[2]string]int{}, max: max}
	for rank, raw := range file.Model.Merges {
		var pair []string
		if json.Unmarshal(raw, &pair) != nil {
			var joined string
			_ = json.Unmarshal(raw, &joined)
			pair = strings.SplitN(joined, " ", 2)
		}
		if len(pair) != 2 {
			return nil, errorf("merge %d is not a pair", rank)
		}
		t.ranks[[2]string{pair[0], pair[1]}] = rank
	}
	for _, step := range file.PreTokenizer.Pretokenizers {
		if step.Type == "Split" {
			if t.pattern, err = regexp2.Compile(step.Pattern.Regex, regexp2.None); err != nil {
				return nil, err
			}
		}
	}
	if t.pattern == nil {
		return nil, errorf("the tokenizer has no split regex")
	}
	for _, token := range file.AddedTokens {
		t.added = append(t.added, added{token.Content, token.ID})
	}
	sort.SliceStable(t.added, func(i, j int) bool { return len(t.added[i].content) > len(t.added[j].content) })
	return t, nil
}

// Encode returns the ids of text, at most max.
func (t *Tokenizer) Encode(text string) []int64 {
	var ids []int64
	for len(text) > 0 && len(ids) < t.max {
		at, token := t.nextAdded(text)
		for _, piece := range t.split(norm.NFC.String(text[:at])) {
			ids = append(ids, t.bpe(piece)...)
		}
		if token == nil {
			break
		}
		ids = append(ids, token.id)
		text = text[at+len(token.content):]
	}
	return ids[:min(len(ids), t.max)]
}

// nextAdded returns where the first added token of text starts (the longest there), or
// len(text) and nil.
func (t *Tokenizer) nextAdded(text string) (int, *added) {
	at, found := len(text), (*added)(nil)
	for i := range t.added {
		if index := strings.Index(text, t.added[i].content); index >= 0 && index < at {
			at, found = index, &t.added[i]
		}
	}
	return at, found
}

// split cuts text at the regex, keeping the text between two matches as a piece too.
func (t *Tokenizer) split(text string) []string {
	runes := []rune(text)
	var pieces []string
	last := 0
	match, _ := t.pattern.FindStringMatch(text)
	for match != nil {
		if match.Index > last {
			pieces = append(pieces, string(runes[last:match.Index]))
		}
		pieces = append(pieces, match.String())
		last = match.Index + match.Length
		match, _ = t.pattern.FindNextMatch(match)
	}
	if last < len(runes) {
		pieces = append(pieces, string(runes[last:]))
	}
	return pieces
}

// bpe merges the byte-level symbols of piece by rank and returns their ids.
func (t *Tokenizer) bpe(piece string) []int64 {
	var symbols []string
	for _, b := range []byte(piece) {
		symbols = append(symbols, string(byteRunes[b]))
	}
	for len(symbols) > 1 {
		best, at := -1, -1
		for i := 0; i+1 < len(symbols); i++ {
			if rank, ok := t.ranks[[2]string{symbols[i], symbols[i+1]}]; ok && (best < 0 || rank < best) {
				best, at = rank, i
			}
		}
		if at < 0 {
			break
		}
		merged := append(symbols[:at:at], symbols[at]+symbols[at+1])
		symbols = append(merged, symbols[at+2:]...)
	}
	ids := make([]int64, 0, len(symbols))
	for _, symbol := range symbols {
		if id, ok := t.vocab[symbol]; ok {
			ids = append(ids, id)
		}
	}
	return ids
}
