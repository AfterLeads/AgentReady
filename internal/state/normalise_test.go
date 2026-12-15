package state

import (
	"reflect"
	"testing"
)

// Every map of a snapshot decoded from an older or partial file must be usable after Normalise; a map field added
// to Snapshot without a line in Normalise fails here.
func TestNormaliseFillsEveryMap(t *testing.T) {
	var s Snapshot
	s.Normalise()
	v := reflect.ValueOf(s)
	for i := range v.NumField() {
		if f := v.Field(i); f.Kind() == reflect.Map && f.IsNil() {
			t.Errorf("Normalise leaves %s nil", v.Type().Field(i).Name)
		}
	}
	keep := New()
	keep.Tasks["AR-TASK-0001"] = &Task{}
	keep.Normalise()
	if len(keep.Tasks) != 1 {
		t.Fatal("Normalise replaced a filled map")
	}
	if errMismatch.Error() == "" {
		t.Fatal("the mismatch error has a message")
	}
}
