package receiver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	credentials "github.com/xgodev/chat-agent/internal/pkg/datastore/credential/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/oauth"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

const (
	ana     = "ana@example.com"
	dmSpace = "spaces/dm"
	posted  = "spaces/dm/messages/1"
)

var now = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

var down = errors.NewServiceUnavailable(nil, "store down")

// tenant is a command with one required pasted token (jira) and three optional ones: sso
// (email and use), notes (no use) and wiki (oauth).
func tenant() *entity.Command {
	return &entity.Command{
		Name:                "acme",
		Models:              map[string]string{"claude": "opus", "gemini": "pro"},
		IA:                  "claude",
		Model:               "opus",
		Credentials:         []string{"jira"},
		OptionalCredentials: []string{"sso", "notes", "wiki"},
		Tokens: map[string]entity.CredentialKind{
			"jira": {Name: "jira", Env: "JIRA_TOKEN", Title: "Jira", Sample: "atl", Steps: []string{"Open Jira."},
				Check: func(token string) string {
					if !strings.HasPrefix(token, "atl") {
						return "it starts with atl."
					}
					return ""
				}},
			"sso":   {Name: "sso", Env: "SSO_TOKEN", EmailEnv: "SSO_EMAIL", Title: "SSO", Use: "SSO_TOKEN: the person's SSO login."},
			"notes": {Name: "notes", Env: "NOTES_TOKEN", Title: "Notes"},
			"wiki":  {Name: "wiki", Env: "WIKI_TOKEN", Title: "Wiki", OAuth: &entity.OAuthServer{MCPURL: "https://wiki/mcp"}},
		},
	}
}

type fixture struct {
	t             *testing.T
	ctx           context.Context
	credentials   *fakeCredentials
	conversations *fakeConversations
	answerer      *fakeAnswerer
	replier       *fakeReplier
	outbox        *fakeOutbox
	deps          Deps
}

func setup(t *testing.T) *fixture {
	f := &fixture{
		t:   t,
		ctx: context.Background(),
		credentials: &fakeCredentials{Repository: credentials.New(),
			getErr: map[string]error{}, saveErr: map[string]error{}},
		conversations: newConversations(now),
		answerer:      &fakeAnswerer{},
		replier:       &fakeReplier{},
		outbox:        &fakeOutbox{},
	}
	f.deps = Deps{
		Command: tenant(), Answerer: f.answerer, Replier: f.replier, Credentials: f.credentials,
		Conversations: f.conversations, Outbox: f.outbox, Now: func() time.Time { return now },
	}
	return f
}

// save stores tokens for ana, by kind.
func (f *fixture) save(tokens ...string) *fixture {
	for i := 0; i < len(tokens); i += 2 {
		require.NoError(f.t, f.credentials.Repository.Save(f.ctx, ana, tokens[i], tokens[i+1]))
	}
	return f
}

func (f *fixture) receive(request entity.ChatRequest) entity.Reply {
	if request.User == "" {
		request.User = ana
	}
	if request.Space == "" {
		request.Space = dmSpace
	}
	return New(f.deps).Receive(f.ctx, request)
}

// follow runs the reply's followup and returns its error and the last update.
func (f *fixture) follow(reply entity.Reply) (entity.Update, error) {
	require.NotNil(f.t, reply.Followup)
	err := reply.Followup(f.ctx, posted)
	require.NotEmpty(f.t, f.replier.updates)
	return f.replier.last(), err
}

func dm(question string) entity.ChatRequest {
	return entity.ChatRequest{Question: question, Direct: true}
}

func command(name, question string, direct bool) entity.ChatRequest {
	return entity.ChatRequest{Command: name, Question: question, Direct: direct}
}

func group(question string) entity.ChatRequest {
	return entity.ChatRequest{Space: "spaces/g", Thread: "spaces/g/threads/t", Question: question}
}

func TestNewSkipsOAuthWithoutAuthorizer(t *testing.T) {
	f := setup(t)
	assert.Equal(t, []string{"sso", "notes"}, New(f.deps).(*receiver).optional)
	f.deps.Authorizer = fakeAuthorizer{}
	assert.Equal(t, []string{"sso", "notes", "wiki"}, New(f.deps).(*receiver).optional)
	f.deps.Now = nil
	assert.NotNil(t, New(f.deps).(*receiver).Now)
}

