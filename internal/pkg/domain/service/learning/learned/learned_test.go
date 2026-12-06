package learned

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/datastore/credential/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
)

type fakeSender struct {
	sent []string
	err  error
}

func (*fakeSender) Issue(context.Context, string, string) (string, error) { return "", nil }

func (*fakeSender) Revoke(context.Context, string, string) error { return nil }

func (*fakeSender) Send(context.Context, string, string, string) (string, error) { return "", nil }

func (s *fakeSender) Forward(_ context.Context, requester, to, text string) (string, error) {
	s.sent = append(s.sent, requester+">"+to+": "+text)
	return "", s.err
}

func (*fakeSender) RememberDM(context.Context, string, string) {}

// failing fails Get or Save.
type failing struct {
	credential.Repository
	getErr, saveErr error
}

func (f failing) Get(ctx context.Context, user, kind string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	return f.Repository.Get(ctx, user, kind)
}

func (f failing) Save(ctx context.Context, user, kind, token string) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	return f.Repository.Save(ctx, user, kind, token)
}

var now = func() time.Time { return time.Date(2026, 3, 1, 12, 0, 0, 0, time.FixedZone("x", 3600)) }

func checkpoint(t *testing.T, store credential.Repository) string {
	saved, err := store.Get(context.Background(), CheckpointUser, CheckpointKind)
	require.NoError(t, err)
	return saved
}

func TestFirstCheckOnlySaves(t *testing.T) {
	store, q := memory.New(), &queue.Fake{}
	New(q, &fakeSender{}, store, now).Check(context.Background())
	assert.Equal(t, "2026-03-01T11:00:00Z", checkpoint(t, store))
	assert.Empty(t, q.Afters)
}

func TestTellsClosed(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	require.NoError(t, store.Save(ctx, CheckpointUser, CheckpointKind, "2026-03-01T00:00:00Z"))
	q := &queue.Fake{
		Closed: []queue.Closed{
			{IID: 2, Title: "Late", ClosedAt: "2026-03-01T10:00:00Z", Description: "Requested by Bob@X.com in the chat."},
			{IID: 1, Title: "PDF", ClosedAt: "2026-03-01T09:00:00.5Z", Closer: "Bia",
				Description: "read PDFs\n\nRequested by ana@x.com in the chat."},
			{IID: 3, Title: "Old", ClosedAt: "2026-03-01T00:00:00Z", Description: "Requested by old@x.com in the chat."},
			{IID: 4, Title: "Moved", ClosedAt: "2026-03-01T11:00:00Z", Moved: true, Description: "Requested by m@x.com in the chat."},
			{IID: 5, Title: "Bad", ClosedAt: "nope"},
			{IID: 6, Title: "Nobody", ClosedAt: "2026-03-01T09:30:00Z"},
		},
		Notes: map[int][]string{1: {"also\n\nRequested by bob@x.com in the chat.", "first", "Done, see the skill.",
			"more\n\nRequested by ANA@x.com in the chat."}},
	}
	s := &fakeSender{err: errors.NotFoundf("bob")}
	New(q, s, store, now).Check(ctx)
	assert.Equal(t, []string{"2026-03-01T00:00:00Z"}, q.Afters)
	assert.Equal(t, []string{
		"Bia>ana@x.com: I learned what you asked: <https://q/1|PDF>\n\nDone, see the skill.",
		"Bia>bob@x.com: I learned what you asked: <https://q/1|PDF>\n\nDone, see the skill.",
		"learning queue>bob@x.com: I learned what you asked: <https://q/2|Late>",
	}, s.sent)
	assert.Equal(t, "2026-03-01T10:00:00Z", checkpoint(t, store))
}

func TestFailures(t *testing.T) {
	ctx := context.Background()
	saved := func(at string) credential.Repository {
		store := memory.New()
		require.NoError(t, store.Save(ctx, CheckpointUser, CheckpointKind, at))
		return store
	}
	closed := []queue.Closed{{IID: 1, Title: "A", ClosedAt: "2026-03-01T09:00:00Z"}}
	down := errors.ServiceUnavailablef("down")

	q := &queue.Fake{}
	New(q, nil, failing{Repository: memory.New(), getErr: down}, now).Check(ctx)
	New(q, nil, failing{Repository: memory.New(), saveErr: down}, now).Check(ctx)
	New(q, nil, saved("yesterday"), now).Check(ctx)
	assert.Empty(t, q.Afters)

	New(&queue.Fake{Err: down}, nil, saved("2026-03-01T00:00:00Z"), now).Check(ctx)

	store := saved("2026-03-01T00:00:00Z")
	New(&queue.Fake{Closed: closed, CommentsErr: down}, nil, store, now).Check(ctx)
	assert.Equal(t, "2026-03-01T00:00:00Z", checkpoint(t, store))

	New(&queue.Fake{Closed: closed}, nil, failing{Repository: saved("2026-03-01T00:00:00Z"), saveErr: down}, now).Check(ctx)
}

func TestKeep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		Keep(ctx, func(context.Context) {
			if calls.Add(1) == 2 {
				cancel()
			}
		}, time.Millisecond)
		close(done)
	}()
	<-done
	assert.Equal(t, int32(2), calls.Load())
}
