package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A turn held short of its cap by what a turn there is taken to spend, and
// by turns come back no reading has yet, is let in when the account is the
// only one that serves it and the reading is still under its cap: holding
// it till the window renews leaves the request nowhere to go, while the
// vendor's own limit would still answer it.
func TestLetInAlone(t *testing.T) {
	short := &capHold{cap: 92, used: 84, turn: 10, ahead: 5}
	at := &capHold{cap: 92, used: 92}
	past := &capHold{cap: 92, used: 96}
	for _, c := range []struct {
		name  string
		h     *capHold
		alone bool
		want  bool
	}{
		{"short of its cap, the only one that serves it", short, true, true},
		{"short of its cap, another to go to", short, false, false},
		{"at its cap", at, true, false},
		{"past its cap", past, true, false},
		{"held at its cap, another to go to", at, false, false},
		{"nothing holds it", nil, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := letInAlone(c.h, c.alone); got != c.want {
				t.Fatalf("letInAlone = %v, want %v", got, c.want)
			}
		})
	}
}

// The reported case: an account a point under its cap, the only one that
// serves the model, a turn comes back that no reading counts, then a
// reading lands after it. Without the change the next turn is held short
// of the cap until the window renews.
func TestNearCapAloneTakesTheTurnShortOfItsCap(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 88}, nil, nil)
	capUsage(t, map[string]float64{"me@example.com": 88})
	if err := provider.SetAccountCap("codex", "me@example.com", 90); err != nil {
		t.Fatal(err)
	}
	srv := New()
	first := postAtOnce(t, srv, 1)
	waitFor(t, "the first turn sent", func() bool { return len(b.sent()) == 1 })
	close(b.open)
	if r := <-first; r.code != 200 {
		t.Fatalf("first: %d %s", r.code, r.body)
	}
	// a reading lands after that turn, and counts none of its turns: what
	// it may have spent is ahead of the reading, not in it
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	provider.ReadUsageNow(ctx, "codex", "me@example.com")
	code, body := resetPost(t, srv)
	if code != 200 {
		t.Fatalf("second: %d %s; want it let in, short of its cap and the only one that serves it", code, body)
	}
}

// unreadUsage is a ChatGPT backend whose usage can't be read: its turns
// answer as the Codex app's do, its /wham/usage never answers, so nothing
// counts the turns come back as read.
type unreadUsage struct {
	mu    sync.Mutex
	tried []string
	open  chan struct{}
	stop  chan struct{}
}

func newUnreadUsage(t *testing.T) *unreadUsage {
	t.Helper()
	b := &unreadUsage{open: make(chan struct{}), stop: make(chan struct{})}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/backend-api/codex/responses":
			io.ReadAll(r.Body)
			b.mu.Lock()
			b.tried = append(b.tried, r.Header.Get("chatgpt-account-id"))
			b.mu.Unlock()
			select {
			case <-b.open:
			case <-r.Context().Done():
				return
			}
			io.WriteString(w, sse(
				`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
				`data: {"type":"response.output_text.delta","delta":"pong"}`,
				`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
		case "/backend-api/wham/usage":
			select {
			case <-b.stop:
			case <-r.Context().Done():
			}
			w.WriteHeader(500)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(up.Close)
	t.Cleanup(func() {
		select {
		case <-b.open:
		default:
			close(b.open)
		}
		close(b.stop)
	})
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	return b
}

func (b *unreadUsage) sent() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.tried)
}

// The account a point under its cap, the only one that serves the model,
// and its usage unreadable: nothing counts the turns come back as read, so
// the hold stands until the window renews. It goes instead — the reading
// still under the cap — rather than be unusable for hours.
func TestNearCapAloneWhenItsUsageCantBeRead(t *testing.T) {
	codexSignedIn(t)
	b := newUnreadUsage(t)
	capUsage(t, map[string]float64{"me@example.com": 88})
	if err := provider.SetAccountCap("codex", "me@example.com", 90); err != nil {
		t.Fatal(err)
	}
	srv := New()
	first := postAtOnce(t, srv, 1)
	waitFor(t, "the first turn sent", func() bool { return b.sent() == 1 })
	close(b.open)
	if r := <-first; r.code != 200 {
		t.Fatalf("first: %d %s", r.code, r.body)
	}
	code, body := resetPost(t, srv)
	if code != 200 {
		t.Fatalf("second: %d %s; want it let in, short of its cap and the only one that serves it", code, body)
	}
}