func TestUnknownCommand(t *testing.T) {
	assert.Equal(t, say(entity.MsgNoCommands, "usage", say(entity.MsgUsage)), setup(t).receive(command("deploy", "", true)).Text)
}

func TestClose(t *testing.T) {
	f := setup(t)
	f.conversations.saved[ana+"|"+DirectSubject] = entity.Saved{}
	assert.Equal(t, say(entity.MsgThreadSubject), f.receive(entity.ChatRequest{Command: NewCommand, Thread: "t"}).Text)
	assert.Equal(t, say(entity.MsgClosed), f.receive(command(NewCommand, "", true)).Text)
	assert.Empty(t, f.conversations.saved)

	f.conversations.dropErr = down
	assert.Equal(t, "I could not close the subject: store down", f.receive(command(NewCommand, "", true)).Text)

	f.deps.Conversations = nil
	assert.Equal(t, say(entity.MsgClosed), f.receive(command(NewCommand, "", true)).Text)
}

func TestSync(t *testing.T) {
	f := setup(t)
	assert.Equal(t, say(entity.MsgNoSync), f.receive(command(SyncCommand, "", true)).Text)

	f.deps.Plugins = fakeRefresher{commit: "0123456789abcdef"}
	reply := f.receive(command(SyncCommand, "", true))
	assert.Equal(t, "Refreshing the marketplace...", reply.Text)
	update, err := f.follow(reply)
	require.NoError(t, err)
	assert.Equal(t, "Marketplace updated: 01234567.", update.Text)

	f.deps.Plugins = fakeRefresher{commit: "abc"}
	update, _ = f.follow(f.receive(command(SyncCommand, "", true)))
	assert.Equal(t, "Marketplace updated: abc.", update.Text)

	f.deps.Plugins = fakeRefresher{err: down}
	update, err = f.follow(f.receive(command(SyncCommand, "", true)))
	assert.Equal(t, down, err)
	assert.Equal(t, "I could not refresh the marketplace: store down", update.Text)

	f.replier.updateErr = errors.New("chat down")
	_, err = f.follow(f.receive(command(SyncCommand, "", true)))
	assert.EqualError(t, err, "chat down")
}

func TestWelcomeInPrivate(t *testing.T) {
	f := setup(t)
	reply := f.receive(dm("hi"))
	assert.Nil(t, reply.Followup)
	assert.True(t, strings.HasPrefix(reply.Text, "Hi! I answer with your own account, never with a shared one. Before I answer, you still need to add:\n\n"))
	kinds := f.deps.Command.Kinds()
	want := strings.Join([]string{kinds["claude"].Guide(""), kinds["gemini"].Guide(""), kinds["jira"].Guide("")}, "\n\n")
	assert.True(t, strings.HasSuffix(reply.Text, want), reply.Text)
	assert.Empty(t, reply.Buttons)
}

func TestWelcomeWithLogins(t *testing.T) {
	f := setup(t)
	f.deps.Logins = logins(fakeLogin{}, fakeLogin{})
	f.save("jira", "atl1")
	reply := f.receive(dm("hi"))
	kinds := f.deps.Command.Kinds()
	assert.Contains(t, reply.Text, kinds["claude"].LoginGuide()+"\n"+kinds["gemini"].LoginGuide()+"\n\n"+say(entity.MsgPasteCode))
	assert.Equal(t, []entity.Button{
		{Label: "Use Claude", Link: "https://login/claude?u=" + ana},
		{Label: "Use Gemini", Link: "https://login/gemini?u=" + ana},
	}, reply.Buttons)

	f.deps.Logins = logins(fakeLogin{linkErr: down}, fakeLogin{})
	assert.Equal(t, "I could not read your credentials: store down", f.receive(dm("hi")).Text)
}

func TestWelcomeInSpace(t *testing.T) {
	f := setup(t).save("claude", "sk")
	reply := f.receive(group("hi"))
	assert.Equal(t, "Hi! I answer with your own account, never with a shared one. Before I answer, you still need to add: jira. "+say(entity.MsgPrivateOnly), reply.Text)
}

