# AgentReady

AgentReady is a tool-agnostic, specification-driven operating framework for AI coding agents: a single static Go binary (`agentready`) that owns all execution state — plans, tasks, evidence, reviews, approvals and universal memory — in a private per-project vault (`.agentready/`), and enforces that work is done, independently reviewed and human-approved before it can be merged. The project builds itself under its own rules: AI agents implement, an independent reviewer verifies, and the owner approves every merge in their own terminal.
