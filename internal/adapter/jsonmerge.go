package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// ModeJSON marks a JSON settings file shared with the user: the adapter merges its fragment key by key and takes out
// only what it added (.claude/settings.local.json).
const ModeJSON = "json"

// node is a JSON value that keeps the order of object keys, so a merged file reads like the user's own.
type node struct {
	obj  []member        // an object, in key order
	arr  []*node         // an array
	raw  json.RawMessage // a scalar
	kind byte            // 'o', 'a' or 's'
}

type member struct {
	key string
	val *node
}

func parseNode(dec *json.Decoder) (*node, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			n := &node{kind: 'o'}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := parseNode(dec)
				if err != nil {
					return nil, err
				}
				n.set(k, v)
			}
			_, err := dec.Token()
			return n, err
		case '[':
			n := &node{kind: 'a', arr: []*node{}}
			for dec.More() {
				v, err := parseNode(dec)
				if err != nil {
					return nil, err
				}
				n.arr = append(n.arr, v)
			}
			_, err := dec.Token()
			return n, err
		}
		return nil, fmt.Errorf("unexpected %v", t)
	default:
		return &node{kind: 's', raw: plainJSON(t)}, nil
	}
}

// parseJSON reads a JSON object; empty input is an empty object.
func parseJSON(b []byte) (*node, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return &node{kind: 'o'}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	n, err := parseNode(dec)
	if err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("not valid JSON: content after the top-level value")
	}
	if n.kind != 'o' {
		return nil, fmt.Errorf("not a JSON object")
	}
	return n, nil
}

func (n *node) get(k string) *node {
	for _, m := range n.obj {
		if m.key == k {
			return m.val
		}
	}
	return nil
}

func (n *node) set(k string, v *node) {
	for i, m := range n.obj {
		if m.key == k {
			n.obj[i].val = v
			return
		}
	}
	n.obj = append(n.obj, member{k, v})
}

// del takes a key out and answers the place it had, -1 when it was not there.
func (n *node) del(k string) int {
	for i, m := range n.obj {
		if m.key == k {
			n.obj = append(n.obj[:i], n.obj[i+1:]...)
			return i
		}
	}
	return -1
}

func (n *node) empty() bool {
	return (n.kind == 'o' && len(n.obj) == 0) || (n.kind == 'a' && len(n.arr) == 0)
}

