package mentions

import (
	"slices"
	"testing"
)

func TestExtract(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"@alice hello", []string{"alice"}},
		{"@alice @bob @alice", []string{"alice", "bob"}},
		{"email a@company.pl is not a mention", nil},
		{"(@carol) and @dave-x", []string{"carol", "dave-x"}},
		{"@a", nil},
		{"no mentions", nil},
	}
	for _, c := range cases {
		got := Extract(c.in)
		if !slices.Equal(got, c.want) {
			t.Errorf("Extract(%q) = %#v, want %#v", c.in, got, c.want)
		}
	}
}
