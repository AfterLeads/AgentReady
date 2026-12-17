package approval

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"path/filepath"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// EvidenceKeyFile is the name of the evidence signing key in the user directory, beside the approval key.
const EvidenceKeyFile = "evidence.key"

const (
	privateBlock = "AGENTREADY ED25519 PRIVATE KEY"
	publicBlock  = "AGENTREADY ED25519 PUBLIC KEY"
)

// EvidenceKeyPath is where the evidence signing key lives.
func EvidenceKeyPath() (string, error) {
	d, err := platform.UserDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, EvidenceKeyFile), nil
}

// NewEvidenceKey makes an Ed25519 key pair.
func NewEvidenceKey() (ed25519.PrivateKey, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := (core.SystemRandom{}).Read(seed); err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// WriteEvidenceKey stores the private key, readable by its owner only, outside every repository root.
func WriteEvidenceKey(k ed25519.PrivateKey, roots []string) (string, error) {
	path, err := EvidenceKeyPath()
	if err != nil {
		return "", err
	}
	if p := inside(path, roots); p != "" {
		return path, &KeyProblem{Path: path, Reason: "the key would lie inside the repository " + p + "; set AGENTREADY_HOME to a directory outside every repository"}
	}
	return path, platform.WritePrivate(path, pem.EncodeToMemory(&pem.Block{Type: privateBlock, Bytes: k.Seed()}))
}

// LoadEvidenceKey reads the evidence signing key. It refuses a key inside a repository root, a key readable by
// others and a file that is not such a key.
func LoadEvidenceKey(roots []string) (ed25519.PrivateKey, string, error) {
	path, err := EvidenceKeyPath()
	if err != nil {
		return nil, "", err
	}
	if p := inside(path, roots); p != "" {
		return nil, path, &KeyProblem{Path: path, Reason: "the key lies inside the repository " + p + "; set AGENTREADY_HOME to a directory outside every repository"}
	}
	if !platform.Exists(path) {
		return nil, path, &KeyProblem{Path: path, Reason: "no evidence key yet; a person makes it with 'agentready evidence key'"}
	}
	if err := platform.CheckPrivate(path); err != nil {
		return nil, path, &KeyProblem{Path: path, Reason: err.Error()}
	}
	raw, err := platform.ReadFile(path, 4096)
	if err != nil {
		return nil, path, err
	}
	b, _ := pem.Decode(raw)
	if b == nil || b.Type != privateBlock || len(b.Bytes) != ed25519.SeedSize {
		return nil, path, &KeyProblem{Path: path, Reason: "the file is not an AgentReady Ed25519 private key"}
	}
	return ed25519.NewKeyFromSeed(b.Bytes), path, nil
}

// PublicPEM is the public key in the form 'evidence verify --key' reads.
func PublicPEM(pub ed25519.PublicKey) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: publicBlock, Bytes: pub})
}

// ParsePublic reads a public key written by PublicPEM; ok is false for anything else.
func ParsePublic(raw []byte) (ed25519.PublicKey, bool) {
	b, _ := pem.Decode(raw)
	if b == nil || b.Type != publicBlock || len(b.Bytes) != ed25519.PublicKeySize {
		return nil, false
	}
	return ed25519.PublicKey(b.Bytes), true
}

// KeyID names a public key: "ed25519:" and the first 16 hex digits of its SHA-256.
func KeyID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return "ed25519:" + hex.EncodeToString(h[:8])
}
