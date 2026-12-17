package cli

import (
	"path/filepath"
	"strconv"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
)

func runEvidenceKey(c *Ctx) (any, error) {
	replace := c.Bool("replace")
	e, err := human(c, func(e *engine.Engine) (string, error) { return e.EvidenceKeyCard(replace), nil })
	if err != nil {
		return nil, err
	}
	res, err := e.EvidenceKey(replace)
	if err != nil {
		return nil, err
	}
	if out := c.String("public"); out != "" {
		if !filepath.IsAbs(out) {
			out = filepath.Join(c.dir(), out)
		}
		if err := platform.WriteFile(out, []byte(res.Public), 0o644); err != nil {
			return nil, core.Internal(err)
		}
	}
	if res.Created {
		c.Printf("Made the evidence key %s at %s\n", res.Key, res.Path)
	} else {
		c.Printf("The evidence key %s is at %s\n", res.Key, res.Path)
	}
	c.Printf("%s", res.Public)
	return res, nil
}

func (c *Ctx) dir() string {
	if c.IO.Cwd != "" {
		return c.IO.Cwd
	}
	d, _ := platform.Getwd()
	return d
}

// EvidenceVerifyResult is the outcome of evidence verify.
type EvidenceVerifyResult struct {
	Commits []engine.EvidenceCheck `json:"commits"`
	Failed  int                    `json:"failed"`
}

func runEvidenceVerify(c *Ctx) (any, error) {
	rev := "HEAD"
	if len(c.Args) > 0 {
		rev = c.Args[0]
	}
	limit := c.Int("limit")
	if limit <= 0 {
		return nil, core.M("AR-E0003", "{flag}", "--limit", "{reason}", "the limit must be a positive number", "{cmd}", "evidence verify")
	}
	repo := gitx.Repo{Dir: c.dir()}
	var pub []byte
	if k := c.String("key"); k != "" {
		if !filepath.IsAbs(k) {
			k = filepath.Join(c.dir(), k)
		}
		raw, err := platform.ReadFile(k, 1<<16)
		if err != nil {
			return nil, core.M("AR-E0994", "{path}", k, "{why}", "the file cannot be read")
		}
		p, ok := approval.ParsePublic(raw)
		if !ok {
			return nil, core.M("AR-E0994", "{path}", k, "{why}", "the file is not an AgentReady Ed25519 public key")
		}
		pub = p
	}
	checks, err := engine.VerifyEvidence(repo, rev, limit, pub)
	if err != nil {
		return nil, err
	}
	res := &EvidenceVerifyResult{Commits: checks}
	for _, ch := range checks {
		line := "ok    " + gitx.ShortOid(ch.Commit) + "  " + ch.Feature
		if ch.Signed {
			line += "  signed " + ch.Key
		}
		if !ch.OK {
			res.Failed++
			line = "FAIL  " + gitx.ShortOid(ch.Commit) + "  " + ch.Problem
		}
		c.Printf("%s\n", line)
	}
	if len(checks) == 0 {
		c.Printf("No merge commit with evidence in the last %d commits of %s.\n", limit, rev)
	}
	if res.Failed > 0 {
		return nil, core.M("AR-E0993", "{n}", strconv.Itoa(res.Failed), "{total}", strconv.Itoa(len(checks))).With("commits", checks)
	}
	return res, nil
}
