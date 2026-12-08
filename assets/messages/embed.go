// Package messages is the data package of the folder assets/messages (02 §3): it embeds the
// message catalog of the engine and does nothing else.
package messages

import _ "embed"

// Catalog is the message catalog — catalog.yaml of this folder (02 §9): every refusal of the
// engine with its three parts.
//
//go:embed catalog.yaml
var Catalog string
