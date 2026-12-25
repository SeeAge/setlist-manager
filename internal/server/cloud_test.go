package server

import "testing"

func TestWithin(t *testing.T) {
	for _, c := range []struct {
		p, dir string
		want   bool
	}{{"Music/A", "Music", true}, {"Music", "Music", true}, {"Music", "Music/A", false}, {"Music 2", "Music", false}} {
		if got := within(c.p, c.dir); got != c.want {
			t.Errorf("%q in %q: %v", c.p, c.dir, got)
		}
	}
}
