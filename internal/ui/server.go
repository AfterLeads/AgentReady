// Package ui is the settings page of 'agentready ui': the page itself, every setting it shows with its plain
// explanation in English and Arabic, and the handler of its local requests. The command serves the handler on
// 127.0.0.1 only, while it runs, and does the work through Backend; a change that loosens protection waits for a
// person to type a code in that command's terminal.
package ui

import (
	"crypto/subtle"
	"encoding/json"
	"strings"
	"sync"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// The request methods the page uses (package net/http stays in platform).
const (
	methodGet  = "GET"
	methodPost = "POST"
)

// Action kinds: what the page asks the project to do.
const (
	ActSave    = "save"    // write config.yaml
	ActUndo    = "undo"    // put back config.yaml as it was before a save
	ActInit    = "init"    // set AgentReady up in a project that has no vault yet
	ActInstall = "install" // install the adapter of an agent tool
	ActRemove  = "remove"  // remove the adapter of an agent tool
)

// Action is one change the page asks for.
type Action struct {
	Kind    string         `json:"kind"`
	Config  *config.Config `json:"config,omitempty"`
	BaseSHA string         `json:"base_sha,omitempty"` // config.yaml as the page loaded it, so a change made since is not lost
	Seq     int64          `json:"seq,omitempty"`      // the save to undo
	Tool    string         `json:"tool,omitempty"`
	With    []string       `json:"with,omitempty"` // adapter options
}

// Check is what an action would do: Weakens lists every way it loosens protection, and a person must confirm it
// when the list is not empty. Changes is the backend's own list of what changes, shown on the page as it is.
type Check struct {
	Changes any      `json:"changes"`
	Weakens []string `json:"weakens"`
	Summary string   `json:"summary"`
}

// Backend does the page's work in the project.
type Backend interface {
	// State is everything the page shows: the settings, the defaults, the checks found in the project, the agent
	// tools and the saves that can be undone.
	State() (any, error)
	// Check says what an action would do, without doing it.
	Check(a Action) (*Check, error)
	// Apply does an action. person is true once a person typed the code in the terminal.
	Apply(a Action, person bool) (any, error)
}

// Pending is an action that waits for a person in the terminal.
type Pending struct {
	ID      string   `json:"id"`
	Action  Action   `json:"-"`
	Weakens []string `json:"weakens"`
	Summary string   `json:"summary"`
	State   string   `json:"state"` // waiting, done or failed
	Result  any      `json:"result,omitempty"`
	Error   any      `json:"error,omitempty"`
}

// Server answers the page's requests. Every request but the page's own carries the token of this run.
type Server struct {
	backend Backend
	token   string
	lang    string
	random  core.Random
	origin  string

	work    sync.Mutex // one change at a time
	mu      sync.Mutex
	pending map[string]*Pending
	waiting *Pending
	queue   chan *Pending
	closed  chan struct{}
	once    sync.Once
}

// NewServer returns the handler of one run of the settings page.
func NewServer(b Backend, token, lang string, random core.Random) *Server {
	if lang != "ar" {
		lang = "en"
	}
	return &Server{backend: b, token: token, lang: lang, random: random, pending: map[string]*Pending{},
		queue: make(chan *Pending, 1), closed: make(chan struct{})}
}

// SetOrigin records the page's own address (http://127.0.0.1:<port>), the only origin a change may come from.
func (s *Server) SetOrigin(origin string) { s.origin = origin }

// Confirmations delivers the actions that wait for a person in the terminal, one at a time.
func (s *Server) Confirmations() <-chan *Pending { return s.queue }

// Closed is closed when the person ends the run from the page.
func (s *Server) Closed() <-chan struct{} { return s.closed }

// Confirm does a pending action after the person typed the code (person true), or records why it was not given.
func (s *Server) Confirm(p *Pending, person bool, refusal error) {
	var res any
	err := refusal
	if err == nil && person {
		s.work.Lock()
		res, err = s.backend.Apply(p.Action, true)
		s.work.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		p.State, p.Error = "failed", ErrorBody(err)
	} else {
		p.State, p.Result = "done", res
	}
	if s.waiting == p {
		s.waiting = nil
	}
}

type errorJSON struct {
	EN *core.Error `json:"en"`
	AR *core.Error `json:"ar"`
}

// ErrorBody is an error as the page shows it, in both languages.
func ErrorBody(err error) any {
	e := core.As(err)
	return errorJSON{EN: e, AR: e.In("ar")}
}

func reply(status int, v any) platform.LocalResponse {
	b, err := json.Marshal(v)
	if err != nil {
		return reply(500, map[string]any{"error": ErrorBody(core.Internal(err))})
	}
	return platform.LocalResponse{Status: status, ContentType: "application/json; charset=utf-8", Body: b}
}

func fail(err error) platform.LocalResponse {
	status := 400
	switch core.As(err).Category {
	case core.CatConflict:
		status = 409
	case core.CatInternal, core.CatEnv:
		status = 500
	case core.CatNotFound:
		status = 404
	}
	return reply(status, map[string]any{"error": ErrorBody(err)})
}

func (s *Server) tokenOK(t string) bool {
	return t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1
}

var denied = platform.LocalResponse{Status: 403, ContentType: "text/plain; charset=utf-8",
	Body: []byte("Open the address that 'agentready ui' printed in its terminal.\n")}

// Handle answers one request of the page.
func (s *Server) Handle(r platform.LocalRequest) platform.LocalResponse {
	switch {
	case r.Path == "/" && r.Method == methodGet:
		if !s.tokenOK(r.Query["t"]) {
			return denied
		}
		return s.page()
	case r.Path == "/favicon.ico":
		return platform.LocalResponse{Status: 204}
	case !strings.HasPrefix(r.Path, "/api/"):
		return platform.LocalResponse{Status: 404, ContentType: "text/plain; charset=utf-8", Body: []byte("not found\n")}
	}
	if !s.tokenOK(r.Header("X-AgentReady-Token")) {
		return denied
	}
	if r.Method == methodPost {
		if o := r.Header("Origin"); o != "" && o != s.origin {
			return denied
		}
		if !strings.HasPrefix(r.Header("Content-Type"), "application/json") {
			return reply(415, map[string]any{"error": "send JSON"})
		}
	}
	switch r.Method + " " + r.Path {
	case "GET /api/state":
		st, err := s.backend.State()
		if err != nil {
			return fail(err)
		}
		return reply(200, st)
	case "POST /api/check":
		a, err := readAction(r.Body)
		if err != nil {
			return fail(err)
		}
		c, err := s.backend.Check(a)
		if err != nil {
			return fail(err)
		}
		return reply(200, c)
	case "POST /api/apply":
		a, err := readAction(r.Body)
		if err != nil {
			return fail(err)
		}
		return s.apply(a)
	case "GET /api/pending":
		s.mu.Lock()
		defer s.mu.Unlock()
		p, ok := s.pending[r.Query["id"]]
		if !ok {
			return reply(404, map[string]any{"error": ErrorBody(core.M("AR-E1204", "{why}", "this run of the settings page has no such change waiting"))})
		}
		return reply(200, p)
	case "POST /api/close":
		s.once.Do(func() { close(s.closed) })
		return reply(200, map[string]any{"closed": true})
	}
	return platform.LocalResponse{Status: 404, ContentType: "text/plain; charset=utf-8", Body: []byte("not found\n")}
}

func readAction(body []byte) (Action, error) {
	var a Action
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, core.M("AR-E1205", "{what}", "the request", "{why}", "the page sent a setting this version does not know: "+err.Error())
	}
	switch a.Kind {
	case ActSave:
		if a.Config == nil {
			return a, core.M("AR-E1205", "{what}", "an empty save", "{why}", "a save carries the whole configuration")
		}
	case ActUndo, ActInit, ActInstall, ActRemove:
	default:
		return a, core.M("AR-E1205", "{what}", a.Kind, "{why}", "the page asks for save, undo, init, install or remove")
	}
	return a, nil
}

// apply does an action straight away, or, when it loosens protection, queues it for the person in the terminal.
func (s *Server) apply(a Action) platform.LocalResponse {
	s.work.Lock()
	c, err := s.backend.Check(a)
	if err != nil {
		s.work.Unlock()
		return fail(err)
	}
	if len(c.Weakens) == 0 {
		res, err := s.backend.Apply(a, false)
		s.work.Unlock()
		if err != nil {
			return fail(err)
		}
		return reply(200, map[string]any{"done": true, "result": res})
	}
	s.work.Unlock()
	id, err := core.RandomHex(s.random, 8)
	if err != nil {
		return fail(core.Internal(err))
	}
	p := &Pending{ID: id, Action: a, Weakens: c.Weakens, Summary: c.Summary, State: "waiting"}
	s.mu.Lock()
	if s.waiting != nil {
		s.mu.Unlock()
		return fail(core.M("AR-E1204", "{why}", "another change is waiting for its code in the terminal; type it there, or press Enter to cancel it"))
	}
	s.waiting = p
	s.pending[id] = p
	first := *p // what the page gets back, copied before the terminal can answer
	s.mu.Unlock()
	s.queue <- p
	return reply(202, &first)
}
