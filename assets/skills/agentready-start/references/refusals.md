# Refusals and the right reaction

Every refusal prints `What:`, `Why:` and `Do:` lines and a code such as `AR-E0702`. Do what the `Do:` line says;
never look for a way around it. The exit code tells the kind of refusal:

| Exit | Kind | Reaction |
|---|---|---|
| 1 | blocked by a rule or a check | fix what it names (a failing gate, a missing test, a secret, scope) and run the command again |
| 2 | wrong usage | correct the command line; `agentready help <command>` shows the flags and examples |
| 3 | invalid content | correct the named file and line; `agentready lint` lists every problem |
| 4 | environment | tell the user what is missing (a tool, a version, a setting) and stop |
| 5 | needs a human | relay the message or card to the user exactly and stop |
| 7 | conflict | something changed meanwhile (a lease, a head, a revision): run `agentready status` and follow it |
| 9 | not found | check the identifier with `agentready status` or `agentready next` |
| 10 | internal error | stop and give the user the message; do not retry blindly |

Every code with its text is listed in the AgentReady reference documentation (`docs/reference/messages.md`).