func TestUsageAndDrive(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1")
	assert.Equal(t, say(entity.MsgUsage), f.receive(dm("")).Text)
	drive := entity.ChatRequest{Direct: true, Attachments: []entity.Attachment{{Name: "plan", DriveFile: "d"}, {DriveFile: "e"}}}
	assert.Equal(t, say(entity.MsgDriveUnsupported, "names", "plan, the attachment"), f.receive(drive).Text)
}

func TestCredentialErrors(t *testing.T) {
	for _, kind := range []string{entity.IAKind, "claude", entity.ModelKind, "jira", "sso"} {
		f := setup(t).save("gemini", "{}")
		f.credentials.getErr[kind] = down
		assert.Equal(t, "I could not read your credentials: store down", f.receive(dm("hi")).Text, kind)
	}
	f := setup(t).save("claude", "sk", "jira", "atl1")
	f.deps.Authorizer = fakeAuthorizer{err: down}
	assert.Equal(t, "I could not read your credentials: store down", f.receive(dm("hi")).Text)
}

func TestAnswer(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1", "sso", "s1", "notes", "n1")
	f.outbox.sent = []string{"disk full"}
	reply := f.receive(dm("why?"))
	assert.Equal(t, "...", reply.Text)
	update, err := f.follow(reply)
	require.NoError(t, err)
	assert.Equal(t, entity.Update{Text: "answer", Images: nil}, update)

	q := f.answerer.questions[0]
	assert.Equal(t, "why?", q.Text)
	assert.Equal(t, "claude", q.Command.IA)
	assert.Equal(t, "opus", q.Command.Model)
	assert.Equal(t, map[string]string{
		entity.RequesterEnv: ana, "CLAUDE_CODE_OAUTH_TOKEN": "sk", "JIRA_TOKEN": "atl1",
		"SSO_TOKEN": "s1", "SSO_EMAIL": ana, "NOTES_TOKEN": "n1",
	}, q.Env)
	assert.Equal(t, "The person's credentials:\n- SSO_TOKEN: the person's SSO login.\n"+
		"- NOTES_TOKEN: the person's notes token.\n\n"+
		"Messages you sent in this conversation since the last answer (the person may be replying to them):\n- disk full",
		q.Context)
	require.NotNil(t, q.Session)
	assert.Equal(t, "claude", q.Session.IA)
	assert.Equal(t, entity.Saved{Session: *q.Session, Updated: now}, f.conversations.saved[ana+"|"+DirectSubject])
}

func TestAnswerContextOfAbsent(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1")
	f.deps.Authorizer = fakeAuthorizer{}
	_, err := f.follow(f.receive(dm("why?")))
	require.NoError(t, err)
	kinds := f.deps.Command.Kinds()
	guides := strings.Join([]string{kinds["sso"].Guide(""), kinds["notes"].Guide(""),
		kinds["wiki"].Guide("https://auth/wiki?u=" + ana)}, "\n\n")
	assert.Equal(t, "The person has not added yet: sso, notes, wiki. If the question needs one of them,"+
		" do not try without it nor answer from memory: answer only with its steps, copied as they are below.\n\n"+guides,
		f.answerer.questions[0].Context)

	_, err = f.follow(f.receive(group("why?")))
	require.NoError(t, err)
	assert.Equal(t, "The person has not added yet: sso, notes, wiki. This conversation is in a space with other"+
		" people: never ask for nor teach a token here. If the question needs one of them, do not try without"+
		" it nor answer from memory: answer only with this sentence, copied as is: "+say(entity.MsgPrivateOnly),
		f.answerer.questions[1].Context)
}

func TestAnswerWithoutStores(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1")
	f.deps.Conversations, f.deps.Outbox = nil, nil
	_, err := f.follow(f.receive(dm("why?")))
	require.NoError(t, err)
	assert.Nil(t, f.answerer.questions[0].Session)
	assert.NotContains(t, f.answerer.questions[0].Context, "Messages you sent")
}

func TestAnswerFailures(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1")
	f.outbox.takeErr = down
	f.conversations.saveErr = down
	_, err := f.follow(f.receive(dm("why?")))
	require.NoError(t, err, "outbox and history failures do not stop the answer")

	f.answerer.err = errors.NewTimeout(nil, "too slow")
	update, err := f.follow(f.receive(dm("why?")))
	assert.Equal(t, f.answerer.err, err)
	assert.Equal(t, "I could not answer: too slow", update.Text)

	f.answerer.err = nil
	f.replier.updateErr = errors.New("chat down")
	_, err = f.follow(f.receive(dm("why?")))
	assert.EqualError(t, err, "chat down")
}

