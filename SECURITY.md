# Security policy

## Reporting a vulnerability

Please report security problems privately through GitHub's **Report a vulnerability** button on the repository's
Security tab, not in a public issue. Include the version (`agentready version`), your platform, and the steps to
reproduce. You will get an answer within seven days.

## What AgentReady protects, and what it does not

AgentReady makes the safe path the easy path for AI coding agents and detects what slips through; it is not a
sandbox. The limits are documented in [docs/limits.md](docs/limits.md). In short:

- It never stores secrets, and refuses commits that contain them.
- Human decisions are sealed with a key that lives outside every repository and can be made only at an interactive
  terminal without an agent marker.
- A person with shell access can always bypass git hooks; AgentReady records and reports such bypasses rather than
  pretending to prevent them.

## Supported versions

Only the latest release receives security fixes.
