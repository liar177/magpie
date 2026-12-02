package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A Codex conversation whose history carries an agent_message sealed by the
// ChatGPT backend goes only to a ChatGPT account: an API provider can't open
// the seal. When the only such account is at its usage cap, the fallback was
// left out of the candidates too, so nothing served the turn and it was
// refused as "every account at its usage cap" — the fallback never asked,
// though it can serve the turn once the sealed message is left out with a
// note (withoutSealedMessages).
func TestSealedAgentMessageWithItsOnlyReaderCapped(t *testing.T) {
	codexSignedIn(t)
	capUsage(t, map[string]float64{"me@example.com": 92})
	if err := provider.SetAccountCap("codex", "me@example.com", 92); err != nil {
		t.Fatal(err)
	}
	fb := &scripted{replies: []reply{{200, "", chatSSEReply("pong")}}}
	scriptedOn(t, "fb", provider.Chat, fb)
	p, err := provider.Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	p.Fallback = []string{"fb/m"}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	const body = `{"model":"gpt-5.5","stream":true,"input":[{"type":"agent_message","content":[{"type":"input_text","text":"Message Type: MESSAGE\n\nhere is my result"},{"type":"encrypted_content","encrypted_content":"gAAAAAabcdefgh"}]}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || fb.n != 1 {
		t.Fatalf("%d %s (fallback asked %d times); want the turn served by the fallback", rec.Code, rec.Body.String(), fb.n)
	}
	if !strings.Contains(rec.Body.String(), "pong") {
		t.Fatalf("served as %s", rec.Body.String())
	}
}
