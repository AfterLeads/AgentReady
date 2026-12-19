package platform

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LoopbackHost is the only address a local page server listens on: the computer itself, never a network.
const LoopbackHost = "127.0.0.1"

// MaxLocalBody bounds the body of a request to the local page server.
const MaxLocalBody = 4 << 20

// LocalRequest is one request to the local page server, without any network type.
type LocalRequest struct {
	Method string
	Path   string
	Query  map[string]string // the first value of each query parameter
	Header func(name string) string
	Body   []byte
}

// LocalResponse is the answer to a LocalRequest.
type LocalResponse struct {
	Status      int
	ContentType string
	Body        []byte
	Headers     map[string]string
}

// LocalServer is a running local page server.
type LocalServer struct {
	URL  string // http://127.0.0.1:<port>
	Port int
	srv  *http.Server
	ln   net.Listener
	done chan struct{}
	once sync.Once
}

// ServeLocal starts a page server that listens on 127.0.0.1 only (port 0 picks a free port) and answers every
// request with handle. It is the one listener AgentReady has: 'agentready ui' runs it while a person keeps their
// terminal open. It refuses a request whose Host is not the loopback address and port (a web page cannot rebind a
// name of its own to it) and a body larger than MaxLocalBody; everything else is the handler's to decide.
func ServeLocal(port int, handle func(LocalRequest) LocalResponse) (*LocalServer, error) {
	if port < 0 || port > 65535 {
		return nil, errors.New("the port must be between 0 and 65535")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(LoopbackHost, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		_ = ln.Close()
		return nil, errors.New("the page server must listen on the loopback address")
	}
	s := &LocalServer{Port: addr.Port, ln: ln, done: make(chan struct{})}
	s.URL = "http://" + LoopbackHost + ":" + strconv.Itoa(addr.Port)
	host := LoopbackHost + ":" + strconv.Itoa(addr.Port)
	s.srv = &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      10 * time.Minute, // setting a project up runs git and may take a while
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host {
				http.Error(w, "wrong host", http.StatusMisdirectedRequest)
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, MaxLocalBody+1))
			if err != nil || len(body) > MaxLocalBody {
				http.Error(w, "the request is too large", http.StatusRequestEntityTooLarge)
				return
			}
			q := map[string]string{}
			for k, v := range r.URL.Query() {
				if len(v) > 0 {
					q[k] = v[0]
				}
			}
			res := handle(LocalRequest{Method: r.Method, Path: r.URL.Path, Query: q, Header: r.Header.Get, Body: body})
			h := w.Header()
			for k, v := range res.Headers {
				h.Set(k, v)
			}
			if res.ContentType != "" {
				h.Set("Content-Type", res.ContentType)
			}
			h.Set("Cache-Control", "no-store")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			if res.Status == 0 {
				res.Status = http.StatusOK
			}
			w.WriteHeader(res.Status)
			_, _ = w.Write(res.Body)
		}),
	}
	go func() {
		_ = s.srv.Serve(ln)
		s.once.Do(func() { close(s.done) })
	}()
	return s, nil
}

// Done is closed once the server has stopped.
func (s *LocalServer) Done() <-chan struct{} { return s.done }

// Close stops the server, letting requests in progress finish for a moment.
func (s *LocalServer) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := s.srv.Shutdown(ctx)
	<-s.done
	return err
}

// OpenBrowser asks the operating system to open a web address in the person's default browser. It only starts the
// opener; an error means none could be started, and the caller prints the address instead.
func OpenBrowser(url string) error {
	if !isLocalPage(url) {
		return errors.New("only the local page is opened")
	}
	var args []string
	switch runtime.GOOS {
	case "windows":
		args = []string{"rundll32", "url.dll,FileProtocolHandler", url}
	case "darwin":
		args = []string{"open", url}
	default:
		args = []string{"xdg-open", url}
	}
	path, err := LookPath(args[0])
	if err != nil {
		return err
	}
	// Started and left to run: an opener such as xdg-open can stay in the foreground as the browser itself, and
	// waiting for it, or stopping it after a time, would close the person's browser.
	cmd := exec.Command(path, args[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// isLocalPage reports whether url is http://127.0.0.1:<port> followed by nothing, a path or a query, so that no
// user part (a port followed by "@" and another host name) can send the browser to another host.
func isLocalPage(url string) bool {
	rest, ok := strings.CutPrefix(url, "http://"+LoopbackHost+":")
	if !ok {
		return false
	}
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 || i > 5 {
		return false
	}
	rest = rest[i:]
	if rest != "" && rest[0] != '/' && rest[0] != '?' {
		return false
	}
	return !strings.ContainsAny(rest, "@\\ \t\r\n")
}
