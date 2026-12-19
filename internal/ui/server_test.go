package ui

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// fakeBackend weakens protection when the action is a removal, and records what it applied.
type fakeBackend struct {
	mu      sync.Mutex
	applied []string
	failOn  string
}

func (f *fakeBackend) State() (any, error) { return map[string]any{"ok": true}, nil }

func (f *fakeBackend) Check(a Action) (*Check, error) {
	if a.Kind == f.failOn {
		return nil, core.M("AR-E1202")
	}
	if a.Kind == ActRemove {
		return &Check{Weakens: []string{"the tool's hooks stop checking its work"}, Summary: "remove " + a.Tool}, nil
	}
	return &Check{Changes: []string{"x"}, Summary: a.Kind}, nil
}

func (f *fakeBackend) Apply(a Action, person bool) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a.Kind == ActRemove && !person {
		return nil, errors.New("invariant: a removal needs a person")
	}
	f.applied = append(f.applied, a.Kind)
	return map[string]any{"kind": a.Kind, "person": person}, nil
}

const token = "0123456789abcdef"

func newTest() (*Server, *fakeBackend) {
	b := &fakeBackend{}
	s := NewServer(b, token, "xx", core.SystemRandom{})
	s.SetOrigin("http://127.0.0.1:5555")
	return s, b
}

func req(method, path string, headers map[string]string, body string) platform.LocalRequest {
	q := map[string]string{}
	if i := strings.Index(path, "?"); i >= 0 {
		for _, kv := range strings.Split(path[i+1:], "&") {
			k, v, _ := strings.Cut(kv, "=")
			q[k] = v
		}
		path = path[:i]
	}
	return platform.LocalRequest{Method: method, Path: path, Query: q, Body: []byte(body),
		Header: func(n string) string { return headers[n] }}
}

func api(method, path, body string) platform.LocalRequest {
	h := map[string]string{"X-AgentReady-Token": token, "Origin": "http://127.0.0.1:5555", "Content-Type": "application/json"}
	return req(method, path, h, body)
}

func decode(t *testing.T, r platform.LocalResponse) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("%d %s: %v", r.Status, r.Body, err)
	}
	return m
}

func TestThePageNeedsTheTokenAndCarriesAStrictPolicy(t *testing.T) {
	s, _ := newTest()
	if r := s.Handle(req("GET", "/", nil, "")); r.Status != 403 {
		t.Fatalf("no token: %d", r.Status)
	}
	if r := s.Handle(req("GET", "/?t=wrong", nil, "")); r.Status != 403 {
		t.Fatalf("wrong token: %d", r.Status)
	}
	r := s.Handle(req("GET", "/?t="+token, nil, ""))
	if r.Status != 200 || !strings.HasPrefix(r.ContentType, "text/html") {
		t.Fatalf("page: %d %s", r.Status, r.ContentType)
	}
	csp := r.Headers["Content-Security-Policy"]
	for _, want := range []string{"default-src 'none'", "script-src 'sha256-", "style-src 'sha256-", "connect-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy %q lacks %q", csp, want)
		}
	}
	if r.Headers["X-Frame-Options"] != "DENY" {
		t.Error("the page may be framed")
	}
	page := string(r.Body)
	if !strings.Contains(page, token) || !strings.Contains(page, `"lang":"en"`) {
		t.Error("the page does not carry its token and language")
	}
	if strings.Contains(page, "innerHTML") {
		t.Error("the page script writes HTML")
	}
	if r := s.Handle(req("GET", "/favicon.ico", nil, "")); r.Status != 204 {
		t.Errorf("favicon: %d", r.Status)
	}
	if r := s.Handle(req("GET", "/elsewhere", nil, "")); r.Status != 404 {
		t.Errorf("unknown path: %d", r.Status)
	}
}

func TestTheAPIRefusesAMissingTokenAnotherOriginAndAFormPost(t *testing.T) {
	s, b := newTest()
	if r := s.Handle(req("GET", "/api/state", nil, "")); r.Status != 403 {
		t.Fatalf("no token: %d", r.Status)
	}
	h := map[string]string{"X-AgentReady-Token": token, "Origin": "https://evil.example", "Content-Type": "application/json"}
	if r := s.Handle(req("POST", "/api/apply", h, `{"kind":"init"}`)); r.Status != 403 {
		t.Fatalf("another origin: %d", r.Status)
	}
	h = map[string]string{"X-AgentReady-Token": token, "Content-Type": "application/x-www-form-urlencoded"}
	if r := s.Handle(req("POST", "/api/apply", h, `{"kind":"init"}`)); r.Status != 415 {
		t.Fatalf("form post: %d", r.Status)
	}
	if len(b.applied) != 0 {
		t.Fatalf("a refused request changed the project: %v", b.applied)
	}
	if r := s.Handle(api("GET", "/api/state", "")); r.Status != 200 || decode(t, r)["ok"] != true {
		t.Fatalf("state: %d %s", r.Status, r.Body)
	}
	if r := s.Handle(api("GET", "/api/nothing", "")); r.Status != 404 {
		t.Fatalf("unknown api: %d", r.Status)
	}
}

