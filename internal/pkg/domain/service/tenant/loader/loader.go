package loader

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

var (
	// fields is every field a tenant entry may hold.
	fields = []string{
		"models", "tools", "max_turns", "system_prompt", "credentials", "optional_credentials",
		"instructions", "allowed_sites", "dependency_marketplaces",
		"whole_marketplaces", "issues_project", "docs_path", "tokens", "messages",
	}
	// required are the fields every tenant entry must hold.
	required = []string{"models", "tools", "max_turns", "system_prompt", "credentials"}
	// tokenFields is every field a token may hold; env is required unless oauth.
	tokenFields = []string{"env", "title", "steps", "sample", "use", "email_env", "hosts", "oauth", "check", "refresh"}
	// checkFields is every field of a token's check.
	checkFields = []string{"required", "equals", "pattern", "message"}
	// refreshFields is every field of a token's refresh; url and body are required.
	refreshFields = []string{"url", "body", "form", "answer", "margin", "on_save", "cookie", "bare"}
	// oauthFields is every field of a token's oauth; the four endpoints are required.
	oauthFields = []string{"mcp_url", "authorize", "token", "register", "scope", "resource", "params"}
	// tenantName goes into secret and object names: lowercase, digits and inner -.
	tenantName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	nonWord    = regexp.MustCompile(`\W`)
)

// OAuthEnv is the env var an oauth token reaches the agent in when the tenant names none.
const OAuthEnv = "CHAT_AGENT_OAUTH_%s"

// New reads the tenant of the file o names.
// @Provide(index=0)
func New(o *Options) (*entity.Command, error) {
	data, err := os.ReadFile(o.File)
	if err != nil {
		return nil, errors.NewNotValid(err, "tenant file")
	}
	return Parse(data)
}

// Parse returns the one command of a tenant file. It fails with NotValid when the file does not
// hold exactly one entry, when a field is unknown, of the wrong type or missing, when models
// does not name exactly the bot's AIs, or when credentials name a kind that is neither built in
// nor a token of the tenant.
func Parse(data []byte) (*entity.Command, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var raw map[string]map[string]any
	if err := decoder.Decode(&raw); err != nil {
		return nil, errors.NewNotValid(err, "tenant file")
	}
	names := make([]string, 0, len(raw))
	for name, entry := range raw {
		if !tenantName.MatchString(name) {
			return nil, errors.NotValidf("tenant name %q: use 1-40 of a-z, 0-9 and inner -", name)
		}
		if err := known("unknown field", entry, fields); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) != 1 {
		return nil, errors.NotValidf("expected exactly one command, got: %s", or(strings.Join(names, ", "), "none"))
	}
	command, err := parseCommand(names[0], raw[names[0]])
	if err != nil {
		return nil, err
	}
	kinds := command.Kinds()
	for _, kind := range append(slices.Clone(command.Credentials), command.OptionalCredentials...) {
		if _, ok := kinds[kind]; !ok {
			return nil, errors.NotValidf("unknown credential: %s", kind)
		}
	}
	return command, nil
}

func parseCommand(name string, entry map[string]any) (*entity.Command, error) {
	for _, field := range required {
		if _, ok := entry[field]; !ok {
			return nil, errors.NotValidf("missing field: %s", field)
		}
	}
	p := &parser{}
	models := p.models(entry["models"])
	command := &entity.Command{
		Name:                   name,
		Models:                 models,
		IA:                     entity.DefaultIA,
		Model:                  models[entity.DefaultIA],
		Tools:                  p.strings(entry["tools"]),
		MaxTurns:               p.integer(entry["max_turns"], 0),
		SystemPrompt:           text(entry["system_prompt"]),
		Credentials:            p.strings(entry["credentials"]),
		OptionalCredentials:    p.strings(or[any](entry["optional_credentials"], []any{})),
		Instructions:           text(or[any](entry["instructions"], entity.DefaultInstructions)),
		AllowedSites:           p.strings(or[any](entry["allowed_sites"], []any{})),
		DependencyMarketplaces: p.mapping(or[any](entry["dependency_marketplaces"], map[string]any{})),
		WholeMarketplaces:      p.strings(or[any](entry["whole_marketplaces"], []any{})),
		IssuesProject:          optional(entry["issues_project"]),
		DocsPath:               optional(entry["docs_path"]),
	}
	messages := p.mapping(or[any](entry["messages"], map[string]any{}))
	if p.err != nil {
		return nil, p.err
	}
	if err := entity.CheckTexts(messages); err != nil {
		return nil, errors.NewNotValid(err, "messages")
	}
	command.Texts = messages
	tokens, err := parseTokens(or[any](entry["tokens"], map[string]any{}), command.Texts)
	if err != nil {
		return nil, err
	}
	command.Tokens = tokens
	return command, nil
}

