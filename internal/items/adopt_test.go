package items

import "testing"

func TestParseSourceTables(t *testing.T) {
	doc := ParseSource("prd.md", []byte(`# PRD
| Key | Name | Description | MoSCoW |
|---|---|---|---|
| US-1 | Login | The user signs in with a passkey | Must have |
| US-2 | Logout | The user signs out \| everywhere | S |

| Parent | ID | Check |
|---|---|---|
| US-1 | T-1 | A passkey prompt appears |
| See AR-REQ-0001 | AR-AC-0001 | own identifiers are ignored |
`), SourceIDPattern, func(id string) bool { return id[:3] == "AR-" })
	if len(doc.Rows) != 3 {
		t.Fatalf("rows = %+v", doc.Rows)
	}
	r := doc.Rows[1]
	if r.ID != "US-2" || r.Title != "Logout" || r.Text != "The user signs out | everywhere" || AdoptPriority(r.Priority) != "should" || r.Line != 5 {
		t.Errorf("requirement row = %+v", r)
	}
	c := doc.Rows[2]
	if c.Kind != "criterion" || c.ID != "T-1" || c.Parent != "US-1" || c.Text != "A passkey prompt appears" {
		t.Errorf("criterion row = %+v", c)
	}
	if len(doc.IDs) != 3 {
		t.Errorf("ids = %+v, want US-1, US-2 and T-1", doc.IDs)
	}
}
