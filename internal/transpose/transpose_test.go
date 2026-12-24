package transpose

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
)

func setup(t *testing.T) (*Queue, *editor.Store, string) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	db.LoadDemo(ctx, d)
	root, own := t.TempDir(), filepath.Join(t.TempDir(), "audio")
	for _, f := range []string{"Black Velvet.mp3", "Black Velvet (Karaoke).ogg", "Black Velvet -3HT.mp3", "Black Velvet.m4a"} {
		os.WriteFile(filepath.Join(root, f), []byte(f), 0o644)
	}
	lib, store := media.New(d, root, own), editor.NewStore(d)
	if err := store.AddRecordings(ctx, []editor.NewRecording{{ArrangementID: 3, Path: "Black Velvet.mp3", Kind: "original"},
		{ArrangementID: 3, Path: "Black Velvet (Karaoke).ogg", Kind: "karaoke", Label: "slow"}, {ArrangementID: 3, Path: "Black Velvet -3HT.mp3", Kind: "transposed", Label: "-3HT"}}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	q := NewQueue(Tools{}, lib, store)
	t.Cleanup(q.Close)
	return q, store, own
}

func recordings(t *testing.T, store *editor.Store) (list []editor.Recording, text string) {
	t.Helper()
	songs, err := store.ListRecordings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range songs {
		if s.ID == 3 {
			for _, r := range s.Recordings {
				list = append(list, r)
				text += r.Kind + ":" + r.Label + ":" + r.Path
				if r.Default {
					text += "*"
				}
				text += "\n"
			}
		}
	}
	return
}

func wait(t *testing.T, q *Queue) (states string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		states = ""
		for _, j := range q.Jobs() {
			states += j.State + " "
		}
		if !strings.Contains(states, Waiting) && !strings.Contains(states, Running) {
			return strings.TrimSpace(states)
		}
	}
	t.Fatal("still working: ", states)
	return
}

func TestQueue(t *testing.T) {
	ctx := context.Background()
	q, store, own := setup(t)
	gate := make(chan struct{})
	q.shift = func(ctx context.Context, in, out string, n int) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		data, _ := os.ReadFile(in)
		if n == 5 {
			return errors.New("secret detail")
		}
		return os.WriteFile(out, append(data, []byte(Label(n))...), 0o644)
	}
	list, _ := recordings(t, store)
	orig, low, karaoke := list[0].MediaID, list[1].MediaID, list[2].MediaID

	for _, n := range []int{0, 13, -13} {
		if _, err := q.Add(ctx, 3, orig, n, false, "test"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d semitones: %v", n, err)
		}
	}
	if _, err := q.Add(ctx, 3, low, -1, false, "test"); !errors.Is(err, ErrInvalid) {
		t.Errorf("transposed twice: %v", err)
	}
	if _, err := q.Add(ctx, 2, orig, -1, false, "test"); !errors.Is(err, editor.ErrSongNotFound) {
		t.Errorf("recording of another song: %v", err)
	}
	a, err := q.Add(ctx, 3, orig, -1, true, "test")
	if err != nil || a.Kind != "transposed" || a.Label != "-1HT" {
		t.Fatalf("%+v %v", a, err)
	}
	if b, err := q.Add(ctx, 3, orig, -1, true, "test"); err != nil || b.ID != a.ID {
		t.Fatalf("same job twice: %+v %v", b, err)
	}
	q.Add(ctx, 3, karaoke, 2, false, "test")
	q.Add(ctx, 3, orig, 5, false, "test")
	close(gate)
	if s := wait(t, q); s != "done done failed" {
		t.Fatal(s)
	}
	if e := q.Jobs()[2].Error; e == nil || strings.Contains(e.Error(), "secret") {
		t.Fatalf("error for the user: %v", e)
	}
	_, text := recordings(t, store)
	want := `original::Black Velvet.mp3
transposed:-1HT:app:/Black Velvet -1HT.mp3*
transposed:-3HT:Black Velvet -3HT.mp3
karaoke:slow +2HT:app:/Black Velvet (Karaoke) +2HT.mp3
karaoke:slow:Black Velvet (Karaoke).ogg
`
	if text != want {
		t.Fatalf("got\n%s", text)
	}
	if data, _ := os.ReadFile(filepath.Join(own, "Black Velvet -1HT.mp3")); string(data) != "Black Velvet.mp3-1HT" {
		t.Fatalf("file %q", data)
	}
	// Again: the same file, no second recording.
	q.Add(ctx, 3, orig, -1, false, "test")
	wait(t, q)
	if _, again := recordings(t, store); again != want {
		t.Fatalf("again\n%s", again)
	}
}

func TestCloseStops(t *testing.T) {
	q, store, _ := setup(t)
	started := make(chan struct{})
	q.shift = func(ctx context.Context, _, _ string, _ int) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	list, _ := recordings(t, store)
	q.Add(context.Background(), 3, list[0].MediaID, 1, false, "test")
	q.Add(context.Background(), 3, list[0].MediaID, 2, false, "test")
	<-started
	q.Close()
	if _, err := q.Add(context.Background(), 3, list[0].MediaID, 3, false, "test"); err == nil {
		t.Fatal("closed queue takes jobs")
	}
}

// With the real programs: a tone of 440 Hz, two semitones higher, has 493.9 Hz and the same length.
func TestShift(t *testing.T) {
	tools, ok := FindTools()
	if !ok {
		t.Skip("rubberband or lame not installed")
	}
	const rate, seconds = 44100, 3
	var wav bytes.Buffer
	size := uint32(rate * seconds * 2)
	wav.WriteString("RIFF")
	binary.Write(&wav, binary.LittleEndian, size+36)
	wav.WriteString("WAVEfmt ")
	binary.Write(&wav, binary.LittleEndian, []uint32{16, 1 | 1<<16, rate, rate * 2, 2 | 16<<16})
	wav.WriteString("data")
	binary.Write(&wav, binary.LittleEndian, size)
	for i := range rate * seconds {
		binary.Write(&wav, binary.LittleEndian, int16(12000*math.Sin(2*math.Pi*440*float64(i)/rate)))
	}
	dir := t.TempDir()
	in, mp3, out := filepath.Join(dir, "in.wav"), filepath.Join(dir, "in.mp3"), filepath.Join(dir, "out.mp3")
	os.WriteFile(in, wav.Bytes(), 0o644)
	if err := exec.Command(tools.lame, "--silent", in, mp3).Run(); err != nil {
		t.Fatal(err)
	}
	if err := tools.Shift(context.Background(), mp3, out, 2); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.wav")); len(left) != 1 {
		t.Errorf("temporary files left: %v", left)
	}
	back := filepath.Join(dir, "back.wav")
	if err := exec.Command(tools.lame, "--silent", "--decode", out, back).Run(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(back)
	data = data[44:]
	if s := float64(len(data)) / 2 / rate; math.Abs(s-seconds) > .1 {
		t.Errorf("%.2f seconds", s)
	}
	// Count the zero crossings of the second in the middle.
	up, prev := 0, int16(0)
	for i := rate; i < 2*rate; i++ {
		x := int16(binary.LittleEndian.Uint16(data[2*i:]))
		if prev < 0 && x >= 0 {
			up++
		}
		prev = x
	}
	if up < 492 || up > 496 {
		t.Errorf("%d Hz", up)
	}
	if err := tools.Shift(context.Background(), filepath.Join(dir, "nope.mp3"), out, 2); err == nil || !strings.Contains(err.Error(), "rubberband") {
		t.Errorf("missing file: %v", err)
	}
}