func parseTokens(value any, texts entity.Texts) (map[string]entity.CredentialKind, error) {
	p := &parser{}
	entries := p.object(value)
	if p.err != nil {
		return nil, p.err
	}
	tokens := make(map[string]entity.CredentialKind, len(entries))
	for name, entry := range entries {
		kind, err := parseToken(name, entry, texts)
		if err != nil {
			return nil, err
		}
		tokens[name] = kind
	}
	return tokens, nil
}

func parseToken(name string, value any, texts entity.Texts) (entity.CredentialKind, error) {
	p := &parser{}
	entry := p.object(value)
	if p.err != nil {
		return entity.CredentialKind{}, p.err
	}
	if err := known(fmt.Sprintf("token %s: unknown field", name), entry, tokenFields); err != nil {
		return entity.CredentialKind{}, err
	}
	if _, builtin := entity.Builtins(nil)[name]; builtin {
		return entity.CredentialKind{}, errors.NotValidf("token %s: reserved name", name)
	}
	kind := entity.CredentialKind{
		Name:     name,
		Title:    text(or[any](entry["title"], texts.Say(entity.MsgTokenTitle, "kind", name))),
		Steps:    p.strings(or[any](entry["steps"], []any{})),
		Sample:   text(or[any](entry["sample"], "")),
		Use:      text(or[any](entry["use"], "")),
		EmailEnv: text(or[any](entry["email_env"], "")),
		Hosts:    p.strings(or[any](entry["hosts"], []any{})),
		Texts:    texts,
	}
	if oauth, ok := entry["oauth"]; ok {
		kind.OAuth = p.oauth(name, oauth)
	}
	if refresh, ok := entry["refresh"]; ok {
		kind.Refresh = p.refresh(name, refresh)
	}
	check := p.check(name, or[any](entry["check"], map[string]any{}))
	check.Texts = texts
	if p.err != nil {
		return entity.CredentialKind{}, p.err
	}
	if kind.Refresh != nil && kind.OAuth != nil {
		return entity.CredentialKind{}, errors.NotValidf("token %s: oauth and refresh do not go together", name)
	}
	env, err := tokenEnv(name, entry["env"], kind.OAuth)
	if err != nil {
		return entity.CredentialKind{}, err
	}
	kind.Env = env
	kind.Check = checker(name, check, kind.Refresh)
	return kind, nil
}

// tokenEnv is a token's env var: required unless oauth, which has a default.
func tokenEnv(name string, env any, oauth *entity.OAuthServer) (string, error) {
	if env != nil {
		return text(env), nil
	}
	if oauth == nil {
		return "", errors.NotValidf("token %s: env is required", name)
	}
	return fmt.Sprintf(OAuthEnv, strings.ToUpper(nonWord.ReplaceAllString(name, "_"))), nil
}

// checker returns why a pasted value of the token name is not usable: a refresh token must hold
// a login, then check applies.
func checker(name string, check entity.TokenCheck, refresh *entity.TokenRefresh) func(string) string {
	return func(token string) string {
		if refresh != nil && refresh.Parse(token) == nil {
			return or(check.Message, check.Texts.Say(entity.MsgNotALogin, "kind", name))
		}
		return check.Problem(token)
	}
}

// parser converts JSON values, keeping the first error.
type parser struct {
	err error
}

func (p *parser) fail(err error) {
	if p.err == nil {
		p.err = err
	}
}

func (p *parser) object(value any) map[string]any {
	object, ok := value.(map[string]any)
	if !ok {
		p.fail(errors.NotValidf("expected an object, got %s", kindOf(value)))
	}
	return object
}

func (p *parser) mapping(value any) map[string]string {
	object := p.object(value)
	mapping := make(map[string]string, len(object))
	for key, item := range object {
		mapping[key] = text(item)
	}
	return mapping
}

func (p *parser) strings(value any) []string {
	list, ok := value.([]any)
	if !ok {
		p.fail(errors.NotValidf("expected a list, got %s", kindOf(value)))
	}
	items := make([]string, len(list))
	for i, item := range list {
		items[i] = text(item)
	}
	return items
}

func (p *parser) integer(value any, fallback int) int {
	number, err := strconv.Atoi(text(value))
	if err != nil {
		p.fail(errors.NewNotValid(err, "expected an integer"))
		return fallback
	}
	return number
}

func (p *parser) boolean(value any, fallback bool) bool {
	if value == nil {
		return fallback
	}
	switch v := value.(type) {
	case bool:
		return v
	case json.Number:
		return v.String() != "0"
	case string:
		return v != ""
	}
	return true
}

