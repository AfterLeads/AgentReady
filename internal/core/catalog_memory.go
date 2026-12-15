package core

// Universal memory.
func init() {
	register(map[string]Msg{
		"AR-E0610": {CatUsage, "{file} cannot hold memory entries", "{why}", "name a standard file such as CONVENTIONS.md, or components/<name>.md"},
		"AR-E0611": {CatBlocked, "the entry is {n} characters; the limit is {max}", "memory stays short so that agents read it whole (memory.budgets.entry_chars)",
			"keep the essential fact in the entry and link the detail: a decision record, a component file or a document"},
		"AR-E0612": {CatBlocked, "the entry contains what looks like a secret (rule {rule})", "secrets are never stored in memory; the vault travels with the project",
			"remove the value and name where it is kept instead, for example the secret manager's key"},
		"AR-E0613": {CatBlocked, "memory has {n} problems", "the problems are listed above with their file and line",
			"fix each entry (format, provenance, confidence) and list every file in memory/INDEX.md"},
		"AR-E0614": {CatUsage, "the tag {tag} is not in the memory vocabulary", "the vocabulary is the tags: list of memory/INDEX.md: {tags}",
			"use a known tag, or add the new one to the tags: list in memory/INDEX.md first"},
		"AR-E0617": {CatBlocked, "the vault change was not committed: {n} possible secrets ({findings})", "secrets are never committed to the vault, which travels with the project; the value itself is never shown",
			"remove the value from each place named, or mark a test value with 'agentready:allow-secret <rule>' on its line, or have a human add {path, rule, hash} to kit/overrides/secrets-allow.yaml; the next command commits the change"},
		"AR-E0618": {CatBlocked, "{n} possible secrets in the {scope}", "the findings are listed above with their rule and place; the value itself is never shown",
			"remove each value (and rotate it if it was ever shared), mark a test value with 'agentready:allow-secret <rule>', or have a human add {path, rule, hash} to kit/overrides/secrets-allow.yaml"},
		"AR-E0616": {CatConflict, "{note} is already {how}", "a note is triaged once", "list the open notes with 'agentready memory candidates'"},
	})
}
