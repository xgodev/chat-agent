package receiver

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/conversation"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/outbox"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/attachment/downloader"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/authorizer"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/login"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/file/publisher"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/masker"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

// Deps is what the receiver works with. Command, Answerer, Replier and Credentials are
// required; every other port is optional: nil turns its feature off.
type Deps struct {
	// Command is the tenant's command.
	Command *entity.Command
	// Answerer answers the questions.
	Answerer answerer.Answerer
	// Replier posts and edits the bot's messages.
	Replier replier.Replier
	// Credentials keeps the users' tokens, AI and model.
	Credentials credential.Repository
	// Media downloads the attached files; nil does not download them.
	Media downloader.Downloader
	// Conversations keeps the sessions by subject; nil keeps nothing.
	Conversations conversation.Repository
	// Images publishes the answer's images and files; nil does not deliver them.
	Images publisher.Publisher
	// Logins are the AI logins by credential kind; a kind without one is pasted.
	Logins map[string]login.Login
	// Plugins refreshes the marketplace; nil when it is fixed.
	Plugins refresher.Refresher
	// Outbox keeps what the bot posted outside an answer; nil keeps nothing.
	Outbox outbox.Repository
	// Authorizer makes the oauth links; nil turns the oauth kinds off.
	Authorizer authorizer.Authorizer
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

type receiver struct {
	Deps
	kinds    map[string]entity.CredentialKind
	optional []string
}

// New returns the receiver of the tenant command in deps.
func New(deps Deps) message.Receiver {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	r := &receiver{Deps: deps, kinds: deps.Command.Kinds()}
	for _, name := range deps.Command.OptionalCredentials {
		if deps.Authorizer != nil || r.kinds[name].OAuth == nil {
			r.optional = append(r.optional, name)
		}
	}
	return r
}

// Receive decides the immediate reply and, when there is slow work, the followup. The user's
// credentials are read here, so a first contact gets the greeting and the steps to save them
// at once, instead of an acknowledgement.
func (r *receiver) Receive(ctx context.Context, request entity.ChatRequest) entity.Reply {
	switch request.Command {
	case NewCommand:
		return r.close(ctx, request)
	case SyncCommand:
		return r.sync()
	case "", entity.TokenCommand, entity.IACommand, entity.ModelCommand:
	default:
		return entity.Reply{Text: r.say(entity.MsgNoCommands, "usage", r.say(entity.MsgUsage))}
	}
	if request.Command == "" && request.Direct {
		if ia, code, ok := r.loginCode(request.Question); ok {
			return r.login(request, ia, code)
		}
		if use := useIA.FindStringSubmatch(strings.TrimSpace(request.Question)); use != nil {
			if _, ok := entity.PickIA(use[1]); ok {
				request.Command, request.Question = entity.IACommand, use[1]
			}
		}
	}
	reply, err := r.route(ctx, request)
	if err != nil {
		log.FromContext(ctx).WithError(err).Errorf("credential lookup failed")
		return entity.Reply{Text: r.say(entity.MsgCredentialsFailed, "error", err.Error())}
	}
	return reply
}

// route runs the commands and, for a question, checks the credentials and answers.
func (r *receiver) route(ctx context.Context, request entity.ChatRequest) (entity.Reply, error) {
	switch request.Command {
	case entity.TokenCommand:
		return r.token(ctx, request)
	case entity.IACommand:
		return r.ia(ctx, request)
	case entity.ModelCommand:
		return r.model(ctx, request)
	}
	ia, found, err := r.userIA(ctx, request.User)
	if err != nil {
		return entity.Reply{}, err
	}
	keys := entity.IACredentials()
	if found {
		keys = append(append([]string{}, ia.Needs...), ia.Credential)
	} else {
		ia = entity.IAs[0]
	}
	command, err := r.userCommand(ctx, request.User, ia)
	if err != nil {
		return entity.Reply{}, err
	}
	env, missing, about, err := r.lookup(ctx, request, keys)
	if err != nil {
		return entity.Reply{}, err
	}
	if len(missing) > 0 {
		if !request.Direct {
			return entity.Reply{Text: r.say(entity.MsgWelcomeInSpace, "kinds", strings.Join(missing, ", "),
				"private_only", r.say(entity.MsgPrivateOnly))}, nil
		}
		return r.welcome(ctx, request.User, missing)
	}
	uploads, unreadable := split(request.Attachments)
	if request.Question == "" && len(uploads) == 0 {
		if len(unreadable) > 0 {
			return entity.Reply{Text: r.driveNote(unreadable)}, nil
		}
		return entity.Reply{Text: r.say(entity.MsgUsage)}, nil
	}
	return entity.Reply{Text: r.say(entity.MsgWorking), Followup: r.answer(request, command, env, about)}, nil
}

// get returns the kind token of user and whether it was saved.
func (r *receiver) get(ctx context.Context, user, kind string) (string, bool, error) {
	token, err := r.Credentials.Get(ctx, user, kind)
	if errors.IsNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return token, true, nil
}

// sent is what the bot posted in space outside an answer since the last question.
func (r *receiver) sent(ctx context.Context, space string) []string {
	if r.Outbox == nil {
		return nil
	}
	sent, err := r.Outbox.Take(ctx, space)
	if err != nil {
		// The question goes on without it; the log tells what was lost.
		log.FromContext(ctx).WithError(err).Errorf("outbox read failed space=%s", space)
		return nil
	}
	return sent
}

func (r *receiver) answer(request entity.ChatRequest, command entity.Command,
	env map[string]string, agentContext string) entity.Followup {
	uploads, unreadable := split(request.Attachments)
	return func(ctx context.Context, message string) error {
		secrets := r.secrets(env)
		files, err := r.download(ctx, message, uploads)
		if err != nil {
			return err
		}
		question := request.Question
		if question == "" {
			question = OnlyFiles
		}
		if len(files) > 0 {
			paths := make([]string, len(files))
			for i, file := range files {
				paths[i] = entity.FilesFolder + "/" + file.Name
			}
			question += FilesList + strings.Join(paths, ", ")
		}
		session := r.session(ctx, request, command.IA)
		sent := r.sent(ctx, request.Space)
		reply, err := r.Answerer.Ask(ctx, entity.Question{
			Command: command, Text: question, Env: env, Context: withSent(agentContext, sent),
			Files: files, Session: session,
		})
		if err != nil {
			log.FromContext(ctx).WithError(err).Errorf("agent failed")
			text := masker.Mask(r.say(entity.MsgAnswerFailed, "error", err.Error()), secrets)
			return r.update(ctx, message, entity.Update{Text: text}, err)
		}
		text := masker.Mask(reply.Text, secrets)
		if len(unreadable) > 0 {
			text += "\n\n" + r.driveNote(unreadable)
		}
		links, failed := r.links(ctx, request.User, masked(reply.Files, secrets))
		if len(failed) > 0 {
			text += "\n\n" + strings.Join(failed, "\n")
		}
		images := r.publish(ctx, request.User, reply.Images)
		if err := r.Replier.Update(ctx, message,
			entity.Update{Text: text, Images: images, Files: links}); err != nil {
			return err
		}
		if r.Conversations != nil && reply.Session != nil {
			if err := r.Conversations.Save(ctx, request.User, subject(request), *reply.Session); err != nil {
				// The answer is already posted; the next question starts anew.
				log.FromContext(ctx).WithError(err).Errorf("history save failed")
			}
		}
		return nil
	}
}

// update replaces message with update and returns cause, or the update's own error.
func (r *receiver) update(ctx context.Context, message string, update entity.Update, cause error) error {
	if err := r.Replier.Update(ctx, message, update); err != nil {
		return err
	}
	return cause
}

// publish returns the links to the answer's images; none without a store or when one fails
// (the text answer still goes out).
func (r *receiver) publish(ctx context.Context, user string, images [][]byte) []string {
	if r.Images == nil {
		return nil
	}
	links := make([]string, 0, len(images))
	for _, png := range images {
		link, err := r.Images.Image(ctx, user, png)
		if err != nil {
			log.FromContext(ctx).WithError(err).Errorf("image publish failed")
			return nil
		}
		links = append(links, link)
	}
	return links
}

// links returns the link of each file that went out, and a line for each that could not.
func (r *receiver) links(ctx context.Context, user string, files []entity.File) ([]entity.FileLink, []string) {
	var links []entity.FileLink
	var lines []string
	for _, file := range files {
		err := errors.NewServiceUnavailable(nil, "no store")
		link := ""
		if r.Images != nil {
			link, err = r.Images.File(ctx, user, file.Name, file.Content)
		}
		if err != nil {
			log.FromContext(ctx).WithError(err).Errorf("file publish failed")
			lines = append(lines, r.say(entity.MsgFileFailed, "name", file.Name))
			continue
		}
		links = append(links, entity.FileLink{Name: file.Name, Link: link})
	}
	return links, lines
}

// download returns the content of each uploaded file under a safe, unique name. A failed
// download replaces message with the reason and fails, instead of answering without the file.
func (r *receiver) download(ctx context.Context, message string, uploads []entity.Attachment) ([]entity.File, error) {
	names := fileNames(uploads)
	files := make([]entity.File, 0, len(uploads))
	for i, item := range uploads {
		var content []byte
		err := errors.NewServiceUnavailable(nil, r.say(entity.MsgNoMedia))
		if r.Media != nil {
			content, err = r.Media.Download(ctx, item.Resource)
		}
		if err != nil {
			log.FromContext(ctx).WithError(err).Errorf("attachment download failed")
			text := r.say(entity.MsgDownloadFailed, "name", item.Name, "error", err.Error())
			return nil, r.update(ctx, message, entity.Update{Text: text}, err)
		}
		files = append(files, entity.File{Name: names[i], Content: content})
	}
	return files, nil
}

// session is the session the question continues: the saved one of its subject, or a new one
// on ia when there is none, it could not be read, it ran on another AI (which cannot resume
// it), or the direct message subject sat idle too long. Nil without a store: nothing is kept.
func (r *receiver) session(ctx context.Context, request entity.ChatRequest, ia string) *entity.Session {
	if r.Conversations == nil {
		return nil
	}
	about := subject(request)
	saved, err := r.Conversations.Load(ctx, request.User, about)
	if err != nil && !errors.IsNotFound(err) {
		// Answering without the history beats not answering.
		log.FromContext(ctx).WithError(err).Errorf("history load failed")
	}
	if err != nil || saved.Session.IA != ia ||
		(about == DirectSubject && r.Now().Sub(saved.Updated) > DirectIdle) {
		return &entity.Session{ID: uuid.NewString(), IA: ia}
	}
	session := saved.Session
	return &session
}

// sync is /sync: refresh the marketplace now and say which commit is loaded.
func (r *receiver) sync() entity.Reply {
	if r.Plugins == nil {
		return entity.Reply{Text: r.say(entity.MsgNoSync)}
	}
	return entity.Reply{Text: r.say(entity.MsgSyncing), Followup: func(ctx context.Context, message string) error {
		commit, err := r.Plugins.Refresh(ctx)
		if err != nil {
			log.FromContext(ctx).WithError(err).Errorf("marketplace sync failed")
			return r.update(ctx, message,
				entity.Update{Text: r.say(entity.MsgSyncFailed, "error", err.Error())}, err)
		}
		if len(commit) > 8 {
			commit = commit[:8]
		}
		return r.Replier.Update(ctx, message, entity.Update{Text: r.say(entity.MsgSynced, "commit", commit)})
	}}
}

// close is /new: a thread is its own subject; in a direct message, forget it.
func (r *receiver) close(ctx context.Context, request entity.ChatRequest) entity.Reply {
	if request.Thread != "" {
		return entity.Reply{Text: r.say(entity.MsgThreadSubject)}
	}
	if r.Conversations != nil {
		if err := r.Conversations.Drop(ctx, request.User, DirectSubject); err != nil {
			log.FromContext(ctx).WithError(err).Errorf("history drop failed")
			return entity.Reply{Text: r.say(entity.MsgCloseFailed, "error", err.Error())}
		}
	}
	return entity.Reply{Text: r.say(entity.MsgClosed)}
}

// lookup returns the user's saved credentials as env vars, the required kinds still missing
// (keys, the AI ones, then the command's), and the agent context: what the saved optional
// ones allow and how to teach the missing ones, so the agent asks for a credential only when
// the question needs it.
func (r *receiver) lookup(ctx context.Context, request entity.ChatRequest, keys []string) (
	map[string]string, []string, string, error) {
	env := map[string]string{entity.RequesterEnv: request.User}
	var missing []string
	for _, name := range append(append([]string{}, keys...), r.Command.Credentials...) {
		token, ok, err := r.get(ctx, request.User, name)
		if err != nil {
			return nil, nil, "", err
		}
		if !ok {
			missing = append(missing, name)
			continue
		}
		credentialEnv(env, r.kinds[name], token, request.User)
	}
	var uses, absent []string
	for _, name := range r.optional {
		token, ok, err := r.get(ctx, request.User, name)
		if err != nil {
			return nil, nil, "", err
		}
		if !ok {
			absent = append(absent, name)
			continue
		}
		kind := r.kinds[name]
		credentialEnv(env, kind, token, request.User)
		use := kind.Use
		if use == "" {
			use = fmt.Sprintf("%s: the person's %s token.", kind.Env, name)
		}
		uses = append(uses, use)
	}
	if !request.Direct {
		// A guide posted here would be seen by everyone.
		return env, missing, r.contextOf(uses, absent, "", false), nil
	}
	guides, _, err := r.guides(ctx, request.User, absent)
	if err != nil {
		return nil, nil, "", err
	}
	return env, missing, r.contextOf(uses, absent, guides, true), nil
}

// token is /token <kind> <value>: save a pasted token, or teach how to make it.
func (r *receiver) token(ctx context.Context, request entity.ChatRequest) (entity.Reply, error) {
	// A pasted token may come broken across lines; tokens have no spaces.
	pieces := strings.Fields(request.Question)
	name, token := "", ""
	if len(pieces) > 0 {
		name, token = pieces[0], strings.Join(pieces[1:], "")
	}
	if !request.Direct {
		// Never teach nor ask for a token where other people read it.
		if token != "" {
			return entity.Reply{Text: r.say(entity.MsgLeaked, "private_only", r.say(entity.MsgPrivateOnly))}, nil
		}
		return entity.Reply{Text: r.say(entity.MsgPrivateOnly)}, nil
	}
	kind, known := r.kinds[name]
	if !known {
		return r.tokenHelp(ctx, request.User)
	}
	if kind.OAuth != nil {
		if r.Authorizer == nil {
			return entity.Reply{Text: r.say(entity.MsgNoOAuth, "kind", name)}, nil
		}
		guide, _, err := r.guides(ctx, request.User, []string{name})
		if err != nil {
			return entity.Reply{}, err
		}
		if token != "" {
			guide = r.say(entity.MsgNotPasted, "kind", name, "guide", guide)
		}
		return entity.Reply{Text: guide}, nil
	}
	if token == "" {
		guide, buttons, err := r.guides(ctx, request.User, []string{name})
		return entity.Reply{Text: guide, Buttons: buttons}, err
	}
	if ia, _, ok := r.loginCode(token); ok && ia == name {
		return r.login(request, name, token), nil
	}
	if problem := kind.Problem(token); problem != "" {
		guide, buttons, err := r.guides(ctx, request.User, []string{name})
		text := r.say(entity.MsgTokenRejected, "kind", name, "problem", problem, "guide", guide)
		return entity.Reply{Text: text, Buttons: buttons}, err
	}
	return entity.Reply{Text: r.say(entity.MsgTokenSaving, "kind", name), Followup: func(ctx context.Context, message string) error {
		if err := r.Credentials.Save(ctx, request.User, name, token); err != nil {
			log.FromContext(ctx).WithError(err).Errorf("credential save failed")
			text := r.say(entity.MsgTokenSaveFailed, "kind", name, "error", err.Error())
			return r.update(ctx, message, entity.Update{Text: text}, err)
		}
		text := r.say(entity.MsgTokenSaved, "kind", name, "usage", r.say(entity.MsgUsage))
		return r.Replier.Update(ctx, message, entity.Update{Text: text})
	}}, nil
}

// unsaved returns the kinds among names that user has not saved.
func (r *receiver) unsaved(ctx context.Context, user string, names []string) ([]string, error) {
	var missing []string
	for _, name := range names {
		_, ok, err := r.get(ctx, user, name)
		if err != nil {
			return nil, err
		}
		if !ok {
			missing = append(missing, name)
		}
	}
	return missing, nil
}

// userIA returns the AI user picked with /ia; without one, the first AI whose key they saved
// (Claude before Gemini); not found when they have no AI key at all.
func (r *receiver) userIA(ctx context.Context, user string) (entity.IA, bool, error) {
	saved, _, err := r.get(ctx, user, entity.IAKind)
	if err != nil {
		return entity.IA{}, false, err
	}
	if ia, ok := entity.PickIA(saved); ok {
		return ia, true, nil
	}
	for _, ia := range entity.IAs {
		_, ok, err := r.get(ctx, user, ia.Credential)
		if err != nil {
			return entity.IA{}, false, err
		}
		if ok {
			return ia, true, nil
		}
	}
	return entity.IA{}, false, nil
}

// userModel returns the model user picked with /model, if it is one of ia.
func (r *receiver) userModel(ctx context.Context, user string, ia entity.IA) (string, bool, error) {
	saved, _, err := r.get(ctx, user, entity.ModelKind)
	if err != nil {
		return "", false, err
	}
	return saved, ia.HasModel(saved), nil
}

// userCommand returns the command on ia, with the model user picked for it or its default.
func (r *receiver) userCommand(ctx context.Context, user string, ia entity.IA) (entity.Command, error) {
	model, ok, err := r.userModel(ctx, user, ia)
	if err != nil {
		return entity.Command{}, err
	}
	if !ok {
		model = r.Command.Models[ia.Name]
	}
	return r.Command.On(ia.Name, model), nil
}

// ia is /ia <name>: save the user's AI, only when they saved its key (else it teaches the
// key); without a known name, show it.
func (r *receiver) ia(ctx context.Context, request entity.ChatRequest) (entity.Reply, error) {
	ia, ok := entity.PickIA(request.Question)
	if !ok {
		text, _, err := r.get(ctx, request.User, entity.IAKind)
		if err != nil {
			return entity.Reply{}, err
		}
		saved, picked := entity.PickIA(text)
		current := saved
		if !picked {
			var found bool
			if current, found, err = r.userIA(ctx, request.User); err != nil {
				return entity.Reply{}, err
			}
			if !found {
				current = entity.IAs[0]
			}
		}
		return entity.Reply{Text: entity.IAHelp(r.Command.Texts, current, !picked)}, nil
	}
	name := ia.Name
	if _, saved, err := r.get(ctx, request.User, ia.Credential); err != nil || !saved {
		if err != nil {
			return entity.Reply{}, err
		}
		if !request.Direct {
			return entity.Reply{Text: r.say(entity.MsgIANeedsTokenInSpace, "ia", name, "kind", ia.Credential,
				"private_only", r.say(entity.MsgPrivateOnly))}, nil
		}
		names, err := r.unsaved(ctx, request.User, ia.Needs)
		if err != nil {
			return entity.Reply{}, err
		}
		guide, buttons, err := r.guides(ctx, request.User, append(names, ia.Credential))
		return entity.Reply{Text: r.say(entity.MsgIANeedsToken, "ia", name, "guides", guide), Buttons: buttons}, err
	}
	return entity.Reply{Text: r.say(entity.MsgIASaving, "ia", name), Followup: func(ctx context.Context, message string) error {
		if err := r.Credentials.Save(ctx, request.User, entity.IAKind, name); err != nil {
			log.FromContext(ctx).WithError(err).Errorf("ia save failed")
			return r.update(ctx, message, entity.Update{Text: r.say(entity.MsgIASaveFailed, "error", err.Error())}, err)
		}
		return r.Replier.Update(ctx, message, entity.Update{Text: r.say(entity.MsgIASaved, "ia", name)})
	}}, nil
}

// model is /model <name>: save the user's model among the models of their AI; a model of
// another AI is not saved, and without a known name it shows the current one.
func (r *receiver) model(ctx context.Context, request entity.ChatRequest) (entity.Reply, error) {
	ia, found, err := r.userIA(ctx, request.User)
	if err != nil {
		return entity.Reply{}, err
	}
	if !found {
		ia = entity.IAs[0]
	}
	model, ok := entity.PickModel(request.Question, ia)
	if !ok {
		if other, owned := entity.ModelOwner(request.Question); owned {
			return entity.Reply{Text: r.say(entity.MsgModelOfOtherIA, "model", model, "ia", other.Name)}, nil
		}
		saved, picked, err := r.userModel(ctx, request.User, ia)
		if err != nil {
			return entity.Reply{}, err
		}
		if !picked {
			saved = r.Command.Models[ia.Name]
		}
		return entity.Reply{Text: entity.ModelHelp(r.Command.Texts, saved, !picked, ia)}, nil
	}
	return entity.Reply{Text: r.say(entity.MsgModelSaving, "model", model), Followup: func(ctx context.Context, message string) error {
		if err := r.Credentials.Save(ctx, request.User, entity.ModelKind, model); err != nil {
			log.FromContext(ctx).WithError(err).Errorf("model save failed")
			return r.update(ctx, message, entity.Update{Text: r.say(entity.MsgModelSaveFailed, "error", err.Error())}, err)
		}
		return r.Replier.Update(ctx, message, entity.Update{Text: r.say(entity.MsgModelSaved, "model", model)})
	}}, nil
}

// tokenHelp is only the AI login buttons, no text; the other tokens are taught by
// /token <name>.
func (r *receiver) tokenHelp(ctx context.Context, user string) (entity.Reply, error) {
	_, buttons, err := r.guides(ctx, user, entity.IACredentials())
	return entity.Reply{Buttons: buttons}, err
}

func (r *receiver) welcome(ctx context.Context, user string, names []string) (entity.Reply, error) {
	guides, buttons, err := r.guides(ctx, user, names)
	text := r.say(entity.MsgWelcome, "guides", guides)
	return entity.Reply{Text: text, Buttons: buttons}, err
}

// guides returns the steps of each kind and the login buttons. A kind with a login is one
// line and a button, with one closing line on the code for all of them; an oauth one ends with
// a link made for user.
func (r *receiver) guides(ctx context.Context, user string, names []string) (string, []entity.Button, error) {
	var logins, others []string
	var buttons []entity.Button
	for _, name := range names {
		kind, err := r.kind(ctx, user, name)
		if err != nil {
			return "", nil, err
		}
		if login, ok := r.Logins[name]; ok {
			link, err := login.Link(ctx, user)
			if err != nil {
				return "", nil, err
			}
			buttons = append(buttons, entity.Button{Label: kind.Button, Link: link})
			logins = append(logins, kind.LoginGuide())
			continue
		}
		link := ""
		if kind.OAuth != nil && r.Authorizer != nil {
			if link, err = r.Authorizer.Link(ctx, user, name); err != nil {
				return "", nil, err
			}
		}
		others = append(others, kind.Guide(link))
	}
	var guides []string
	if len(logins) > 0 {
		guides = append(guides, strings.Join(logins, "\n"), r.say(entity.MsgPasteCode))
	}
	return strings.Join(append(guides, others...), "\n\n"), buttons, nil
}

// kind returns the name kind as user is taught it: the Gemini login runs in their saved project.
func (r *receiver) kind(ctx context.Context, user, name string) (entity.CredentialKind, error) {
	kind := r.kinds[name]
	if name != "gemini" {
		return kind, nil
	}
	project, _, err := r.get(ctx, user, entity.GeminiProjectKind)
	if err != nil {
		return entity.CredentialKind{}, err
	}
	login := entity.GeminiLogin(r.Command.Texts, project)
	kind.Steps = login.Steps
	return kind, nil
}

// loginCode returns the AI and the code when text is the code a login page showed.
func (r *receiver) loginCode(text string) (string, string, bool) {
	code := strings.TrimSpace(text)
	for _, login := range loginCodes {
		if _, ok := r.Logins[login.ia]; ok && login.pattern.MatchString(code) {
			return login.ia, code, true
		}
	}
	return "", "", false
}

// login trades the pasted code for the name login, saves it and answers with it from now on.
func (r *receiver) login(request entity.ChatRequest, name, code string) entity.Reply {
	return entity.Reply{Text: r.say(entity.MsgSigningIn, "ia", name), Followup: func(ctx context.Context, message string) error {
		token, err := r.Logins[name].Exchange(ctx, request.User, code)
		if errors.IsUnauthorized(err) {
			guide, buttons, err2 := r.guides(ctx, request.User, []string{name})
			if err2 != nil {
				return err2
			}
			text := r.say(entity.MsgSignInRefused, "ia", name, "error", err.Error(), "guides", guide)
			return r.Replier.Update(ctx, message, entity.Update{Text: text, Buttons: buttons})
		}
		if err == nil {
			err = r.Credentials.Save(ctx, request.User, name, token)
		}
		if err == nil {
			err = r.Credentials.Save(ctx, request.User, entity.IAKind, name)
		}
		if err != nil {
			log.FromContext(ctx).WithError(err).Errorf("login failed")
			text := r.say(entity.MsgSignInFailed, "ia", name, "error", err.Error())
			return r.update(ctx, message, entity.Update{Text: text}, err)
		}
		return r.Replier.Update(ctx, message, entity.Update{Text: r.say(entity.MsgSignedIn, "ia", name)})
	}}
}

func subject(request entity.ChatRequest) string {
	if request.Thread != "" {
		return request.Thread
	}
	return DirectSubject
}

// split returns the uploaded attachments and the ones it cannot read (Drive files).
func split(items []entity.Attachment) (uploads, unreadable []entity.Attachment) {
	for _, item := range items {
		if item.Resource != "" {
			uploads = append(uploads, item)
		} else {
			unreadable = append(unreadable, item)
		}
	}
	return uploads, unreadable
}

func withSent(about string, sent []string) string {
	if len(sent) == 0 {
		return about
	}
	lines := make([]string, len(sent))
	for i, text := range sent {
		lines[i] = "- " + text
	}
	told := "Messages you sent in this conversation since the last answer" +
		" (the person may be replying to them):\n" + strings.Join(lines, "\n")
	if about == "" {
		return told
	}
	return about + "\n\n" + told
}

func (r *receiver) contextOf(uses, absent []string, guides string, private bool) string {
	var parts []string
	if len(uses) > 0 {
		lines := make([]string, len(uses))
		for i, use := range uses {
			lines[i] = "- " + use
		}
		parts = append(parts, "The person's credentials:\n"+strings.Join(lines, "\n"))
	}
	switch {
	case len(absent) > 0 && !private:
		parts = append(parts, fmt.Sprintf("The person has not added yet: %s. This conversation"+
			" is in a space with other people: never ask for nor teach a token here."+
			" If the question needs one of them, do not try without it nor answer"+
			" from memory: answer only with this sentence, copied as is: ", strings.Join(absent, ", "))+
			r.say(entity.MsgPrivateOnly))
	case len(absent) > 0:
		parts = append(parts, fmt.Sprintf("The person has not added yet: %s. If the question needs"+
			" one of them, do not try without it nor answer from memory: answer only"+
			" with its steps, copied as they are below.\n\n", strings.Join(absent, ", "))+guides)
	}
	return strings.Join(parts, "\n\n")
}

// fileNames returns names for items that stay inside the files folder and never repeat.
func fileNames(items []entity.Attachment) []string {
	names := make([]string, 0, len(items))
	seen := map[string]bool{}
	for i, item := range items {
		name := strings.TrimSpace(path.Base(strings.ReplaceAll(item.Name, "\\", "/")))
		if name == "" || name == "." || name == ".." || name == "/" {
			name = fmt.Sprintf("attachment-%d", i+1)
		}
		if seen[name] {
			name = fmt.Sprintf("%d-%s", i+1, name)
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

func (r *receiver) driveNote(items []entity.Attachment) string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.Name
		if names[i] == "" {
			names[i] = r.say(entity.MsgAttachmentName)
		}
	}
	return r.say(entity.MsgDriveUnsupported, "names", strings.Join(names, ", "))
}

// credentialEnv adds the env vars one saved credential gives a question: the token, plus the
// asking user's email when the kind's API logs in with email + token.
func credentialEnv(env map[string]string, kind entity.CredentialKind, token, user string) {
	env[kind.Env] = token
	if kind.EmailEnv != "" {
		env[kind.EmailEnv] = user
	}
}

// say returns the tenant's text of the message id; values are name, value pairs.
func (r *receiver) say(id string, values ...string) string {
	return r.Command.Texts.Say(id, values...)
}

// secrets are the values to mask in the answer: every credential of the asking person in env,
// not their own email, their name nor a plain value (a project id).
func (r *receiver) secrets(env map[string]string) []string {
	plain := map[string]bool{entity.RequesterEnv: true}
	for _, kind := range r.kinds {
		if kind.EmailEnv != "" {
			plain[kind.EmailEnv] = true
		}
		if kind.Plain {
			plain[kind.Env] = true
		}
	}
	var values []string
	for name, value := range env {
		if !plain[name] {
			values = append(values, value)
		}
	}
	return masker.Secrets(values...)
}

// masked returns files with every key masked: in the name and the text content; a binary
// file holding a credential is left out.
func masked(files []entity.File, secrets []string) []entity.File {
	out := make([]entity.File, 0, len(files))
	for _, file := range files {
		content, ok := masker.Content(file.Content, secrets)
		if !ok {
			continue
		}
		out = append(out, entity.File{Name: masker.Mask(file.Name, secrets), Content: content})
	}
	return out
}
