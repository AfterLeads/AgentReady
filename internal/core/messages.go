package core

import (
	"sort"
	"strings"
)

// Msg is one entry of the message catalog. Texts may contain {name} placeholders filled by M.
type Msg struct {
	Category Category
	What     string
	Why      string
	Do       string
}

// M builds the error of a catalog entry. kv holds placeholder names and values in pairs.
// An unknown code is itself an internal error, so that a missing catalog entry never goes unnoticed.
func M(code string, kv ...string) *Error {
	m, ok := catalog[code]
	if !ok {
		return &Error{Code: "AR-E9998", Category: CatInternal, What: "unknown message code " + code,
			Why: "the message catalog has no entry for this code", Do: "report this as a bug", Details: map[string]any{"code": code}}
	}
	r := strings.NewReplacer(kv...)
	e := &Error{Code: code, Category: m.Category, What: r.Replace(m.What), Why: r.Replace(m.Why), Do: r.Replace(m.Do)}
	if len(kv) > 1 {
		e.Details = map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			e.Details[strings.Trim(kv[i], "{}")] = kv[i+1]
		}
	}
	return e
}

// Catalog returns a copy of the message catalog, for documentation and lint.
func Catalog() map[string]Msg {
	out := make(map[string]Msg, len(catalog))
	for k, v := range catalog {
		out[k] = v
	}
	return out
}

// CatalogCodes returns the catalog codes in order.
func CatalogCodes() []string {
	out := make([]string, 0, len(catalog))
	for k := range catalog {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// register adds entries; called from the catalog files' init functions so that each area keeps its own table.
func register(entries map[string]Msg) {
	for k, v := range entries {
		if _, dup := catalog[k]; dup {
			panic("duplicate message code " + k) // invariant: proven by the catalog test at build time
		}
		catalog[k] = v
	}
}

var catalog = map[string]Msg{}
