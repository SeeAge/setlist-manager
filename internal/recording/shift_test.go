package recording

import "testing"

func TestShift(t *testing.T) {
	type result struct {
		n  int
		ok bool
	}
	for pitch, want := range map[string]result{
		"-1HT": {-1, true}, "−2 HT": {-2, true}, "+3HT": {3, true}, "-1HT Capo 1": {-1, true},
		"Capo 1": {0, true}, "0HT": {0, true}, "": {}, "?": {}, "low": {},
	} {
		if n, ok := CastShift(pitch); (result{n, ok}) != want {
			t.Errorf("CastShift(%q) = %d, %v", pitch, n, ok)
		}
	}
	for _, x := range []struct {
		kind, label, file string
		want              result
	}{
		{Original, "", "Angels - Robbie Williams.mp3", result{0, true}},
		{Transposed, "-1HT", "app:/x.mp3", result{-1, true}},
		{Transposed, "", "Repertoire/Angels - Robbie Williams -1HT.mp3", result{-1, true}},
		{Transposed, "lower", "Angels.mp3", result{}},
		{Karaoke, "Zoom +2HT", "Angels.mp3", result{2, true}},
		{Live, "", "Angels.mp3", result{}},
	} {
		if n, ok := FileShift(x.kind, x.label, x.file); (result{n, ok}) != x.want {
			t.Errorf("FileShift(%q, %q, %q) = %d, %v", x.kind, x.label, x.file, n, ok)
		}
	}
}
