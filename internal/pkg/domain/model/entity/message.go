package entity

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Message is one text a person reads, by id, with its English default. Each {name} in the
// text is a placeholder the bot fills; a tenant text of the id holds the same ones.
type Message struct {
	// ID names the message in the tenant's messages.
	ID string
	// Default is the text when the tenant sets none.
	Default string
}

// The ids of the texts a person reads.
const (
	MsgUsage                = "usage"
	MsgNoCommands           = "no_commands"
	MsgNoSync               = "no_sync"
	MsgSyncing              = "syncing"
	MsgSynced               = "synced"
	MsgSyncFailed           = "sync_failed"
	MsgClosed               = "closed"
	MsgThreadSubject        = "thread_subject"
	MsgCloseFailed          = "close_failed"
	MsgWorking              = "working"
	MsgAnswerFailed         = "answer_failed"
	MsgCredentialsFailed    = "credentials_failed"
	MsgWelcome              = "welcome"
	MsgWelcomeInSpace       = "welcome_in_space"
	MsgPrivateOnly          = "private_only"
	MsgLeaked               = "leaked"
	MsgNotPasted            = "not_pasted"
	MsgNoOAuth              = "no_oauth"
	MsgPasteCode            = "paste_code"
	MsgTokenRejected        = "token_rejected"
	MsgTokenSaving          = "token_saving"
	MsgTokenSaveFailed      = "token_save_failed"
	MsgTokenSaved           = "token_saved"
	MsgTokenTitle           = "token_title"
	MsgTokenLastStep        = "token_last_step"
	MsgOAuthLastStep        = "oauth_last_step"
	MsgLoginGuide           = "login_guide"
	MsgNotAFile             = "not_a_file"
	MsgIncomplete           = "incomplete_file"
	MsgWrongFile            = "wrong_file"
	MsgWrongToken           = "wrong_token"
	MsgNotALogin            = "not_a_login"
	MsgIAHelp               = "ia_help"
	MsgModelHelp            = "model_help"
	MsgDefaultMark          = "default_mark"
	MsgListOr               = "list_or"
	MsgIANeedsToken         = "ia_needs_token"
	MsgIANeedsTokenInSpace  = "ia_needs_token_in_space"
	MsgIASaving             = "ia_saving"
	MsgIASaveFailed         = "ia_save_failed"
	MsgIASaved              = "ia_saved"
	MsgModelOfOtherIA       = "model_of_other_ia"
	MsgModelSaving          = "model_saving"
	MsgModelSaveFailed      = "model_save_failed"
	MsgModelSaved           = "model_saved"
	MsgSigningIn            = "signing_in"
	MsgSignInRefused        = "sign_in_refused"
	MsgSignInFailed         = "sign_in_failed"
	MsgSignedIn             = "signed_in"
	MsgDriveUnsupported     = "drive_unsupported"
	MsgDownloadFailed       = "download_failed"
	MsgNoMedia              = "no_media"
	MsgFileFailed           = "file_failed"
	MsgAttachmentName       = "attachment_name"
	MsgFilesHeader          = "files_header"
	MsgImageAlt             = "image_alt"
	MsgGeminiNoModel        = "gemini_no_model"
	MsgClaudeTitle          = "claude_title"
	MsgClaudeStep1          = "claude_step_1"
	MsgClaudeStep2          = "claude_step_2"
	MsgClaudeStep3          = "claude_step_3"
	MsgClaudeStep4          = "claude_step_4"
	MsgClaudeButton         = "claude_button"
	MsgClaudeAccount        = "claude_account"
	MsgGeminiTitle          = "gemini_title"
	MsgGeminiStep1          = "gemini_step_1"
	MsgGeminiStep2          = "gemini_step_2"
	MsgGeminiStep2NoProject = "gemini_step_2_no_project"
	MsgGeminiStep3          = "gemini_step_3"
	MsgGeminiStep4          = "gemini_step_4"
	MsgGeminiButton         = "gemini_button"
	MsgGeminiAccount        = "gemini_account"
	MsgProjectTitle         = "gemini_project_title"
	MsgProjectStep1         = "gemini_project_step_1"
	MsgProjectStep2         = "gemini_project_step_2"
	MsgProjectStep3         = "gemini_project_step_3"
	MsgProjectInvalid       = "gemini_project_invalid"
	MsgWebhookHelp          = "webhook_help"
	MsgWebhookSpaceID       = "webhook_space_id"
	MsgWebhookPrivateOnly   = "webhook_private_only"
	MsgWebhookIssued        = "webhook_issued"
	MsgWebhookRevoked       = "webhook_revoked"
	MsgWebhookBadSystem     = "webhook_bad_system"
	MsgWebhookStoreFailed   = "webhook_store_failed"
	MsgOAuthDone            = "oauth_done"
	MsgOAuthFailed          = "oauth_failed"
	MsgOAuthOff             = "oauth_off"
	MsgOAuthIncomplete      = "oauth_incomplete"
	MsgLearningOpened       = "learning_opened"
)

