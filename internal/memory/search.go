package memory

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Hit is a search result.
type Hit struct {
	Entry Entry   `json:"entry"`
	Score float64 `json:"score"`
}

// SearchFilter narrows a search.
type SearchFilter struct {
	Tags  []string // every tag must be present
	Confs []string // any of these classes
	Today string   // entries expired before this day are left out
	Limit int      // at most this many hits (0: 10)
}

var stopwords = map[string]bool{"a": true, "an": true, "the": true, "and": true, "or": true, "of": true, "to": true, "in": true,
	"on": true, "for": true, "is": true, "are": true, "be": true, "it": true, "with": true, "as": true, "at": true, "by": true,
	"this": true, "that": true, "we": true}

// Tokens splits text into lower-case words and identifiers, without stop words. A plain English plural is folded
// to its singular ("tokens" → "token"), so a query matches either form.
func Tokens(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	}) {
		w = strings.Trim(w, "-_")
		if w != "" && !stopwords[w] {
			if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.ContainsAny(w, "0123456789") {
				w = strings.TrimSuffix(w, "s")
			}
			out = append(out, w)
		}
	}
	return out
}

// Search ranks entries with BM25 (k1 = 1.2, b = 0.75) over the title (counted twice), the body and the tags.
// It reads the parsed entries only, so nothing is loaded into an agent's context but the hits.
func Search(es []Entry, query string, f SearchFilter) []Hit {
	q := Tokens(query)
	limit := f.Limit
	if limit <= 0 {
		limit = 10
	}
	type doc struct {
		e   Entry
		tf  map[string]int
		len int
	}
	var docs []doc
	total := 0
	for _, e := range es {
		if f.Today != "" && !Live(e, f.Today) {
			continue
		}
		if len(f.Confs) > 0 && !Valid(e.Conf, f.Confs) {
			continue
		}
		ok := true
		for _, t := range f.Tags {
			ok = ok && Valid(strings.ToLower(t), e.Tags)
		}
		if !ok {
			continue
		}
		words := append(append(Tokens(e.Title), Tokens(e.Title)...), Tokens(e.Body)...)
		for _, t := range e.Tags {
			words = append(words, Tokens(t)...)
		}
		words = append(words, strings.ToLower(e.ID))
		d := doc{e: e, tf: map[string]int{}, len: len(words)}
		for _, w := range words {
			d.tf[w]++
		}
		docs = append(docs, d)
		total += d.len
	}
	if len(docs) == 0 {
		return []Hit{}
	}
	avg := float64(total) / float64(len(docs))
	df := map[string]int{}
	for _, d := range docs {
		for w := range d.tf {
			df[w]++
		}
	}
	const k1, b = 1.2, 0.75
	n := float64(len(docs))
	hits := []Hit{}
	for _, d := range docs {
		score := 0.0
		for _, w := range q {
			tf := float64(d.tf[w])
			if tf == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[w])+0.5)/(float64(df[w])+0.5))
			score += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*float64(d.len)/avg))
		}
		if score > 0 {
			hits = append(hits, Hit{Entry: d.e, Score: math.Round(score*1000) / 1000})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Entry.ID < hits[j].Entry.ID
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