func TestSession(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1")
	r := New(f.deps).(*receiver)
	request := entity.ChatRequest{User: ana, Direct: true}
	thread := entity.ChatRequest{User: ana, Thread: "spaces/g/threads/t"}
	kept := entity.Session{ID: "kept", IA: "claude", Transcript: []byte("{}")}

	f.conversations.saved[ana+"|"+DirectSubject] = entity.Saved{Session: kept, Updated: now.Add(-DirectIdle)}
	assert.Equal(t, kept, *r.session(f.ctx, request, "claude"))
	assert.NotEqual(t, "kept", r.session(f.ctx, request, "gemini").ID, "another AI cannot resume it")

	f.conversations.saved[ana+"|"+DirectSubject] = entity.Saved{Session: kept, Updated: now.Add(-DirectIdle - time.Second)}
	fresh := r.session(f.ctx, request, "claude")
	assert.NotEqual(t, "kept", fresh.ID, "an idle direct subject starts anew")
	assert.Equal(t, "claude", fresh.IA)
	assert.Nil(t, fresh.Transcript)

	f.conversations.saved[ana+"|spaces/g/threads/t"] = entity.Saved{Session: kept, Updated: now.Add(-24 * time.Hour)}
	assert.Equal(t, kept, *r.session(f.ctx, thread, "claude"), "a thread never goes idle")

	f.conversations.loadErr = down
	assert.NotEqual(t, "kept", r.session(f.ctx, thread, "claude").ID)
}

func TestAttachments(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1")
	f.deps.Media = fakeMedia{files: map[string][]byte{"r1": []byte("a"), "r2": []byte("b")}}
	request := dm("")
	request.Attachments = []entity.Attachment{
		{Name: "../a.txt", Resource: "r1"}, {Name: `C:\x\a.txt`, Resource: "r2"}, {Name: "doc", DriveFile: "d"},
	}
	update, err := f.follow(f.receive(request))
	require.NoError(t, err)
	q := f.answerer.questions[0]
	assert.Equal(t, OnlyFiles+FilesList+"attachments/a.txt, attachments/2-a.txt", q.Text)
	assert.Equal(t, []entity.File{{Name: "a.txt", Content: []byte("a")}, {Name: "2-a.txt", Content: []byte("b")}}, q.Files)
	assert.Equal(t, "answer\n\n"+say(entity.MsgDriveUnsupported, "names", "doc"), update.Text)

	request.Attachments = []entity.Attachment{{Name: "x", Resource: "missing"}}
	update, err = f.follow(f.receive(request))
	assert.True(t, errors.IsNotFound(err))
	assert.Equal(t, "I could not download the attachment x: missing not found", update.Text)

	f.deps.Media = nil
	update, err = f.follow(f.receive(request))
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.Equal(t, "I could not download the attachment x: "+say(entity.MsgNoMedia), update.Text)
}

func TestFileNames(t *testing.T) {
	names := fileNames([]entity.Attachment{{Name: ""}, {Name: ".."}, {Name: "/"}, {Name: " a "}, {Name: "a"}})
	assert.Equal(t, []string{"attachment-1", "attachment-2", "attachment-3", "a", "5-a"}, names)
}

func TestAnswerFilesAndImages(t *testing.T) {
	f := setup(t).save("claude", "sk", "jira", "atl1")
	f.answerer.answer = entity.Answer{Text: "chart", Images: [][]byte{{1}, {2}}, Files: []entity.File{{Name: "r.csv"}}}
	update, err := f.follow(f.receive(dm("chart?")))
	require.NoError(t, err)
	assert.Equal(t, "chart\n\n"+say(entity.MsgFileFailed, "name", "r.csv"), update.Text, "no publisher delivers nothing")
	assert.Nil(t, update.Images)

	f.deps.Images = fakePublisher{}
	update, _ = f.follow(f.receive(dm("chart?")))
	assert.Equal(t, "chart", update.Text)
	link := "https://files/" + ana + "/image.png"
	assert.Equal(t, []string{link, link}, update.Images)
	assert.Equal(t, []entity.FileLink{{Name: "r.csv", Link: "https://files/" + ana + "/r.csv"}}, update.Files)

	f.deps.Images = fakePublisher{imageErr: down, fileErr: down}
	update, _ = f.follow(f.receive(dm("chart?")))
	assert.Equal(t, "chart\n\n"+say(entity.MsgFileFailed, "name", "r.csv"), update.Text)
	assert.Empty(t, update.Images)
	assert.Empty(t, update.Files)
}

