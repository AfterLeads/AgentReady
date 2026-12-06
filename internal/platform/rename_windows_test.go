//go:build windows

package platform

import (
	"errors"
	"os"
	"testing"
)

func TestIsSharingViolation(t *testing.T) {
	shared := errors.New("The process cannot access the file because it is being used by another process.")
	locked := errors.New("rename a b: A sharing violation occurred.")
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain sharing violation", locked, true},
		{"plain open handle", shared, true},
		{"wrapped by the rename", &os.LinkError{Op: "rename", Err: shared}, true},
		{"another error", errors.New("permission denied"), false},
	}
	for _, c := range cases {
		if got := isSharingViolation(c.err); got != c.want {
			t.Errorf("%s: isSharingViolation = %t, want %t", c.name, got, c.want)
		}
	}
}
