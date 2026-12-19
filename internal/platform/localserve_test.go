package platform

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func startEcho(t *testing.T) *LocalServer {
	t.Helper()
	s, err := ServeLocal(0, func(r LocalRequest) LocalResponse {
		return LocalResponse{ContentType: "text/plain", Body: []byte(r.Method + " " + r.Path + " " + r.Query["a"] + " " + r.Header("X-Test") + " " + string(r.Body)),
			Headers: map[string]string{"X-Extra": "yes"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestServeLocalListensOnTheLoopbackAddressOnly(t *testing.T) {
	s := startEcho(t)
	if !strings.HasPrefix(s.URL, "http://127.0.0.1:") || s.Port == 0 || s.URL != "http://127.0.0.1:"+strconv.Itoa(s.Port) {
		t.Fatalf("url %q port %d", s.URL, s.Port)
	}
	if tcp, ok := s.ln.Addr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
		t.Fatalf("listens on %v", s.ln.Addr())
	}
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/x?a=1", strings.NewReader("body"))
	req.Header.Set("X-Test", "h")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || string(b) != "POST /x 1 h body" {
		t.Fatalf("%d %q", res.StatusCode, b)
	}
	for k, v := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "X-Extra": "yes", "Content-Type": "text/plain"} {
		if res.Header.Get(k) != v {
			t.Errorf("%s = %q", k, res.Header.Get(k))
		}
	}
}

func TestServeLocalRefusesAnotherHostAndALargeBody(t *testing.T) {
	s := startEcho(t)
	req, _ := http.NewRequest(http.MethodGet, s.URL+"/", nil)
	req.Host = "evil.example:" + strconv.Itoa(s.Port)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("another host: %d", res.StatusCode)
	}
	big := bytes.Repeat([]byte("a"), MaxLocalBody+1)
	res, err = http.Post(s.URL+"/", "text/plain", bytes.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("large body: %d", res.StatusCode)
	}
}

func TestServeLocalChecksThePortAndStops(t *testing.T) {
	if _, err := ServeLocal(-1, nil); err == nil {
		t.Fatal("a negative port was accepted")
	}
	if _, err := ServeLocal(70000, nil); err == nil {
		t.Fatal("a port above 65535 was accepted")
	}
	s := startEcho(t)
	if _, err := ServeLocal(s.Port, nil); err == nil {
		t.Fatal("a port in use was accepted")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not stop")
	}
	if _, err := http.Get(s.URL + "/"); err == nil {
		t.Fatal("the server still answers after Close")
	}
}

func TestOpenBrowserOpensOnlyTheLocalPage(t *testing.T) {
	for _, u := range []string{"https://example.com", "file:///etc/passwd", "http://127.0.0.1.example.com:80/", "javascript:alert(1)", "http://" + "127.0.0.1:80@evil.example/", "http://127.0.0.1:/", "http://" + "127.0.0.1:8080\\@x"} {
		if err := OpenBrowser(u); err == nil {
			t.Errorf("OpenBrowser(%q) was allowed", u)
		}
	}
}

func TestIsLocalPage(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:8080", "http://127.0.0.1:8080/", "http://127.0.0.1:1/?t=abc"} {
		if !isLocalPage(u) {
			t.Errorf("%q is the local page", u)
		}
	}
}