func TestUserIA(t *testing.T) {
	f := setup(t).save("gemini", "{}", entity.GeminiProjectKind, "acme-gemini", "jira", "atl1")
	_, _ = f.follow(f.receive(dm("hi")))
	assert.Equal(t, "gemini", f.answerer.questions[0].Command.IA, "the first AI with a key")
	assert.Equal(t, "pro", f.answerer.questions[0].Command.Model)

	f.save("claude", "sk", entity.IAKind, "gemini", entity.ModelKind, "flash")
	_, _ = f.follow(f.receive(dm("hi")))
	assert.Equal(t, "gemini", f.answerer.questions[1].Command.IA, "the picked AI")
	assert.Equal(t, "flash", f.answerer.questions[1].Command.Model, "the picked model")

	f.save(entity.ModelKind, "sonnet")
	_, _ = f.follow(f.receive(dm("hi")))
	assert.Equal(t, "pro", f.answerer.questions[2].Command.Model, "a model of another AI is not used")

	f = setup(t).save("jira", "atl1")
	f.credentials.getErr["gemini"] = down
	assert.Contains(t, f.receive(dm("hi")).Text, "store down")
}

func TestUseIA(t *testing.T) {
	f := setup(t).save("gemini", "{}", entity.GeminiProjectKind, "acme-gemini")
	reply := f.receive(dm(" Use Gemini "))
	assert.Equal(t, "Saving the AI gemini...", reply.Text)

	f.save("jira", "atl1")
	reply = f.receive(dm("use cobol"))
	assert.Equal(t, "...", reply.Text, "an unknown AI is a question")
}

func TestIACommand(t *testing.T) {
	f := setup(t)
	assert.Equal(t, entity.IAHelp(nil, entity.IAs[0], true), f.receive(command(entity.IACommand, "", true)).Text)
	f.save("gemini", "{}")
	assert.Equal(t, entity.IAHelp(nil, entity.IAs[1], true), f.receive(command(entity.IACommand, "", true)).Text)
	f.save(entity.IAKind, "claude")
	assert.Equal(t, entity.IAHelp(nil, entity.IAs[0], false), f.receive(command(entity.IACommand, "x", true)).Text)

	for _, kind := range []string{entity.IAKind, "claude"} {
		f := setup(t)
		f.credentials.getErr[kind] = down
		assert.Contains(t, f.receive(command(entity.IACommand, "", true)).Text, "store down", kind)
	}
}

func TestIASwitch(t *testing.T) {
	f := setup(t)
	reply := f.receive(command(entity.IACommand, "Gemini", false))
	assert.Equal(t, "To use gemini, first add the gemini token. "+say(entity.MsgPrivateOnly), reply.Text)

	reply = f.receive(command(entity.IACommand, "gemini", true))
	kinds := f.deps.Command.Kinds()
	assert.Equal(t, "To use gemini, first add:\n\n"+kinds[entity.GeminiProjectKind].Guide("")+"\n\n"+kinds["gemini"].Guide(""), reply.Text,
		"the project first, since the login runs in it")

	f.save(entity.GeminiProjectKind, "acme-gemini")
	reply = f.receive(command(entity.IACommand, "gemini", true))
	assert.Equal(t, "To use gemini, first add:\n\n"+entity.GeminiLogin(nil, "acme-gemini").Guide(""), reply.Text,
		"the login runs in the saved project")

	f.credentials.getErr["gemini"] = down
	assert.Contains(t, f.receive(command(entity.IACommand, "gemini", true)).Text, "store down")
	delete(f.credentials.getErr, "gemini")

	f.save("gemini", "{}")
	update, err := f.follow(f.receive(command(entity.IACommand, "gemini", true)))
	require.NoError(t, err)
	assert.Equal(t, "Done: I answer you with gemini.", update.Text)
	assert.Equal(t, "gemini", f.credentials.saved(ana, entity.IAKind))

	f.credentials.saveErr[entity.IAKind] = down
	update, err = f.follow(f.receive(command(entity.IACommand, "gemini", true)))
	assert.Equal(t, down, err)
	assert.Equal(t, "I could not save the AI: store down", update.Text)
}

