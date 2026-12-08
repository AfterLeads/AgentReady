// Package cli is layer 5 (02 §3): the command line of the engine — the command tree, the global
// flags, the JSON envelope, the help and the three-part refusal (04 §1). One dispatcher serves
// every command: a command is described once, and gets the rest from the description.
//
// A command works on the vault of a project (Context.open) and takes the vault lock only inside
// the critical section of the package that owns its events. It hands over what it produced through
// Context.Output, and a command that changed the vault says so (Context.Changed): the vault's own
// repository gets exactly one commit for the change before the answer leaves the command
// (AR-REQ-0114).
package cli