// Messages are every text a person reads, in the order the docs list them.
var Messages = []Message{
	{MsgUsage, "Send me your question in plain text (in a space, mention me with @). /token explains" +
		" how to add your tokens; /ia switches the AI (claude or gemini); /model switches the model." +
		" I remember the subject: in a space, while it is the same thread; in private, until 30 min" +
		" without a message or until you send /new."},
	{MsgNoCommands, "I have no other commands, only /token, /ia, /model, /new and /sync. {usage}"},
	{MsgNoSync, "I do not refresh the marketplace here: it is fixed in this install."},
	{MsgSyncing, "Refreshing the marketplace..."},
	{MsgSynced, "Marketplace updated: {commit}."},
	{MsgSyncFailed, "I could not refresh the marketplace: {error}"},
	{MsgClosed, "Subject closed: the next question starts from scratch."},
	{MsgThreadSubject, "Here the subject is the thread: to start from scratch, ask outside of it."},
	{MsgCloseFailed, "I could not close the subject: {error}"},
	{MsgWorking, "..."},
	{MsgAnswerFailed, "I could not answer: {error}"},
	{MsgCredentialsFailed, "I could not read your credentials: {error}"},
	{MsgWelcome, "Hi! I answer with your own account, never with a shared one. Before I answer," +
		" you still need to add:\n\n{guides}"},
	{MsgWelcomeInSpace, "Hi! I answer with your own account, never with a shared one. Before I" +
		" answer, you still need to add: {kinds}. {private_only}"},
	{MsgPrivateOnly, "I only set up tokens in private, never in a space with other people: message" +
		" me directly and I will show you the steps there."},
	{MsgLeaked, "The token you sent is visible in the space: revoke it and make a new one. {private_only}"},
	{MsgNotPasted, "{kind} is not pasted: authorize it through the link.\n\n{guide}"},
	{MsgNoOAuth, "I cannot connect {kind} in this install."},
	{MsgPasteCode, "Click the button, sign in and authorize. The page shows a code: copy it and" +
		" paste it here, in a private message to me."},
	{MsgTokenRejected, "I did not save your {kind} token: {problem}\n\n{guide}"},
	{MsgTokenSaving, "Saving your {kind} token..."},
	{MsgTokenSaveFailed, "I could not save your {kind} token: {error}"},
	{MsgTokenSaved, "Your {kind} token is saved. {usage}"},
	{MsgTokenTitle, "Token {kind}"},
	{MsgTokenLastStep, "Here, in a private message to me, send /token {kind} followed by the token," +
		" like this: `/token {kind} {sample}...`"},
	{MsgOAuthLastStep, "Open this link (only yours, valid for 1 hour) and authorize: {link}"},
	{MsgLoginGuide, "*{button}*: sign in with {account}."},
	{MsgNotAFile, "this is not the content of the file (it must start with { and end with })."},
	{MsgIncomplete, "the file came incomplete: copy all of it."},
	{MsgWrongFile, "this is not the file the steps make."},
	{MsgWrongToken, "this does not look like the token the steps make."},
	{MsgNotALogin, "this is not a {kind} login: paste what the steps copy."},
	{MsgIAHelp, "Your AI: {ia}{default}. To switch, send /ia and the name: {names}."},
	{MsgModelHelp, "Your model: {model}{default}. To switch, send /model and the name: {names}."},
	{MsgDefaultMark, " (default)"},
	{MsgListOr, "{items} or {last}"},
	{MsgIANeedsToken, "To use {ia}, first add:\n\n{guides}"},
	{MsgIANeedsTokenInSpace, "To use {ia}, first add the {kind} token. {private_only}"},
	{MsgIASaving, "Saving the AI {ia}..."},
	{MsgIASaveFailed, "I could not save the AI: {error}"},
	{MsgIASaved, "Done: I answer you with {ia}."},
	{MsgModelOfOtherIA, "{model} belongs to {ia}: send /ia {ia} first."},
	{MsgModelSaving, "Saving the model {model}..."},
	{MsgModelSaveFailed, "I could not save the model: {error}"},
	{MsgModelSaved, "Done: I answer you with {model}."},
	{MsgSigningIn, "Signing in to {ia}..."},
	{MsgSignInRefused, "I did not sign in to {ia}: {error}.\n\n{guides}"},
	{MsgSignInFailed, "I could not sign in to {ia}: {error}"},
	{MsgSignedIn, "Done: {ia} is connected. Send your question."},
	{MsgDriveUnsupported, "I did not read {names}: I cannot open Google Drive files yet. Upload the" +
		" file to the conversation instead."},
	{MsgDownloadFailed, "I could not download the attachment {name}: {error}"},
	{MsgNoMedia, "this mode does not download attachments"},
	{MsgFileFailed, "I could not deliver the file {name}."},
	{MsgAttachmentName, "the attachment"},
	{MsgFilesHeader, "Files (links last 7 days)"},
	{MsgImageAlt, "Image {number} of the answer"},
	{MsgGeminiNoModel, "the model {model} is not available in Gemini. Switch it with /model (e.g." +
		" /model flash)."},
	{MsgClaudeTitle, "Claude token (answers use your own Claude subscription)"},
	{MsgClaudeStep1, "Install Claude Code on your computer (Windows, Mac or Linux): https://claude.com/claude-code"},
	{MsgClaudeStep2, "Open the terminal (on Windows, PowerShell; on Mac, the Terminal app) and run:" +
		" `claude setup-token`"},
	{MsgClaudeStep3, "The browser opens: sign in with your Claude account and authorize."},
	{MsgClaudeStep4, "Back in the terminal, copy the token it shows (it starts with sk-ant-oat and" +
		" lasts 1 year)."},
	{MsgClaudeButton, "Use Claude"},
	{MsgClaudeAccount, "your Claude account (it needs a Claude subscription)"},
	{MsgGeminiTitle, "Gemini login (answers use your own Google account)"},
	{MsgGeminiStep1, "Install Node.js on your computer: https://nodejs.org"},
	{MsgGeminiStep2, "Open the terminal and run the command below. On Mac and Linux:" +
		" `GOOGLE_CLOUD_PROJECT={project} npx -y @google/gemini-cli`\nOn Windows (PowerShell):" +
		" `$env:GOOGLE_CLOUD_PROJECT=\"{project}\"; npx -y @google/gemini-cli`"},
	{MsgGeminiStep2NoProject, "Open the terminal and run the command below, with your project ID" +
		" (/token gemini_project) in place of {project}. On Mac and Linux:" +
		" `GOOGLE_CLOUD_PROJECT={project} npx -y @google/gemini-cli`\nOn Windows (PowerShell):" +
		" `$env:GOOGLE_CLOUD_PROJECT=\"{project}\"; npx -y @google/gemini-cli`"},
	{MsgGeminiStep3, "Choose Sign in with Google, sign in with your company Google account and, when" +
		" it shows Plan: Gemini Code Assist, leave with /quit."},
	{MsgGeminiStep4, "Copy the whole content of the login file. On Mac and Linux:" +
		" `cat ~/.gemini/oauth_creds.json`\nOn Windows (PowerShell):" +
		" `Get-Content $env:USERPROFILE\\.gemini\\oauth_creds.json`"},
	{MsgGeminiButton, "Use Gemini"},
	{MsgGeminiAccount, "your company Google account"},
	{MsgProjectTitle, "Your Google Cloud project for Gemini (answers run on your own project)"},
	{MsgProjectStep1, "Open https://console.cloud.google.com and, in the project picker at the top," +
		" choose the Google Cloud project where you use Gemini Code Assist."},
	{MsgProjectStep2, "Copy its project ID (the ID column, like my-project-123; not the project name)."},
	{MsgProjectStep3, "You need the role Gemini for Google Cloud User (roles/cloudaicompanion.user)" +
		" on that project; if Gemini answers permission denied, ask your Google Cloud admin for it."},
	{MsgProjectInvalid, "this is not a Google Cloud project ID (like my-project-123: lowercase" +
		" letters, digits and hyphens)."},
	{MsgWebhookHelp, "/webhook <system> (in private) makes the token a system uses to send messages" +
		" through me; /webhook revoke <system> turns it off. Inside a group, /webhook alone shows" +
		" the group id."},
	{MsgWebhookSpaceID, "This group's id for the webhook: {space}. The system sends" +
		` {"to": "{space}", "text": "..."}.`},
	{MsgWebhookPrivateOnly, "I only show webhook tokens in private: message me directly and send" +
		" /webhook {system}."},
	{MsgWebhookIssued, "Token of the system {system} (keep it now, I do not show it again; making" +
		" another one revokes this one):\n{token}\n\nPOST {url}\nAuthorization: Bearer <token>\n" +
		`{"to": "the person's email" or "spaces/...", "text": "..."}` + "\n\nThe person must have" +
		" talked to me in private before; for a group, I must be in it."},
	{MsgWebhookRevoked, "Webhook of the system {system} revoked: the old token no longer works."},
	{MsgWebhookBadSystem, "Invalid system name: use lowercase letters, digits and hyphens (up to" +
		" 40), for example monitoring-alerts."},
	{MsgWebhookStoreFailed, "I could not store the token: {error}"},
	{MsgOAuthDone, "{kind} is connected. Go back to the chat and ask again."},
	{MsgOAuthFailed, "I could not connect: {reason}. Ask for a new link in the chat."},
	{MsgOAuthOff, "OAuth is off"},
	{MsgOAuthIncomplete, "incomplete authorization"},
	{MsgLearningOpened, "New request in the learning queue: <{link}|{title}>"},
}