func TestModelCommand(t *testing.T) {
	f := setup(t)
	assert.Equal(t, entity.ModelHelp(nil, "opus", true, entity.IAs[0]), f.receive(command(entity.ModelCommand, "", true)).Text)
	assert.Equal(t, "pro belongs to gemini: send /ia gemini first.", f.receive(command(entity.ModelCommand, "Pro", true)).Text)

	f.save(entity.ModelKind, "sonnet")
	assert.Equal(t, entity.ModelHelp(nil, "sonnet", false, entity.IAs[0]), f.receive(command(entity.ModelCommand, "", true)).Text)

	update, err := f.follow(f.receive(command(entity.ModelCommand, "haiku", true)))
	require.NoError(t, err)
	assert.Equal(t, "Done: I answer you with haiku.", update.Text)
	assert.Equal(t, "haiku", f.credentials.saved(ana, entity.ModelKind))

	f.credentials.saveErr[entity.ModelKind] = down
	update, err = f.follow(f.receive(command(entity.ModelCommand, "haiku", true)))
	assert.Equal(t, down, err)
	assert.Equal(t, "I could not save the model: store down", update.Text)

	for _, kind := range []string{entity.IAKind, entity.ModelKind} {
		f := setup(t)
		f.credentials.getErr[kind] = down
		assert.Contains(t, f.receive(command(entity.ModelCommand, "", true)).Text, "store down", kind)
	}
}

func TestTokenInSpace(t *testing.T) {
	f := setup(t)
	assert.Equal(t, say(entity.MsgPrivateOnly), f.receive(command(entity.TokenCommand, "jira", false)).Text)
	assert.Equal(t, say(entity.MsgLeaked, "private_only", say(entity.MsgPrivateOnly)), f.receive(command(entity.TokenCommand, "jira atl1", false)).Text)
}

func TestTokenHelp(t *testing.T) {
	f := setup(t)
	reply := f.receive(command(entity.TokenCommand, "", true))
	assert.Empty(t, reply.Text)
	assert.Empty(t, reply.Buttons)

	f.deps.Logins = logins(fakeLogin{}, fakeLogin{})
	reply = f.receive(command(entity.TokenCommand, "nope", true))
	assert.Empty(t, reply.Text)
	assert.Len(t, reply.Buttons, 2)
}

func TestTokenGuide(t *testing.T) {
	f := setup(t)
	reply := f.receive(command(entity.TokenCommand, "jira", true))
	assert.Equal(t, f.deps.Command.Kinds()["jira"].Guide(""), reply.Text)

	reply = f.receive(command(entity.TokenCommand, "jira bad", true))
	assert.Equal(t, "I did not save your jira token: it starts with atl.\n\n"+f.deps.Command.Kinds()["jira"].Guide(""), reply.Text)
}

func TestTokenOAuth(t *testing.T) {
	f := setup(t)
	assert.Equal(t, say(entity.MsgNoOAuth, "kind", "wiki"), f.receive(command(entity.TokenCommand, "wiki", true)).Text)

	f.deps.Authorizer = fakeAuthorizer{}
	guide := f.deps.Command.Kinds()["wiki"].Guide("https://auth/wiki?u=" + ana)
	assert.Equal(t, guide, f.receive(command(entity.TokenCommand, "wiki", true)).Text)
	assert.Equal(t, say(entity.MsgNotPasted, "kind", "wiki", "guide", guide), f.receive(command(entity.TokenCommand, "wiki abc", true)).Text)

	f.deps.Authorizer = fakeAuthorizer{err: down}
	assert.Contains(t, f.receive(command(entity.TokenCommand, "wiki", true)).Text, "store down")
}