func (p *parser) pattern(what string, value any) *regexp.Regexp {
	source := text(or[any](value, ""))
	if source == "" {
		return nil
	}
	compiled, err := regexp.Compile("^(?:" + source + ")$")
	if err != nil {
		p.fail(errors.NewNotValid(err, what))
	}
	return compiled
}

// models is the default model of every AI, read from value.
func (p *parser) models(value any) map[string]string {
	object := p.object(value)
	if p.err != nil {
		return nil
	}
	for name := range object {
		if _, ok := entity.FindIA(name); !ok {
			p.fail(errors.NotValidf("unknown AI: %s", name))
		}
	}
	for _, ia := range entity.IAs {
		if _, ok := object[ia.Name]; !ok {
			p.fail(errors.NotValidf("no default model for the AI %s", ia.Name))
		}
	}
	return p.mapping(object)
}

// check is a token's check field: what a pasted value must look like.
func (p *parser) check(name string, value any) entity.TokenCheck {
	entry := p.object(value)
	if p.err != nil {
		return entity.TokenCheck{}
	}
	p.fail(known(fmt.Sprintf("token %s: unknown check field", name), entry, checkFields))
	return entity.TokenCheck{
		Required: p.strings(or[any](entry["required"], []any{})),
		Equals:   p.mapping(or[any](entry["equals"], map[string]any{})),
		Pattern:  p.pattern(fmt.Sprintf("token %s: check pattern", name), entry["pattern"]),
		Message:  text(or[any](entry["message"], "")),
	}
}

// refresh is a token's refresh field: how the bot renews a pasted login.
func (p *parser) refresh(name string, value any) *entity.TokenRefresh {
	entry := p.object(value)
	if p.err != nil {
		return nil
	}
	p.fail(known(fmt.Sprintf("token %s: unknown refresh field", name), entry, refreshFields))
	p.fail(missing(fmt.Sprintf("token %s: refresh needs", name), entry, "url", "body"))
	if p.err != nil {
		return nil
	}
	return &entity.TokenRefresh{
		URL:    text(entry["url"]),
		Body:   p.object(entry["body"]),
		Form:   p.boolean(entry["form"], false),
		Answer: text(or[any](entry["answer"], "")),
		Margin: p.integer(or[any](entry["margin"], json.Number("300")), 300),
		OnSave: p.boolean(entry["on_save"], true),
		Cookie: text(or[any](entry["cookie"], "")),
		Bare:   p.pattern(fmt.Sprintf("token %s: refresh bare", name), entry["bare"]),
	}
}

// oauth is a token's oauth field: the MCP server and its OAuth endpoints.
func (p *parser) oauth(name string, value any) *entity.OAuthServer {
	entry := p.object(value)
	if p.err != nil {
		return nil
	}
	p.fail(known(fmt.Sprintf("token %s: unknown oauth field", name), entry, oauthFields))
	p.fail(missing(fmt.Sprintf("token %s: oauth needs", name), entry, "mcp_url", "authorize", "token", "register"))
	if p.err != nil {
		return nil
	}
	return &entity.OAuthServer{
		MCPURL:    text(entry["mcp_url"]),
		Authorize: text(entry["authorize"]),
		Token:     text(entry["token"]),
		Register:  text(entry["register"]),
		Scope:     text(or[any](entry["scope"], "")),
		Resource:  text(or[any](entry["resource"], "")),
		Params:    p.mapping(or[any](entry["params"], map[string]any{})),
	}
}

// known fails when entry holds a field outside allowed.
func known(what string, entry map[string]any, allowed []string) error {
	var unknown []string
	for field := range entry {
		if !slices.Contains(allowed, field) {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return errors.NotValidf("%s: %s", what, strings.Join(unknown, ", "))
}

// missing fails when entry lacks one of names.
func missing(what string, entry map[string]any, names ...string) error {
	var absent []string
	for _, name := range names {
		if _, ok := entry[name]; !ok {
			absent = append(absent, name)
		}
	}
	if len(absent) == 0 {
		return nil
	}
	return errors.NotValidf("%s %s", what, strings.Join(absent, ", "))
}

// text is a JSON value as a string.
func text(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}

// optional is a JSON value as a string, empty when absent or null.
func optional(value any) string {
	if value == nil {
		return ""
	}
	return text(value)
}

// or is value, or fallback when value is the zero value.
func or[T comparable](value, fallback T) T {
	var zero T
	if value == zero {
		return fallback
	}
	return value
}

func kindOf(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case []any:
		return "list"
	case map[string]any:
		return "object"
	case string:
		return "string"
	case bool:
		return "bool"
	}
	return "number"
}
