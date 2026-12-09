package agent

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/xgodev/boost/model/errors"
)

// The agent users of the image (Dockerfile): every running question runs as one of its own, so
// no question reads another's /proc/<pid>/environ nor its files.
const (
	// FirstUser is the uid of the first question user (agent1); agent (1001) only installs
	// the plugins.
	FirstUser = 1002
	// UserCount is how many question users the image has: at most that many questions run at
	// once.
	UserCount = 32
	// UserFolders holds a folder per question user (<uid>, bot:<uid>, mode 0710) where the bot
	// makes the folders of that user's question: only that user enters it, and cannot rename them.
	UserFolders = "/var/lib/chat-agent/questions"
)

// UserEnv is the uid the image's wrapper runs the question as.
const UserEnv = "CHAT_AGENT_AGENT_UID"

// Users is a pool of question users: each running question takes one of its own.
type Users struct {
	mu      sync.Mutex
	free    []int
	folders string
}

// NewUsers returns the pool of count uids from first, whose folders are under folders.
func NewUsers(first, count int, folders string) *Users {
	free := make([]int, count)
	for i := range free {
		free[i] = first + i
	}
	return &Users{free: free, folders: folders}
}

// Pool is the image's question users.
var Pool = NewUsers(FirstUser, UserCount, UserFolders)

// Take returns a free uid, ServiceUnavailable when every one is busy.
func (u *Users) Take() (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.free) == 0 {
		return 0, errors.NewServiceUnavailable(nil, "every agent user is busy")
	}
	uid := u.free[0]
	u.free = u.free[1:]
	return uid, nil
}

// Give hands uid back.
func (u *Users) Give(uid int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.free = append(u.free, uid)
}

// Folder returns where the bot makes the folders of uid's question: its folder when the image
// has it, else the temp folder (a run outside the image, with no agent user).
func (u *Users) Folder(uid int) string {
	folder := filepath.Join(u.folders, strconv.Itoa(uid))
	if info, err := os.Stat(folder); err == nil && info.IsDir() {
		return folder
	}
	return ""
}
