package main

import (
	"reflect"
	"testing"
)

func TestParseWorkspaceList(t *testing.T) {
	tests := []struct {
		name   string
		single string
		multi  string
		want   []string
	}{
		{
			name:   "defaults when both empty",
			single: "",
			multi:  "",
			want:   []string{"default"},
		},
		{
			name:   "falls back to single workspace",
			single: "ws_primary",
			multi:  "",
			want:   []string{"ws_primary"},
		},
		{
			name:   "falls back to single when multi is only commas and spaces",
			single: "ws_fallback",
			multi:  " , , ",
			want:   []string{"ws_fallback"},
		},
		{
			name:   "parses trims and deduplicates multi preserving order",
			single: "default",
			multi:  " ws_a , ws_b, , ws_a ,ws_c ",
			want:   []string{"ws_a", "ws_b", "ws_c"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseWorkspaceList(tc.single, tc.multi)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseWorkspaceList(%q, %q) = %v, want %v", tc.single, tc.multi, got, tc.want)
			}
		})
	}
}
