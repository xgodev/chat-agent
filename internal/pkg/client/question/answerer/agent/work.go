// Package agent is what the Claude and Gemini answerers share: the question's folders, the
// session handoff, the files the agent made, the MCP servers and the CLI process.
package agent

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/plugins"
)

// Limits of the files the agent makes.
const (
	// MaxImages is how many PNGs an answer shows.
	MaxImages = 4
	// MaxImageBytes keeps bigger PNGs out of the answer (a chart is far smaller).
	MaxImageBytes = 5 << 20
	// MaxFileBytes keeps a bigger file (PDF, spreadsheet) out: the bot holds it in memory.
	MaxFileBytes = 20 << 20
)

// Folder modes: the agent runs as another user.
const (
	// HandoffMode lets others create files and open known names, not list; only owners delete.
	HandoffMode = 0o733 | os.ModeSticky
	// readable is a file or folder the agent user reads.
	readable = 0o644
)

// Work is one question on the bot's side: the CLI's env, the plugin folders and the folders the
// agent user reads and writes, deleted by Close.
type Work struct {
	// Env is the CLI's env: the user's credentials and the session's settings.
	Env map[string]string
	// Requester is the asking user's email, taken out of Env.
	Requester string
	// Root is the marketplace folder of this question.
	Root string
	// Paths are the folders of the marketplace's plugins.
	Paths []string
	// User is the uid the question runs as, its own while it runs (Pool).
	User       int
	base       string
	folders    []string
	output     string
	handoff    string
	closeProxy func()
	closed     sync.Once
}

// Prepare returns the work of question on the marketplace at root: a NotValid error when the
// marketplace is unreadable or ServiceUnavailable when every agent user is busy. The question
// runs as a user of its own (UserEnv), taken from Pool until Close. The person's credentials
// go to credentials, which hands the agent only stand-ins and a token of this question's user,
// valid until Close. The files of the question go to a folder the agent user can read
// (session.AttachmentsEnv); what it makes goes to session.OutputEnv; the question's session,
// if any, goes through a handoff folder (session.SessionDirEnv).
func Prepare(root string, question entity.Question, credentials *proxy.Proxy) (*Work, error) {
	paths, err := plugins.Paths(root)
	if err != nil {
		return nil, err
	}
	user, err := Pool.Take()
	if err != nil {
		return nil, err
	}
	w := &Work{Env: make(map[string]string, len(question.Env)+5), Root: root, Paths: paths, User: user, base: Pool.Folder(user)}
	for key, value := range question.Env {
		w.Env[key] = value
	}
	w.Requester = w.Env[entity.RequesterEnv]
	delete(w.Env, entity.RequesterEnv)
	agentEnv, closeProxy := credentials.Open(w.Env, credentials.Secrets(question.Command.Kinds()), user)
	w.closeProxy = closeProxy
	for key, value := range agentEnv {
		w.Env[key] = value
	}
	instructions := question.Command.Instructions
	if instructions == "" {
		instructions = entity.DefaultInstructions
	}
	w.Env[UserEnv] = strconv.Itoa(user)
	w.Env[session.InstructionsFileEnv] = filepath.Join(root, instructions)
	w.output, err = w.folder("output-", HandoffMode)
	w.Env[session.OutputEnv] = w.output
	if err == nil && question.Session != nil {
		err = w.hand(question.Session)
	}
	if err == nil && len(question.Files) > 0 {
		err = w.attach(question.Files)
	}
	if err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

// attach writes the question's files to a folder the agent user reads, named in Env.
func (w *Work) attach(files []entity.File) error {
	attachments, err := w.folder("attachments-", 0o755)
	for _, file := range files {
		if err == nil {
			err = os.WriteFile(filepath.Join(attachments, filepath.Base(file.Name)), file.Content, readable) //nolint:gosec // reason: the agent user reads it
		}
	}
	w.Env[session.AttachmentsEnv] = attachments
	return err
}

// folder makes a folder of the question with mode, deleted by Close.
func (w *Work) folder(prefix string, mode os.FileMode) (string, error) {
	folder, err := os.MkdirTemp(w.base, prefix)
	if err != nil {
		return "", err
	}
	w.folders = append(w.folders, folder)
	return folder, os.Chmod(folder, mode)
}

// hand makes the folder the session's transcript goes through, with the saved one in it, and
// names it in Env; the agent session places it where the CLI resumes from and hands the new one
// back.
func (w *Work) hand(saved *entity.Session) error {
	folder, err := w.folder("subject-", HandoffMode)
	if err == nil && saved.Transcript != nil {
		incoming := filepath.Join(folder, session.Incoming)
		if err = os.WriteFile(incoming, saved.Transcript, readable); err == nil { //nolint:gosec // reason: the agent user reads it
			err = os.Chmod(incoming, readable)
		}
	}
	if err != nil {
		return err
	}
	w.handoff = folder
	w.Env[session.SessionDirEnv] = folder
	w.Env[session.SessionIDEnv] = saved.ID
	return nil
}

// Outgoing returns the transcript the agent handed back, nil when none.
func (w *Work) Outgoing() []byte {
	if w.handoff == "" {
		return nil
	}
	content, _ := os.ReadFile(filepath.Join(w.handoff, session.Outgoing))
	return content
}

// Produced returns the first MaxImages PNGs of the output folder by name and the other files,
// leaving out the too big ones. Only regular files, opened without following links: the agent
// writes the folder and must not hand over the bot's own files.
func (w *Work) Produced() ([][]byte, []entity.File) {
	entries, _ := os.ReadDir(w.output)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	var images [][]byte
	var files []entity.File
	for _, name := range names {
		png := strings.EqualFold(filepath.Ext(name), ".png")
		limit := int64(MaxFileBytes)
		if png {
			limit = MaxImageBytes
		}
		content, ok := readRegular(filepath.Join(w.output, name), limit)
		switch {
		case !ok:
		case !png:
			files = append(files, entity.File{Name: name, Content: content})
		case len(images) < MaxImages:
			images = append(images, content)
		}
	}
	return images, files
}

// readRegular returns path if it is a regular file of at most limit bytes.
func readRegular(path string, limit int64) ([]byte, bool) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, false
	}
	content := make([]byte, info.Size())
	n, _ := file.Read(content)
	return content[:n], true
}

