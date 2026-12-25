package core

// Settings page messages: the local page of 'agentready ui', its saves and the person's confirmations.
func init() {
	register(map[string]Msg{
		"AR-E1201": {CatHuman, "this change loosens protection: {changes}", "a change that weakens a rule needs a person, who confirms it with the code shown in the terminal where 'agentready ui' runs", "type the code shown in that terminal; an agent cannot make this change"},
		"AR-E1202": {CatConflict, "config.yaml changed while the settings page was open", "someone or something saved the file after the page loaded it, so saving now would overwrite that change", "reload the page to see the file as it is now, then make your change again"},
		"AR-E1206": {CatConflict, "config.yaml changed before this could be saved", "someone or something edited the file after it was read, so saving would overwrite that change", "do it again: it starts from the file as it is now"},
		"AR-E1203": {CatEnv, "the settings page could not start: {reason}", "it listens only on 127.0.0.1, on a free port or the one passed with --port", "close the program using the port, or run 'agentready ui --port 0' to pick a free one"},
		"AR-E1204": {CatCancel, "the confirmation was not given", "{why}", "make the change again in the settings page and type the code shown in the terminal"},
		"AR-E1205": {CatUsage, "{what} is not a setting the page can change", "{why}", "reload the settings page and use the controls it shows"},
	})
}
