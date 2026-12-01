package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A turn held short of its cap by what a turn there is taken to spend, and
// by turns come back no reading has yet, is let in when the account is the
// only one that serves it and the reading is still under its cap: holding
// it till the window renews leaves the request nowhere to go, while the
// vendor's own limit would still answer it (the report: a Codex Plus
// account read at 84% of a 92% cap, refused 429 "every account at its
// usage cap" for the rest of the window).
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

// The account a point under its cap, the only one that serves the model:
// a turn comes back that no reading counts, so the next one is held short
// of the cap by that guess (nearCapHeld's ahead). Nothing else serves it,
// so it goes — the reading is still under the cap — rather than every
// request answered 429 till the window renews.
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
