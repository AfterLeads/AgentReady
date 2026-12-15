package secrets

import (
	"encoding/base64"
	"strings"
	"testing"
)

// The edges of the scanner, with fixed values: the other tests build their canaries from random bytes, so without
// these some branches would be reached in one run and not in the next.
func TestEdgesWithFixedValues(t *testing.T) {
	seg := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	jwt := seg(`{"alg":"HS256","typ":"JWT"}`) + "." + seg(`{"sub":"1234567890"}`) + "." + seg("signature-bytes-here")
	if !jwtHeader(jwt) || jwtHeader("eyJ!!!!.x.y") || jwtHeader(seg("not json")+".a.b") {
		t.Fatal("a JWT needs a header segment that decodes to a JSON object")
	}
	if got := rules(ScanLine("a.txt", 3, "auth: "+jwt)); got != JWT {
		t.Fatalf("a JWT on a line: %q", got)
	}
	if (Finding{Path: "a.txt"}).Where() != "a.txt" || (Finding{Path: "a.txt", Line: 12}).Where() != "a.txt:12" {
		t.Fatal("Where names the line only when there is one")
	}
	if itoa(0) != "0" || itoa(305) != "305" {
		t.Fatal("itoa")
	}
	if a, err := ParseAllowlist([]byte(" \n")); err != nil || len(a.Allow) != 0 {
		t.Fatalf("an empty allowlist: %v %v", a, err)
	}
	if !inSpans([]int{4, 8}, [][]int{{0, 2}, {3, 9}}) || inSpans([]int{4, 12}, [][]int{{3, 9}}) {
		t.Fatal("inSpans")
	}
	gh := "gh" + "p_" + strings.Repeat("aB3", 12)
	if got := rules(ScanLine("min.js", 1, strings.Repeat("x", 5000)+gh)); got != "" {
		t.Fatalf("a long line is scanned for its first 4096 bytes only: %q", got)
	}
	diff := "+++ \"b/sp ace.txt\"\n@@ -0,0 +1,2 @@\n+plain\n+token = \"" + gh + "\"\n+++ /dev/null\n+" + gh + "\n"
	fs := ScanDiff([]byte(diff), nil)
	if len(fs) != 1 || fs[0].Path != "sp ace.txt" || fs[0].Line != 2 {
		t.Fatalf("a quoted file name in a diff: %+v", fs)
	}
	if out := RedactJSON([]byte("not json " + gh)); strings.Contains(string(out), gh) {
		t.Fatalf("text that is not JSON is redacted as text: %s", out)
	}
	if in := []byte(`{"a":"b"}`); string(RedactJSON(in)) != string(in) {
		t.Fatal("a document without a secret comes back unchanged")
	}
	if out := RedactJSON([]byte(`{"t":"` + gh + `"}` + "\n")); strings.Contains(string(out), gh) || !strings.HasSuffix(string(out), "\n") {
		t.Fatalf("redacted JSON keeps its final newline: %q", out)
	}
}