// Close deletes the question's folders, makes its proxy token invalid and gives its user back.
func (w *Work) Close() {
	w.closed.Do(func() {
		w.closeProxy()
		for _, folder := range w.folders {
			_ = os.RemoveAll(folder)
		}
		Pool.Give(w.User)
	})
}

// Endpoint is a remote MCP server the CLI reaches with a bearer token.
type Endpoint struct {
	// URL is the server's address.
	URL string
	// Token goes in Authorization: Bearer.
	Token string
}

// OAuth returns the MCP server of each oauth kind the user has, by kind name, with the stand-in
// of its token (the bot's egress proxy sends the token to the server). The stand-ins are taken
// out of env, so they reach only the agent's MCP client.
func OAuth(kinds map[string]entity.CredentialKind, env map[string]string) map[string]Endpoint {
	servers := map[string]Endpoint{}
	for name, kind := range kinds {
		if kind.OAuth == nil {
			continue
		}
		if token, ok := env[kind.Env]; ok {
			delete(env, kind.Env)
			servers[name] = Endpoint{URL: kind.OAuth.MCPURL, Token: token}
		}
	}
	return servers
}

// Origins keeps the sites the plugins of each marketplace copy mention: read once per copy,
// whose files never change.
type Origins struct {
	mu     sync.Mutex
	byRoot map[string][]string
}

// Allowed returns the sites the browser may open: the tenant's (always) and the plugins'.
func (o *Origins) Allowed(allowed []string, root string, paths []string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.byRoot == nil {
		o.byRoot = map[string][]string{}
	}
	origins, ok := o.byRoot[root]
	if !ok {
		origins = plugins.Origins(paths)
		o.byRoot[root] = origins
	}
	return strings.Join(append(append([]string{}, allowed...), origins...), ";")
}