// placeholder is one {name} of a message.
var placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)

// defaults is the default text of each message id.
var defaults = func() map[string]string {
	texts := make(map[string]string, len(Messages))
	for _, message := range Messages {
		texts[message.ID] = message.Default
	}
	return texts
}()

// Placeholders returns the {name} placeholders of text, sorted, each once.
func Placeholders(text string) []string {
	var names []string
	for _, match := range placeholder.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(names, match[1]) {
			names = append(names, match[1])
		}
	}
	sort.Strings(names)
	return names
}

// Texts are the tenant's own texts by message id; a missing id, or nil Texts, says the default.
type Texts map[string]string

// CheckTexts fails when an id is not a message or its text does not hold exactly the
// placeholders of the default.
func CheckTexts(texts map[string]string) error {
	ids := make([]string, 0, len(texts))
	for id := range texts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		standard, ok := defaults[id]
		if !ok {
			return fmt.Errorf("unknown message: %s", id)
		}
		want, got := Placeholders(standard), Placeholders(texts[id])
		if !slices.Equal(want, got) {
			return fmt.Errorf("message %s: placeholders %s, want %s", id, braces(got), braces(want))
		}
	}
	return nil
}

func braces(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "{" + name + "}"
	}
	return strings.Join(quoted, " ")
}

// Say returns the text of id with each {name} replaced; values are name, value pairs.
func (t Texts) Say(id string, values ...string) string {
	text, ok := t[id]
	if !ok {
		text, ok = defaults[id]
	}
	if !ok {
		panic("unknown message: " + id)
	}
	if len(values) == 0 {
		return text
	}
	pairs := make([]string, 0, len(values))
	for i := 0; i+1 < len(values); i += 2 {
		pairs = append(pairs, "{"+values[i]+"}", values[i+1])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// Either joins names as "a, b or c" in the tenant's words.
func (t Texts) Either(names []string) string {
	last := len(names) - 1
	if last == 0 {
		return names[0]
	}
	return t.Say(MsgListOr, "items", strings.Join(names[:last], ", "), "last", names[last])
}
