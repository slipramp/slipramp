package prpreview

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/slipramp/slipramp/internal/runreport/infrastructure"
)

func TestWebhookRequiresSignatureAndCoalescesWakeups(t *testing.T) {
	s := Service{secret: []byte("shared"), wake: make(chan struct{}, 1)}
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte("payload"))
	signed := fmt.Sprintf("sha256=%x", mac.Sum(nil))
	deliver := func(event, sig string, want int) {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/v1/webhooks/github", strings.NewReader("payload"))
		r.Header.Set("X-Hub-Signature-256", sig)
		r.Header.Set("X-GitHub-Event", event)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("event %s: HTTP %d", event, w.Code)
		}
	}
	deliver("pull_request", "sha256="+strings.Repeat("0", 64), 401)
	deliver("ping", signed, 202)
	if len(s.wake) != 0 {
		t.Fatal("unexpected reconciliation")
	}
	deliver("pull_request", signed, 202)
	deliver("pull_request", signed, 202)
	if len(s.wake) != 1 {
		t.Fatal("missing reconciliation")
	}
}

func TestPullRequestEligibility(t *testing.T) {
	p := pull{Number: 1, State: "open", Association: "COLLABORATOR"}
	p.Base.Ref = "main"
	p.Base.Repo.ID = 8
	p.Base.Repo.FullName = "example/infra"
	p.Head.Repo.ID = 8
	p.Head.SHA = strings.Repeat("b", 40)
	p.Base.SHA = strings.Repeat("a", 40)
	if !eligible(p, "example/infra", "main") {
		t.Fatal("same-repository PR was skipped")
	}
	for _, modify := range []func(*pull){
		func(p *pull) { p.Head.Repo.ID = 7 }, func(p *pull) { p.Base.Ref = "untracked" }, func(p *pull) { p.Association = "NONE" },
		func(p *pull) { p.State = "closed" }, func(p *pull) { p.Head.SHA = "branch" },
	} {
		other := p
		modify(&other)
		if eligible(other, "example/infra", "main") {
			t.Fatalf("accepted %+v", other)
		}
	}
}

func TestCommentPlanCounts(t *testing.T) {
	p := Preview{HeadSHA: strings.Repeat("a", 40), Number: 8}
	rows := []Result{{Status: "succeeded", Counts: &infrastructure.InfrastructureActionCounts{Create: 1, Replace: 2, Forget: 1}},
		{Status: "running"}}
	body, final := comment(p, rows, "https://example.org")
	if final || !strings.Contains(body, "1 create, 0 update, 2 replace, 0 delete, 1 forget") {
		t.Fatal(body)
	}
	rows[1].Status = "failed"
	if _, final := comment(p, rows, "https://example.org"); !final {
		t.Fatal("finished previews still pending")
	}
}
