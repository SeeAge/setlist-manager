package editor

import (
	"testing"

	"github.com/SeeAge/setlist-manager/internal/recording"
)

func TestRecordingFor(t *testing.T) {
	original := Recording{MediaID: 1, Kind: recording.Original, Path: "Angels.mp3", Linked: true}
	lower := Recording{MediaID: 2, Kind: recording.Transposed, Label: "-1HT", Linked: true}
	karaoke := Recording{MediaID: 3, Kind: recording.Karaoke, Path: "Angels (Karaoke) -2HT.mp3", Linked: true}
	live := Recording{MediaID: 4, Kind: recording.Live, Path: "Angels (Probe).mp3", Linked: true}
	gone := Recording{MediaID: 5, Kind: recording.Transposed, Label: "+2HT"}
	def := func(r Recording) Recording { r.Default = true; return r }
	pitches := func(list ...string) (casts []Cast) {
		for i, p := range list {
			casts = append(casts, Cast{ID: int64(i + 1), Mode: "all", Pitch: p})
		}
		return casts
	}
	for name, x := range map[string]struct {
		casts   []Cast // the first one sings
		recs    []Recording
		want    int64 // 0 = default
		missing bool
	}{
		"transposed":                     {pitches("-1HT"), []Recording{def(original), lower}, 2, false},
		"default fits":                   {pitches("-1HT"), []Recording{original, def(lower)}, 0, false},
		"capo sounds as the original":    {pitches("Capo 1"), []Recording{original, def(lower)}, 1, false},
		"no pitch, but the others have":  {pitches("", "-1HT"), []Recording{original, def(lower)}, 1, false},
		"no pitch at all":                {pitches("", ""), []Recording{original, def(lower)}, 0, false},
		"unreadable pitch":               {pitches("?", "-1HT"), []Recording{original, def(lower)}, 0, false},
		"no recording at the pitch":      {pitches("-3HT"), []Recording{def(original), lower}, 0, true},
		"file gone":                      {pitches("+2HT"), []Recording{def(original), gone}, 0, true},
		"karaoke is no substitute":       {pitches("-2HT"), []Recording{def(original), karaoke}, 0, true},
		"default at unknown pitch stays": {pitches("-1HT"), []Recording{lower, def(live)}, 0, false},
		"default gone, another one fits": {pitches("-1HT"), []Recording{lower, def(gone)}, 2, false},
		"default gone, only a wrong one": {pitches("-3HT"), []Recording{lower, def(gone)}, 0, false},
	} {
		a := &Arrangement{Casts: x.casts, Recordings: x.recs}
		r, missing := a.RecordingFor(&a.Casts[0])
		var got int64
		if r != nil {
			got = r.MediaID
		}
		if got != x.want || missing != x.missing {
			t.Errorf("%s: got %d, missing %v", name, got, missing)
		}
	}
	a := &Arrangement{Casts: pitches("-1HT"), Recordings: []Recording{def(original), lower}}
	if r, _ := a.RecordingFor(nil); r != nil {
		t.Errorf("no singer present: %+v", r)
	}

	// The same song twice with different singers: every row plays its own pitch.
	a = &Arrangement{ID: 9, Title: "Angels", Kind: "song", AudioID: 1, Casts: pitches("Capo 1", "-1HT", "+4HT"), Recordings: []Recording{def(original), lower}}
	var entries []Entry
	for i := range a.Casts {
		entries = append(entries, Entry{ArrangementID: 9, CastID: &a.Casts[i].ID})
	}
	sl := &Setlist{Sections: []Section{{Kind: "set", Name: "Set 1", Entries: entries}}}
	var urls []string
	for _, e := range StageSetlist(sl, &Repertoire{Arrangements: []Arrangement{*a}}) {
		if e.Audio != nil {
			urls = append(urls, e.Audio.URL)
			if e.PitchMissing != (e.Tune == "+4HT") {
				t.Errorf("%s: pitchMissing %v", e.Tune, e.PitchMissing)
			}
		}
	}
	if len(urls) != 3 || urls[0] != "/api/media/1?v=" || urls[1] != "/api/media/2?v=" || urls[2] != "/api/media/1?v=" {
		t.Errorf("recordings: %v", urls)
	}
}