func TestReadActionRefusesUnknownFieldsAndKinds(t *testing.T) {
	s, _ := newTest()
	for body, code := range map[string]string{
		`{"kind":"save","surprise":1}`: "AR-E1205",
		`{"kind":"save"}`:              "AR-E1205",
		`{"kind":"format-disk"}`:       "AR-E1205",
		`not json`:                     "AR-E1205",
	} {
		r := s.Handle(api("POST", "/api/check", body))
		if r.Status != 400 || !strings.Contains(string(r.Body), code) {
			t.Errorf("%s: %d %s", body, r.Status, r.Body)
		}
	}
	cfg := config.Defaults()
	b, _ := json.Marshal(Action{Kind: ActSave, Config: &cfg})
	if r := s.Handle(api("POST", "/api/check", string(b))); r.Status != 200 {
		t.Fatalf("a whole configuration: %d %s", r.Status, r.Body)
	}
}

func TestAChangeThatLoosensNothingIsDoneAtOnce(t *testing.T) {
	s, b := newTest()
	r := s.Handle(api("POST", "/api/apply", `{"kind":"init"}`))
	m := decode(t, r)
	if r.Status != 200 || m["done"] != true || len(b.applied) != 1 || b.applied[0] != ActInit {
		t.Fatalf("%d %v %v", r.Status, m, b.applied)
	}
	if res := m["result"].(map[string]any); res["person"] != false {
		t.Fatalf("no person typed a code: %v", res)
	}
	b.failOn = ActInit
	if r := s.Handle(api("POST", "/api/apply", `{"kind":"init"}`)); r.Status != 409 || !strings.Contains(string(r.Body), "AR-E1202") {
		t.Fatalf("a failed check: %d %s", r.Status, r.Body)
	}
}

func TestALooseningChangeWaitsForThePersonInTheTerminal(t *testing.T) {
	s, b := newTest()
	r := s.Handle(api("POST", "/api/apply", `{"kind":"remove","tool":"claude-code"}`))
	m := decode(t, r)
	if r.Status != 202 || m["state"] != "waiting" || len(b.applied) != 0 {
		t.Fatalf("%d %v %v", r.Status, m, b.applied)
	}
	id := m["id"].(string)
	var p *Pending
	select {
	case p = <-s.Confirmations():
	case <-time.After(time.Second):
		t.Fatal("the change did not reach the terminal")
	}
	if p.ID != id || len(p.Weakens) != 1 {
		t.Fatalf("pending %+v", p)
	}
	// A second loosening change waits its turn.
	if r := s.Handle(api("POST", "/api/apply", `{"kind":"remove","tool":"cursor"}`)); r.Status != 400 || !strings.Contains(string(r.Body), "AR-E1204") {
		t.Fatalf("second: %d %s", r.Status, r.Body)
	}
	if st := decode(t, s.Handle(api("GET", "/api/pending?id="+id, ""))); st["state"] != "waiting" {
		t.Fatalf("before the code: %v", st)
	}
	s.Confirm(p, true, nil)
	st := decode(t, s.Handle(api("GET", "/api/pending?id="+id, "")))
	if st["state"] != "done" || st["result"].(map[string]any)["person"] != true || len(b.applied) != 1 {
		t.Fatalf("after the code: %v %v", st, b.applied)
	}
	// A refusal in the terminal is recorded, and the next change may wait.
	r = s.Handle(api("POST", "/api/apply", `{"kind":"remove","tool":"cursor"}`))
	p = <-s.Confirmations()
	s.Confirm(p, false, core.M("AR-E1204", "{why}", "the person pressed Enter"))
	st = decode(t, s.Handle(api("GET", "/api/pending?id="+p.ID, "")))
	if r.Status != 202 || st["state"] != "failed" || !strings.Contains(string(mustJSON(st["error"])), "AR-E1204") || len(b.applied) != 1 {
		t.Fatalf("refused: %v %v", st, b.applied)
	}
	if ar := st["error"].(map[string]any)["ar"]; ar == nil {
		t.Fatal("the error has no Arabic text")
	}
	if r := s.Handle(api("GET", "/api/pending?id=nope", "")); r.Status != 404 {
		t.Fatalf("unknown pending: %d", r.Status)
	}
}

func TestClosingFromThePageEndsTheRun(t *testing.T) {
	s, _ := newTest()
	r := s.Handle(api("POST", "/api/close", `{}`))
	if r.Status != 200 {
		t.Fatalf("close: %d", r.Status)
	}
	select {
	case <-s.Closed():
	default:
		t.Fatal("not closed")
	}
	s.Handle(api("POST", "/api/close", `{}`)) // a second close is harmless
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
