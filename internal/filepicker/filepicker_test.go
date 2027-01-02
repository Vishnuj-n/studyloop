package filepicker

import (
	"errors"
	"testing"
)

func TestIsDialogCancelled(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil error", err: nil, want: false},
		{name: "british spelling", err: errors.New("cancelled by user"), want: true},
		{name: "american spelling", err: errors.New("canceled by user"), want: true},
		{name: "mixed case wrapped", err: errors.New("dialog failed: Cancelled By User"), want: true},
		{name: "unrelated error", err: errors.New("permission denied"), want: false},
		{name: "empty error message", err: errors.New(""), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsDialogCancelled(tc.err); got != tc.want {
				t.Fatalf("IsDialogCancelled(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
