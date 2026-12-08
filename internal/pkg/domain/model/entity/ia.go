package entity

import (
	"fmt"
	"strings"
)

// IACommand is the slash command that switches the user's AI.
const IACommand = "ia"

// IAKind is the key of the user's AI in the credentials store, beside their tokens.
const IAKind = "ia"

// IA is one AI: the credential kind that pays for its answers, the other kinds its answers
// need (Needs) and the model aliases /model accepts while it is chosen (its default model is in
// the tenant file).
type IA struct {
	// Name is how the user names the AI.
	Name string
	// Credential is the credential kind of the AI's login.
	Credential string
	// Needs are the other credential kinds every answer of the AI needs.
	Needs []string
	// Models are the model aliases of the AI's CLI.
	Models []string
}

// IAs are the AIs the bot answers with, in the order it learned them.
var IAs = []IA{
	// Aliases the Claude CLI resolves to the latest model of each family.
	{Name: "claude", Credential: "claude", Models: []string{"opus", "sonnet", "haiku"}},
	// Aliases the Gemini CLI resolves the same way; it answers on the person's own project.
	{Name: "gemini", Credential: "gemini", Needs: []string{GeminiProjectKind}, Models: []string{"pro", "flash", "flash-lite"}},
}

// DefaultIA is the AI of a command as loaded and of saved history without one: the first one
// the bot learned (Claude), so nothing changes for whoever used the bot before /ia.
var DefaultIA = IAs[0].Name

// IACredentials are the credential kinds of every AI: without any of them, the bot teaches all.
func IACredentials() []string {
	names := make([]string, 0, len(IAs))
	for _, ia := range IAs {
		names = append(names, ia.Credential)
	}
	return names
}

// FindIA returns the AI named name exactly.
func FindIA(name string) (IA, bool) {
	for _, ia := range IAs {
		if ia.Name == name {
			return ia, true
		}
	}
	return IA{}, false
}

// PickIA returns the AI named in text (any case, spaces around).
func PickIA(text string) (IA, bool) {
	return FindIA(strings.ToLower(strings.TrimSpace(text)))
}

// IAHelp tells the user's AI and how to change it.
func IAHelp(current IA, isDefault bool) string {
	names := make([]string, 0, len(IAs))
	for _, ia := range IAs {
		names = append(names, ia.Name)
	}
	return fmt.Sprintf("Your AI: %s%s. To switch, send /%s and the name: %s.",
		current.Name, mark(isDefault), IACommand, either(names))
}

// ModelCommand is the slash command that switches the user's model.
const ModelCommand = "model"

// ModelKind is the key of the user's model in the credentials store, beside their tokens.
const ModelKind = "model"

// PickModel returns the model of ia named in text (any case, spaces around).
func PickModel(text string, ia IA) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(text))
	return name, ia.HasModel(name)
}

// HasModel tells whether name is one of the AI's models.
func (ia IA) HasModel(name string) bool {
	for _, model := range ia.Models {
		if model == name {
			return true
		}
	}
	return false
}

// ModelOwner returns the AI whose models include the one named in text.
func ModelOwner(text string) (IA, bool) {
	name := strings.ToLower(strings.TrimSpace(text))
	for _, ia := range IAs {
		if ia.HasModel(name) {
			return ia, true
		}
	}
	return IA{}, false
}

// ModelHelp tells the user's model and how to change it, among the models of ia.
func ModelHelp(current string, isDefault bool, ia IA) string {
	return fmt.Sprintf("Your model: %s%s. To switch, send /%s and the name: %s.",
		current, mark(isDefault), ModelCommand, either(ia.Models))
}

func mark(isDefault bool) string {
	if isDefault {
		return " (default)"
	}
	return ""
}

// either joins names as "a, b or c".
func either(names []string) string {
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " or " + names[last]
}