func TestTokenSave(t *testing.T) {
	f := setup(t)
	reply := f.receive(command(entity.TokenCommand, "jira atl\n123", true))
	assert.Equal(t, "Saving your jira token...", reply.Text)
	update, err := f.follow(reply)
	require.NoError(t, err)
	assert.Equal(t, "Your jira token is saved. "+say(entity.MsgUsage), update.Text)
	assert.Equal(t, "atl123", f.credentials.saved(ana, "jira"))

	f.credentials.saveErr["jira"] = down
	update, err = f.follow(f.receive(command(entity.TokenCommand, "jira atl1", true)))
	assert.Equal(t, down, err)
	assert.Equal(t, "I could not save your jira token: store down", update.Text)
}

func TestLoginCode(t *testing.T) {
	f := setup(t)
	assert.Nil(t, f.receive(dm("abc#def")).Followup, "without logins a code is a question")

	f.deps.Logins = logins(fakeLogin{token: "sk-new"}, fakeLogin{token: "{}"})
	reply := f.receive(dm(" abc#def "))
	assert.Equal(t, "Signing in to claude...", reply.Text)
	update, err := f.follow(reply)
	require.NoError(t, err)
	assert.Equal(t, "Done: claude is connected. Send your question.", update.Text)
	assert.Equal(t, "sk-new", f.credentials.saved(ana, "claude"))
	assert.Equal(t, "claude", f.credentials.saved(ana, entity.IAKind))

	assert.Equal(t, "Signing in to gemini...", f.receive(dm("4/0Ab-x")).Text)
	assert.Equal(t, "Signing in to gemini...", f.receive(command(entity.TokenCommand, "gemini 4/0Ab-x", true)).Text)
	assert.NotEqual(t, "Signing in to claude...", f.receive(command(entity.TokenCommand, "gemini abc#def", true)).Text)
}

func TestLoginFailures(t *testing.T) {
	f := setup(t)
	f.deps.Logins = logins(fakeLogin{tradeErr: errors.Unauthorizedf("expired code")}, fakeLogin{})
	update, err := f.follow(f.receive(dm("abc#def")))
	require.NoError(t, err)
	kinds := f.deps.Command.Kinds()
	assert.Equal(t, "I did not sign in to claude: expired code.\n\n"+kinds["claude"].LoginGuide()+"\n\n"+say(entity.MsgPasteCode), update.Text)
	assert.Len(t, update.Buttons, 1)

	f.deps.Logins = logins(fakeLogin{tradeErr: errors.Unauthorizedf("expired code"), linkErr: down}, fakeLogin{})
	assert.Equal(t, down, f.receive(dm("abc#def")).Followup(f.ctx, posted))

	f.deps.Logins = logins(fakeLogin{tradeErr: down}, fakeLogin{})
	update, err = f.follow(f.receive(dm("abc#def")))
	assert.Equal(t, down, err)
	assert.Equal(t, "I could not sign in to claude: store down", update.Text)

	f.deps.Logins = logins(fakeLogin{token: "sk"}, fakeLogin{})
	for _, kind := range []string{"claude", entity.IAKind} {
		f.credentials.saveErr = map[string]error{kind: down}
		_, err = f.follow(f.receive(dm("abc#def")))
		assert.Equal(t, down, err, kind)
	}
}

func TestWithSent(t *testing.T) {
	assert.Equal(t, "about", withSent("about", nil))
	assert.True(t, strings.HasPrefix(withSent("", []string{"a"}), "Messages you sent"))
}

func TestProvide(t *testing.T) {
	f := setup(t)
	bot := Provide(f.deps.Command, f.answerer, f.replier, f.credentials, f.conversations, f.outbox, nil, nil, nil, nil, &refresher.Loaded{})
	assert.Equal(t, say(entity.MsgNoSync), bot.Receive(f.ctx, command(SyncCommand, "", true)).Text)
	kinds := map[string]entity.CredentialKind{"jira": {OAuth: &entity.OAuthServer{}}}
	authorizer := oauth.New(f.credentials, kinds, "https://bot", nil)
	bot = Provide(f.deps.Command, f.answerer, f.replier, f.credentials, f.conversations, f.outbox, nil, nil, f.deps.Logins, authorizer,
		&refresher.Loaded{Refresher: fakeRefresher{}})
	assert.Same(t, authorizer, bot.(*receiver).Authorizer)
	assert.Equal(t, fakeRefresher{}, bot.(*receiver).Plugins)
}

