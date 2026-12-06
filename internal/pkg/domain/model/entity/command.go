package entity

// DefaultInstructions is the agent's CLAUDE.md, relative to the marketplace root, when the
// tenant names none.
const DefaultInstructions = ".chat-agent/instructions.md"

// Command is how the bot answers, and what makes it one company's bot (the tenant).
//
// Tools is the closed list of tools the agent may use; Skill is needed to load skills.
// Credentials are the kinds the asking user must have saved before any answer;
// OptionalCredentials are used when saved and asked for by the agent only when the question
// needs them. Models is the default model of each AI; IA and Model are the AI and the model this
// question runs on (the first AI and its default as loaded).
//
// Instructions is the agent's CLAUDE.md relative to the marketplace root; AllowedSites are
// always open in the browser MCP (Playwright globs); GeminiProject is the Google Cloud project
// of the Gemini login (empty: the user's own); DependencyMarketplaces is where each marketplace
// the plugins depend on comes from (owner/repo on GitHub); WholeMarketplaces are those whose
// plugins are all installed; IssuesProject is the GitLab project of the learning queue (empty:
// the agent cannot learn); DocsPath is the folder search_docs indexes, relative to the
// marketplace root (empty: no index); Tokens are the user tokens the tenant declares.
type Command struct {
	// Name is the tenant name.
	Name string
	// Model is the model this question runs on.
	Model string
	// Tools are the tools the agent may use.
	Tools []string
	// MaxTurns caps the agent's turns.
	MaxTurns int
	// SystemPrompt is the agent's system prompt.
	SystemPrompt string
	// Credentials are the kinds every answer needs.
	Credentials []string
	// OptionalCredentials are the kinds used when saved.
	OptionalCredentials []string
	// Models is the default model of each AI.
	Models map[string]string
	// IA is the AI this question runs on.
	IA string
	// Instructions is the agent's CLAUDE.md, relative to the marketplace root.
	Instructions string
	// AllowedSites are always open in the browser MCP.
	AllowedSites []string
	// GeminiProject is the Google Cloud project of the Gemini login.
	GeminiProject string
	// DependencyMarketplaces maps each marketplace the plugins depend on to owner/repo.
	DependencyMarketplaces map[string]string
	// WholeMarketplaces are the marketplaces whose plugins are all installed.
	WholeMarketplaces []string
	// IssuesProject is the GitLab project of the learning queue.
	IssuesProject string
	// DocsPath is the folder search_docs indexes.
	DocsPath string
	// Tokens are the user tokens the tenant declares, by name.
	Tokens map[string]CredentialKind
}

// Kinds returns every credential kind of this tenant: the AI logins and its tokens.
func (c Command) Kinds() map[string]CredentialKind {
	kinds := Builtins(c.GeminiProject)
	for name, kind := range c.Tokens {
		kinds[name] = kind
	}
	return kinds
}

// On returns the command on ia with model.
func (c Command) On(ia, model string) Command {
	c.IA = ia
	c.Model = model
	return c
}
