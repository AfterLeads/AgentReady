package secrets

import (
	"crypto/rand"
	"math/big"
	"testing"
)

// An alphabet constant (the base62 digits of a short-code generator, the base64 digits) is not a secret, and the
// entropy rule used to flag it. Real keys and random tokens of the same characters are still caught.
func TestAlphabetConstantsAreNotSecrets(t *testing.T) {
	for _, line := range []string{
		`const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"`,
		`const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"`,
		`var b64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"`,
		`url = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"`,
	} {
		if got := rules(ScanLine("handler.go", 1, line)); got != "" {
			t.Errorf("an alphabet is not a secret: %q flagged %q", line, got)
		}
	}

	const base62 = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	fixed := []string{
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEYq8Zr2", // shaped like a cloud secret key
		"Zq8vR2mXk4TpL9wN3sYb7HcJ1dFgQ6eA",              // 32 random base62 characters
		base62 + "Zq8vR2mXk4TpL9wN3sYb7HcJ1dFgQ6eA",     // a key glued to an alphabet
	}
	for _, tok := range fixed {
		if !highEntropy(tok) {
			t.Errorf("a random key is still a secret: %q", tok)
		}
	}
	// The new exception never takes a random token away from the rule: random characters almost never stand in runs.
	for i := 0; i < 2000; i++ {
		tok := randomToken(base62+"+/", 40)
		if sequenceShare(tok) >= 0.8 {
			t.Fatalf("a random token counted as an alphabet: %q", tok)
		}
	}
}

func randomToken(alpha string, n int) string {
	b := make([]byte, n)
	for i := range b {
		k, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alpha))))
		b[i] = alpha[k.Int64()]
	}
	return string(b)
}
