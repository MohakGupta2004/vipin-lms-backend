package handlers

import "testing"

func TestSyncBatchesOn(t *testing.T) {
	on := true
	off := false
	tests := []struct {
		name string
		val  *bool
		want bool
	}{
		{"missing defaults on", nil, true},
		{"true stays on", &on, true},
		{"false turns off", &off, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := syncBatchesOn(tc.val); got != tc.want {
				t.Errorf("syncBatchesOn() = %v, want %v", got, tc.want)
			}
		})
	}
}
