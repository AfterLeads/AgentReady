package core

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestErrorCarriesTheEngineExitCode(t *testing.T) {
	err := &Error{Code: 3, Op: "load config", Msg: "unknown key", File: "config.yaml", Line: 7, Col: 3}
	if err.Error() != "config.yaml:7:3: load config: unknown key" {
		t.Fatalf("unexpected message: %q", err.Error())
	}
	var ce *Error
	if !errors.As(err, &ce) || ce.ExitCode() != 3 {
		t.Fatalf("the exit code must survive wrapping, got %v", err)
	}
	if (&Error{Code: 7, Op: "load config", Msg: "unknown key"}).Error() != "load config: unknown key" {
		t.Fatalf("without location the message is plain: %q", (&Error{Code: 7, Op: "load config", Msg: "unknown key"}).Error())
	}
}

func TestSystemClockReadsTimeUTC(t *testing.T) {
	var clock Clock = SystemClock{}
	now := clock.Now()
	if now.Location() != time.UTC {
		t.Fatal("the engine clock reports UTC")
	}
}

func TestIdentifierKindsRoundTrip(t *testing.T) {
	for _, kind := range Kinds {
		id := Format(kind, 42)
		if id != "AR-"+kind+"-0042" {
			t.Fatalf("format %s: got %q", kind, id)
		}
		k, n, err := Parse(id)
		if err != nil || k != kind || n != 42 {
			t.Fatalf("parse %q: %s %d %v", id, k, n, err)
		}
	}
	if Format("REQ", 12345) != "AR-REQ-12345" {
		t.Fatal("width grows past four digits")
	}
	for _, bad := range []string{"REQ-0001", "AR-BOGUS-0001", "AR-req-0001", "AR-REQ-1x", "AR-REQ-", "ar-req-0001"} {
		if _, _, err := Parse(bad); err == nil {
			t.Fatalf("%q must not parse", bad)
		}
	}
	if err := ValidKind("REQ"); err != nil {
		t.Fatal(err)
	}
	if err := ValidKind("BOGUS"); err == nil {
		t.Fatal("BOGUS is not a kind")
	}
}

func TestResolveAliasResolvesAliasesAndCanonicalIDs(t *testing.T) {
	index := map[string]string{"AR-REQ-0001-old": "AR-REQ-0001"}
	if got, ok := ResolveAlias(index, "AR-REQ-0001-old"); !ok || got != "AR-REQ-0001" {
		t.Fatalf("an alias must resolve to its item, got %q %v", got, ok)
	}
	if got, ok := ResolveAlias(index, "AR-REQ-0001"); !ok || got != "AR-REQ-0001" {
		t.Fatalf("a canonical identifier resolves to itself, got %q %v", got, ok)
	}
	if _, ok := ResolveAlias(index, "AR-REQ-9999"); ok {
		t.Fatal("an unknown identifier is not found")
	}
}

// The source gives as many bytes as asked for, and not the same twice: a key made from them is
// what tells two events apart that are alike in every other field.
func TestSystemRandomGivesBytesThatDiffer(t *testing.T) {
	var random Random = SystemRandom{}
	first, second := random.Bytes(16), random.Bytes(16)
	if len(first) != 16 || len(second) != 16 {
		t.Fatalf("sixteen bytes are asked for, got %d and %d", len(first), len(second))
	}
	if bytes.Equal(first, second) {
		t.Fatalf("two draws gave the same bytes: %x", first)
	}
	if allZero(first) {
		t.Fatal("a draw gave nothing but zero bytes")
	}
	if len(random.Bytes(0)) != 0 || len(random.Bytes(-1)) != 0 {
		t.Fatal("no bytes asked for, none given — for a negative count too")
	}
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}