func (n *node) write(b *strings.Builder, indent string) {
	switch n.kind {
	case 'o':
		if len(n.obj) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, m := range n.obj {
			b.WriteString(indent + "  " + string(plainJSON(m.key)) + ": ")
			m.val.write(b, indent+"  ")
			if i < len(n.obj)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "}")
	case 'a':
		if len(n.arr) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, v := range n.arr {
			b.WriteString(indent + "  ")
			v.write(b, indent+"  ")
			if i < len(n.arr)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	default:
		var c bytes.Buffer
		if json.Compact(&c, n.raw) == nil {
			b.Write(c.Bytes())
		} else {
			b.Write(n.raw)
		}
	}
}

func (n *node) bytes() []byte {
	var b strings.Builder
	n.write(&b, "")
	b.WriteString("\n")
	return []byte(b.String())
}

// canonical is a node's value with sorted keys, for comparing values.
func (n *node) canonical() string {
	var v any
	dec := json.NewDecoder(bytes.NewReader(n.bytes()))
	dec.UseNumber()
	_ = dec.Decode(&v)
	return string(plainJSON(v))
}

// canonicals are the values of a list, for comparing it with another one.
func canonicals(list []*node) []string {
	out := make([]string, len(list))
	for i, n := range list {
		out[i] = n.canonical()
	}
	return out
}

// plainJSON writes a value as it reads: "&&" and "<" stay what they are.
func plainJSON(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

func equal(a, b *node) bool { return a.canonical() == b.canonical() }

// Notes that merge leaves among the paths it created, for what it replaced instead of made: a key path, one of these
// marks and what was there.
const (
	markWord = "#word" // the object at this path was a single word before
	markWas  = "#was=" // <place>:<value>: the value at this path was this one, at this place among its neighbours
	markHad  = "#had=" // <n>:<value>: the list at this path held this element n times before
)

// inPermissions reports a path among OpenCode 1.x's patterns, where the last match wins.
func inPermissions(p string) bool { return p == "/permission" || strings.HasPrefix(p, "/permission/") }

// merge adds frag into dst: objects key by key, array elements that are not there yet, other values replaced. created
// collects the paths of the keys merge made and notes of what it replaced, so that removal can take out exactly what
// was added and put the rest back.
func merge(dst, frag *node, at string, created *[]string) {
	was := func(p, key string, v *node) {
		*created = append(*created, p+markWas+strconv.Itoa(dst.del(key))+":"+v.canonical())
	}
	for _, m := range frag.obj {
		p := at + "/" + m.key
		cur := dst.get(m.key)
		switch {
		case cur == nil:
			*created = append(*created, p)
			dst.set(m.key, clone(m.val))
		case cur.kind == 'o' && m.val.kind == 'o':
			merge(cur, m.val, p, created)
		case cur.kind == 'a' && m.val.kind == 'a':
			had := canonicals(cur.arr)
			for _, e := range m.val.arr {
				c, n, last := e.canonical(), 0, -1
				for i, h := range had {
					if h == c {
						n, last = n+1, i
					}
				}
				if n > 0 {
					*created = append(*created, p+markHad+strconv.Itoa(n)+":"+c)
				}
				// In OpenCode's list the last match wins, so one of ours that stands before a rule of the user's is there twice.
				if n == 0 || p == "/permissions" && last < len(had)-1 {
					cur.arr = append(cur.arr, clone(e))
				}
			}
		case m.val.kind == 'o' && inPermissions(p):
			// OpenCode 1.x: a single word stands for every pattern, so it stays as the first rule, in front of ours.
			all := &node{kind: 'o'}
			all.set("*", cur)
			dst.set(m.key, all)
			*created = append(*created, p+markWord)
			merge(all, m.val, p, created)
		case inPermissions(p): // the same pattern in the user's file: ours stands last, where it counts
			was(p, m.key, cur)
			dst.set(m.key, clone(m.val))
		case !equal(cur, m.val):
			was(p, m.key, cur)
			dst.set(m.key, clone(m.val))
		}
	}
}

// unmerge takes frag out of dst: array elements equal to the fragment's, and values still equal to the fragment's that
// merge made or put in place of the user's (a value the user already had stays). It never removes a value the user
// changed since.
func unmerge(dst, frag *node, at string, created []string) {
	for _, m := range frag.obj {
		p := at + "/" + m.key
		cur := dst.get(m.key)
		replaced := noted(p+markWas, created)
		switch {
		case cur == nil:
		case cur.kind == 'o' && m.val.kind == 'o':
			unmerge(cur, m.val, p, created)
			if replaced && cur.empty() {
				dst.del(m.key)
			}
		case cur.kind == 'a' && m.val.kind == 'a':
			ours, keep := map[string]bool{}, map[string]int{} // keep: how many of an element are the user's own
			for _, c := range canonicals(m.val.arr) {
				ours[c] = true
			}
			for _, c := range created {
				if at, had, ok := strings.Cut(c, markHad); ok && at == p {
					n, value, _ := strings.Cut(had, ":")
					keep[value], _ = strconv.Atoi(n)
				}
			}
			kept := cur.arr[:0]
			for _, e := range cur.arr {
				if c := e.canonical(); ours[c] {
					if keep[c]--; keep[c] < 0 {
						continue
					}
				}
				kept = append(kept, e)
			}
			cur.arr = kept
			if replaced && cur.empty() {
				dst.del(m.key)
			}
		case (replaced || madeBy(p, created)) && equal(cur, m.val):
			dst.del(m.key)
		}
	}
}

// noted reports whether a note begins with a text.
func noted(begin string, created []string) bool {
	for _, c := range created {
		if strings.HasPrefix(c, begin) {
			return true
		}
	}
	return false
}

// putBack restores what merge replaced for frag, the last one first, and returns the paths that are no notes. A value
// the user has set since stays, and so does a file in which the place is gone.
func putBack(root, frag *node, created []string) []string {
	paths := []string{}
	for _, c := range created {
		if !strings.Contains(c, markWord) && !strings.Contains(c, markWas) && !strings.Contains(c, markHad) {
			paths = append(paths, c)
		}
	}
	made := map[string]bool{}
	for _, p := range paths {
		made[p] = true
	}
	for i := len(created) - 1; i >= 0; i-- {
		if p, was, ok := strings.Cut(created[i], markWas); ok {
			at, value, _ := strings.Cut(was, ":")
			n, err := strconv.Atoi(at)
			dec := json.NewDecoder(strings.NewReader(value))
			dec.UseNumber()
			v, perr := parseNode(dec)
			parent, key := above(root, frag, p)
			if err != nil || perr != nil || parent == nil || parent.get(key) != nil {
				continue
			}
			n = max(0, min(n, len(parent.obj)))
			parent.obj = append(parent.obj[:n], append([]member{{key, v}}, parent.obj[n:]...)...)
		} else if p, ok := strings.CutSuffix(created[i], markWord); ok {
			parent, key := above(root, frag, p)
			if parent == nil {
				continue
			}
			v := parent.get(key)
			if v == nil || v.kind != 'o' {
				continue
			}
			var rest []member // what is left beside the containers that merge made and that are empty now
			for _, m := range v.obj {
				if !m.val.empty() || !made[p+"/"+m.key] {
					rest = append(rest, m)
				}
			}
			if len(rest) == 1 && rest[0].key == "*" && rest[0].val.kind == 's' {
				parent.set(key, rest[0].val)
			}
		}
	}
	return paths
}

// above is the object in root that holds the key a path of frag ends in, and that key; nil when the way there is gone.
// Keys may hold a slash themselves, so the fragment, which the path was made from, says where each one ends.
func above(root, frag *node, p string) (*node, string) {
	for _, m := range frag.obj {
		if p == "/"+m.key {
			return root, m.key
		}
		if rest, ok := strings.CutPrefix(p, "/"+m.key+"/"); ok && m.val.kind == 'o' {
			if next := root.get(m.key); next != nil && next.kind == 'o' {
				if parent, key := above(next, m.val, "/"+rest); parent != nil {
					return parent, key
				}
			}
		}
	}
	return nil, ""
}

// OpenCodeAlt is the second file OpenCode reads, over opencode.json.
const OpenCodeAlt = ".opencode/opencode.json"

// CarryOpenCodeWords puts the words that a user's opencode.json gives for all patterns of a tool in front of the
// fragment's rules for that tool, in place of any it carries already. OpenCode 1.x reads the fragment's file over
// opencode.json, where a list of patterns would replace such a word, and with it what the user asks for every other
// command. second is what the user's own second file says: a tool it names has its answer there, and needs none.
func CarryOpenCodeWords(user, second, frag []byte) []byte {
	f, err := parseJSON(frag)
	if err != nil || f.get("permission") == nil {
		return frag
	}
	to := f.get("permission")
	to.del("*") // no rule of ours is for every pattern
	for _, m := range to.obj {
		m.val.del("*")
	}
	u, err := parseJSON(user)
	if err != nil || u.get("permission") == nil {
		return f.bytes()
	}
	from, own := u.get("permission"), &node{kind: 'o'}
	if s, err := parseJSON(second); err == nil && s.get("permission") != nil {
		if own = s.get("permission"); own.kind != 'o' || from.kind == 's' {
			return f.bytes()
		}
	}
	first := func(n *node, word *node) { n.obj = append([]member{{"*", clone(word)}}, n.obj...) }
	if from.kind == 's' {
		first(to, from)
		return f.bytes()
	}
	for _, m := range from.obj {
		if n := to.get(m.key); n != nil && n.kind == 'o' && m.val.kind == 's' && own.get(m.key) == nil {
			first(n, m.val)
		}
	}
	return f.bytes()
}

// OpenCodeWordsMoved reports whether the words that frag, written into OpenCode's second file, carries from the user's
// opencode.json are no longer the ones there.
func OpenCodeWordsMoved(user, second, frag []byte, created []string) bool {
	own, _, err := RemoveJSON(second, frag, created)
	if err != nil {
		return false
	}
	a, err := parseJSON(frag)
	b, berr := parseJSON(CarryOpenCodeWords(user, own, frag))
	return err == nil && berr == nil && !equal(a, b)
}

// madeBy reports whether a key path, or a key above it, was created by the adapter.
func madeBy(p string, created []string) bool {
	for _, c := range created {
		if p == c || strings.HasPrefix(p, c+"/") {
			return true
		}
	}
	return false
}

// pruneCreated removes the containers merge created that are empty now, deepest first.
func pruneCreated(root *node, created []string) {
	paths := append([]string{}, created...)
	sort.Slice(paths, func(i, j int) bool { return strings.Count(paths[i], "/") > strings.Count(paths[j], "/") })
	for _, p := range paths {
		parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
		parent := root
		for _, k := range parts[:len(parts)-1] {
			if parent = parent.get(k); parent == nil || parent.kind != 'o' {
				break
			}
		}
		if parent == nil || parent.kind != 'o' {
			continue
		}
		if v := parent.get(parts[len(parts)-1]); v != nil {
			pruneEmpty(v)
			if v.empty() {
				parent.del(parts[len(parts)-1])
			}
		}
	}
}

// pruneEmpty removes the empty objects and arrays inside a container the adapter created.
func pruneEmpty(n *node) {
	if n.kind != 'o' {
		return
	}
	kept := n.obj[:0]
	for _, m := range n.obj {
		pruneEmpty(m.val)
		if !m.val.empty() {
			kept = append(kept, m)
		}
	}
	n.obj = kept
}

func clone(n *node) *node {
	c := &node{kind: n.kind, raw: n.raw}
	if n.kind == 'a' {
		c.arr = []*node{}
	}
	for _, m := range n.obj {
		c.obj = append(c.obj, member{m.key, clone(m.val)})
	}
	for _, e := range n.arr {
		c.arr = append(c.arr, clone(e))
	}
	return c
}

// containsFrag reports whether every part of frag is in n.
func containsFrag(n, frag *node) bool {
	for _, m := range frag.obj {
		cur := n.get(m.key)
		switch {
		case cur == nil:
			return false
		case cur.kind == 'o' && m.val.kind == 'o':
			if !containsFrag(cur, m.val) {
				return false
			}
		case cur.kind == 'a' && m.val.kind == 'a':
			have := map[string]bool{}
			for _, c := range canonicals(cur.arr) {
				have[c] = true
			}
			for _, c := range canonicals(m.val.arr) {
				if !have[c] {
					return false
				}
			}
		default:
			if !equal(cur, m.val) {
				return false
			}
		}
	}
	return true
}

// MergeJSON puts the fragment new into a JSON settings file, first taking out old (the fragment written before,
// or nil). Keys of the user's are kept in their order. created lists the keys this adapter made, the earlier ones
// included, as recorded for RemoveJSON.
func MergeJSON(cur, old, new []byte, created []string) (out []byte, made []string, err error) {
	root, err := parseJSON(cur)
	if err != nil {
		return nil, nil, err
	}
	if len(old) > 0 {
		of, err := parseJSON(old)
		if err != nil {
			return nil, nil, err
		}
		unmerge(root, of, "", created)
		created = putBack(root, of, created)
	}
	nf, err := parseJSON(new)
	if err != nil {
		return nil, nil, err
	}
	made = append([]string{}, created...)
	var fresh []string
	merge(root, nf, "", &fresh)
	for _, p := range fresh {
		if !containsStr(made, p) {
			made = append(made, p)
		}
	}
	pruneCreated(root, made)
	return root.bytes(), made, nil
}

// RemoveJSON takes the fragment out of a JSON settings file and the keys the adapter created with it. empty is true
// when nothing is left.
func RemoveJSON(cur, frag []byte, created []string) (out []byte, empty bool, err error) {
	root, err := parseJSON(cur)
	if err != nil {
		return nil, false, err
	}
	f, err := parseJSON(frag)
	if err != nil {
		return nil, false, err
	}
	unmerge(root, f, "", created)
	created = putBack(root, f, created)
	pruneCreated(root, created)
	return root.bytes(), root.empty(), nil
}

// HasJSON reports whether a JSON settings file holds every part of the fragment.
func HasJSON(cur, frag []byte) bool {
	root, err := parseJSON(cur)
	if err != nil {
		return false
	}
	f, err := parseJSON(frag)
	return err == nil && containsFrag(root, f)
}

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
