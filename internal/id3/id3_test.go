package id3

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

const audio = "\xff\xfbaudio\x00\x00"

func read(t *testing.T, file []byte) Tags {
	t.Helper()
	tags, err := Read(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	return tags
}

func replace(t *testing.T, file []byte, tags Tags) []byte {
	t.Helper()
	r, size, err := Replace(bytes.NewReader(file), int64(len(file)), tags)
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil || int64(len(out)) != size {
		t.Fatalf("size %d, announced %d, %v", len(out), size, err)
	}
	return out
}

func v2(version, flags byte, body string) []byte {
	return []byte("ID3" + string([]byte{version, 0, flags}) + string(putSynchsafe(len(body))) + body)
}

func TestReplace(t *testing.T) {
	cover := strings.Repeat("\x01\xff\x00picture", 30) // 300 bytes: the two ways to write a size differ
	v1 := "TAG" + "Old title" + strings.Repeat("\x00", 21) + "Old artist" + strings.Repeat("\x00", 20) + "Album" + strings.Repeat("\x00", 60)
	v1 = v1[:128]
	if len(cover) != 300 {
		t.Fatal(len(cover))
	}
	for name, x := range map[string]struct {
		file string
		old  Tags
		keep string // must be in the file afterwards
	}{
		"no tag":    {audio, Tags{}, ""},
		"only v1":   {audio + v1, Tags{"Old title", "Old artist"}, "Album"},
		"2.2":       {string(v2(2, 0, "TT2\x00\x00\x04\x00OldPIC\x00\x01\x2c"+cover+"\x00\x00\x00")) + audio, Tags{"Old", ""}, "PIC\x00\x01\x2c" + cover},
		"2.3":       {string(v2(3, 0, "TPE1\x00\x00\x00\x09\x00\x00\x01\xff\xfeA\x00\x01\x01\x00\x00APIC\x00\x00\x01\x2c\x00\x00"+cover+strings.Repeat("\x00", 50))) + audio, Tags{"", "Aā"}, "APIC\x00\x00\x01\x2c\x00\x00" + cover},
		"2.3 sync":  {string(v2(3, 0x80, "TIT2\x00\x00\x00\x05\x00\x00\x01\xff\x00\xfeA\x00PRIV\x00\x00\x00\x02\x00\x00\xff\x00\xe0")) + audio, Tags{"A", ""}, "PRIV\x00\x00\x00\x02\x00\x00\xff\xe0"},
		"2.3 ext":   {string(v2(3, 0x40, "\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00TIT2\x00\x00\x00\x02\x00\x00\x00B")) + audio, Tags{"B", ""}, ""},
		"2.4":       {string(v2(4, 0, "TIT2\x00\x00\x00\x04\x00\x00\x03\xc3\xa4bAPIC\x00\x00\x02\x2c\x00\x00"+cover+"TPE1\x00\x00\x00\x04\x00\x00\x03a\x00b")) + audio, Tags{"äb", "a / b"}, "APIC\x00\x00\x02\x2c\x00\x00" + cover},
		"2.4 sizes": {string(v2(4, 0, "APIC\x00\x00\x01\x2c\x00\x00"+cover+"TIT2\x00\x00\x00\x02\x00\x00\x03C")) + audio, Tags{"C", ""}, "APIC\x00\x00\x02\x2c\x00\x00" + cover},
		"v1 and v2": {string(v2(3, 0, "TIT2\x00\x00\x00\x02\x00\x00\x00D")) + audio + v1, Tags{"D", "Old artist"}, "Album"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := read(t, []byte(x.file)); got != x.old {
				t.Fatalf("before: %+v", got)
			}
			for _, tags := range []Tags{{"Für dich -1HT", "Die Ärzte"}, {"Ānanda 🎸", "Guns N’ Roses"}, {"x", ""}} {
				out := replace(t, []byte(x.file), tags)
				want := tags
				if got := read(t, out); got != want {
					t.Fatalf("after: %+v, want %+v", got, want)
				}
				if !strings.Contains(string(out), x.keep) || strings.Count(string(out), audio) != 1 {
					t.Fatalf("lost something: %q", out)
				}
				again := replace(t, out, tags)
				if !bytes.Equal(again, out) {
					t.Fatal("not the same the second time")
				}
				start, end, err := Audio(bytes.NewReader(out), int64(len(out)))
				if err != nil || string(out[start:end]) != audio {
					t.Fatalf("audio: %q %v", out[start:end], err)
				}
			}
		})
	}
	if out := replace(t, []byte(audio), Tags{}); string(out) != audio {
		t.Fatalf("no tags: %q", out)
	}
}

func TestUnreadable(t *testing.T) {
	for file, want := range map[string]error{
		"RIFF\x00\x00\x00\x00WAVE":                                    ErrNotMP3,
		"\x00\x00\x00\x20ftypM4A ":                                    ErrNotMP3,
		string(v2(3, 0, "TIT2\x00\x00\x10\x00\x00\x00\x00B")) + audio: ErrDamaged,
		string(v2(3, 0, "tit2\x00\x00\x00\x02\x00\x00\x00B")) + audio: ErrDamaged,
		"ID3\x03\x00\x00\x00\x00\x7f\x00abc":                          ErrDamaged,
		string(v2(9, 0, "")) + audio:                                  ErrDamaged,
		string(v2(3, 0x40, "\xff\xff\xff\xff")) + audio:               ErrDamaged,
	} {
		if _, _, err := Replace(strings.NewReader(file), int64(len(file)), Tags{Title: "x"}); !errors.Is(err, want) {
			t.Errorf("%q: %v", file, err)
		}
	}
	if got := read(t, []byte("a")); got != (Tags{}) {
		t.Errorf("tiny file: %+v", got)
	}
}

func FuzzReplace(f *testing.F) {
	f.Add(v2(4, 0x80, "TIT2\x00\x00\x00\x02\x00\x03\x03C"))
	f.Add(v2(2, 0, "TT2\x00\x00\x04\x00Old"))
	f.Fuzz(func(t *testing.T, b []byte) {
		want := Tags{"Title", "Artist"}
		r, _, err := Replace(bytes.NewReader(b), int64(len(b)), want)
		if err != nil {
			return
		}
		out, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if got := read(t, out); got != want {
			t.Fatalf("%q: %+v", out, got)
		}
	})
}
