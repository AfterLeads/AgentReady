package main

import (
	"errors"
	"fmt"
	"strings"
)

// fakeRunner is a scripted runner: each call returns the output and error recorded for its key,
// which is the program name followed by its first argument ("go test", "gofmt", "go env", …). An
// unscripted key fails the test loudly, so a step can never pass by accident.
type fakeRunner struct {
	paths   map[string]error            // LookPath results
	scripts map[string]scriptedResponse // keyed by "program" or "program first-arg"
}

type scriptedResponse struct {
	output string
	err    error
}

var errBoom = errors.New("boom")

func (f *fakeRunner) LookPath(file string) (string, error) { return "/bin/" + file, f.paths[file] }

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	key := name
	if len(args) > 0 {
		key = name + " " + args[0]
	}
	if r, ok := f.scripts[key]; ok {
		return r.output, r.err
	}
	return "", fmt.Errorf("unscripted call in test: %s %s", name, strings.Join(args, " "))
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{
		paths:   map[string]error{},
		scripts: map[string]scriptedResponse{},
	}
}

// set records a response only when the key has none, so a test can pre-script a failure and still
// use a green base.
func (f *fakeRunner) set(key, output string, err error) {
	if _, ok := f.scripts[key]; !ok {
		f.scripts[key] = scriptedResponse{output: output, err: err}
	}
}
