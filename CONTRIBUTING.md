# Contributing

AgentReady is built by AI agents under its own workflow: work happens on feature branches, every
acceptance criterion carries a passing test named after it, and merges go through independent review
and the owner's approval. For now there is no external contribution path — see the repository's
releases once they exist.

Development commands (from the repository root, identical on Windows, Linux and macOS):

```
go run ./tools/dev check    # gofmt, vet, lint, dependency and architecture rules
go run ./tools/dev test     # all tests with the race detector where available, coverage thresholds
go run ./tools/dev verify   # both — run this before asking for review
```
