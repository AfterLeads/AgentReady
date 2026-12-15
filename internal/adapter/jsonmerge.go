package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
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
		b, err := json.Marshal(t)
		if err != nil {
			return nil, err
		}
		return &node{kind: 's', raw: b}, nil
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

func (n *node) del(k string) {
	for i, m := range n.obj {
		if m.key == k {
			n.obj = append(n.obj[:i], n.obj[i+1:]...)
			return
		}
	}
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
			k, _ := json.Marshal(m.key)
			b.WriteString(indent + "  " + string(k) + ": ")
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
	_ = json.Unmarshal(n.bytes(), &v)
	b, _ := json.Marshal(v)
	return string(b)
}

func equal(a, b *node) bool { return a.canonical() == b.canonical() }

// merge adds frag into dst: objects key by key, array elements that are not there yet, scalars replaced. created
// collects the paths of the keys merge made, so that removal can take out exactly those containers.
func merge(dst, frag *node, at string, created *[]string) {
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
			for _, e := range m.val.arr {
				if !containsNode(cur.arr, e) {
					cur.arr = append(cur.arr, clone(e))
				}
			}
		default:
			dst.set(m.key, clone(m.val))
		}
	}
}

// unmerge takes frag out of dst: array elements equal to the fragment's, and scalars still equal to the fragment's
// inside keys merge created (a scalar the user already had with the same value stays). It never removes a value
// the user changed.
func unmerge(dst, frag *node, at string, created []string) {
	for _, m := range frag.obj {
		p := at + "/" + m.key
		cur := dst.get(m.key)
		switch {
		case cur == nil:
		case cur.kind == 'o' && m.val.kind == 'o':
			unmerge(cur, m.val, p, created)
		case cur.kind == 'a' && m.val.kind == 'a':
			kept := cur.arr[:0]
			for _, e := range cur.arr {
				if !containsNode(m.val.arr, e) {
					kept = append(kept, e)
				}
			}
			cur.arr = kept
		case equal(cur, m.val) && madeBy(p, created):
			dst.del(m.key)
		}
	}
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

func containsNode(list []*node, v *node) bool {
	for _, e := range list {
		if equal(e, v) {
			return true
		}
	}
	return false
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
			for _, e := range m.val.arr {
				if !containsNode(cur.arr, e) {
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