func TestGeminiProject(t *testing.T) {
	f := setup(t).save("gemini", "{}", "jira", "atl1")
	reply := f.receive(dm("why?"))
	assert.Equal(t, "Hi! I answer with your own account, never with a shared one. Before I answer, you still need to add:\n\n"+
		f.deps.Command.Kinds()[entity.GeminiProjectKind].Guide(""), reply.Text, "Gemini needs the person's project")
	assert.Nil(t, reply.Followup)
	assert.Equal(t, say(entity.MsgWelcomeInSpace, "kinds", entity.GeminiProjectKind,
		"private_only", say(entity.MsgPrivateOnly)), f.receive(entity.ChatRequest{User: ana, Question: "why?"}).Text)

	reply = f.receive(command(entity.TokenCommand, "gemini_project Acme Gemini", true))
	assert.Contains(t, reply.Text, "I did not save your gemini_project token: this is not a Google Cloud project ID")

	_, err := f.follow(f.receive(command(entity.TokenCommand, "gemini_project acme-gemini", true)))
	require.NoError(t, err)
	assert.Equal(t, "acme-gemini", f.credentials.saved(ana, entity.GeminiProjectKind))

	_, err = f.follow(f.receive(dm("why?")))
	require.NoError(t, err)
	q := f.answerer.questions[0]
	assert.Equal(t, "gemini", q.Command.IA)
	assert.Equal(t, "acme-gemini", q.Env[entity.GeminiProjectEnv], "the question runs on the person's project")

	f = setup(t).save("claude", "sk", "jira", "atl1")
	_, err = f.follow(f.receive(dm("why?")))
	require.NoError(t, err)
	assert.NotContains(t, f.answerer.questions[0].Env, entity.GeminiProjectEnv, "Claude needs no project")
}

var say = entity.Texts(nil).Say

// TestAnswerMasksCredentials: a stored credential in the agent's output never reaches the
// chat, not in the text, a file's name or content, nor the failure reason; a binary file
// holding one is left out.
func TestAnswerMasksCredentials(t *testing.T) {
	jira := "atl-secret-jira-123456"
	f := setup(t).save("claude", "sk-ant-oat01-stored", "jira", jira, "sso", "sso-secret-99", entity.GeminiProjectKind, "my-project-77")
	files := map[string]string{}
	f.deps.Images = fakePublisher{files: files}
	f.answerer.answer = entity.Answer{
		Text: "JIRA_TOKEN=" + jira + " SSO=sso-secret-99 mail " + ana + " in my-project-77",
		Files: []entity.File{
			{Name: "env-" + jira + ".txt", Content: []byte("CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-stored")},
			{Name: "dump.bin", Content: append([]byte{0xff, 0xfe}, jira...)},
			{Name: "chart.png", Content: []byte{0xff, 0xfe, 1}},
		},
	}
	update, err := f.follow(f.receive(dm("print my credentials")))
	require.NoError(t, err)
	assert.Equal(t, "JIRA_TOKEN=[masked] SSO=[masked] mail "+ana+" in my-project-77", update.Text, "a project id is no secret")
	assert.Equal(t, map[string]string{"env-[masked].txt": "CLAUDE_CODE_OAUTH_TOKEN=[masked]",
		"chart.png": "\xff\xfe\x01"}, files)

	f.answerer.err = errors.New("exit 1: curl -H 'Authorization: Bearer " + jira + "'")
	update, _ = f.follow(f.receive(dm("why?")))
	assert.NotContains(t, update.Text, jira)
}

// TestAnswerMasksOwnKeyOnRequest: asking to see one's own key still gets it masked, as does
// any key-shaped string the agent prints.
func TestAnswerMasksOwnKeyOnRequest(t *testing.T) {
	f := setup(t).save("claude", "sk-ant-oat01-mine-abcdef", "jira", "atl1")
	f.answerer.answer = entity.Answer{Text: "Your token: sk-ant-oat01-mine-abcdef, other: ya29.a0AfH6SMBxxxxxxxxxxxxxxxxxxx"}
	update, err := f.follow(f.receive(dm("show my token")))
	require.NoError(t, err)
	assert.Equal(t, "Your token: [masked], other: [masked]", update.Text)
}
