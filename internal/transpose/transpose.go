// Package transpose makes a recording higher or lower without changing its speed, e.g. the original in the key
// of the band. The work is done by two command line programs: Rubber Band (its finer engine R3) and LAME.
// The result is an uploaded file and a further recording of the song.
package transpose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/id3"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/recording"
)

const (
	// MaxSemitones up or down; further away it no longer sounds like the song.
	MaxSemitones = 12
	maxWaiting   = 100
	timeout      = time.Hour        // for one recording, also on a slow NAS
	keepFinished = 10 * time.Minute // so that open pages see how it ended
)

// Tools are the paths of the programs.
type Tools struct{ rubberband, lame, nice string }

// FindTools looks for the programs in the PATH; false if one is missing.
func FindTools() (Tools, bool) {
	var t Tools
	var err1, err2 error
	t.rubberband, err1 = exec.LookPath("rubberband")
	t.lame, err2 = exec.LookPath("lame")
	t.nice, _ = exec.LookPath("nice") // optional
	return t, err1 == nil && err2 == nil
}

// Shift writes the audio file in, moved by semitones, to out as MP3. Temporary files go next to out.
func (t Tools) Shift(ctx context.Context, in, out string, semitones int) error {
	wav := out + ".wav"
	defer os.Remove(wav)
	if err := t.run(ctx, t.rubberband, "--fine", "--quiet", "--pitch", strconv.Itoa(semitones), in, wav); err != nil {
		return err
	}
	return t.run(ctx, t.lame, "--silent", "-b", "256", "-q", "2", wav, out)
}

func (t Tools) run(ctx context.Context, program string, args ...string) error {
	name := filepath.Base(program)
	if t.nice != "" { // the setlists on stage come first
		args = append([]string{"-n", "15", program}, args...)
		program = t.nice
	}
	cmd := exec.CommandContext(ctx, program, args...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		text := strings.TrimSpace(output.String())
		if len(text) > 500 {
			text = text[len(text)-500:]
		}
		return fmt.Errorf("%s: %w: %s", name, err, text)
	}
	return nil
}

// States of a job.
const (
	Waiting = "waiting"
	Running = "running"
	Done    = "done"
	Failed  = "failed"
)

// Job is one recording to transpose.
type Job struct {
	ID            int64        `json:"id"`
	ArrangementID int64        `json:"arrangementId"`
	MediaID       int64        `json:"mediaId"`
	Semitones     int          `json:"semitones"`
	Kind          string       `json:"kind"`  // of the new recording
	Label         string       `json:"label"` // of the new recording
	State         string       `json:"state"`
	Error         *msg.Message `json:"error,omitempty"`

	makeDefault bool
	source      string // path of the recording
	user        string
	finished    time.Time
}

// Queue transposes the recordings of one band, one after the other. Jobs are lost when the server stops.
type Queue struct {
	tools Tools
	lib   *media.Library
	store *editor.Store
	shift func(ctx context.Context, in, out string, semitones int) error // Tools.Shift, replaced in tests

	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup

	mu      sync.Mutex
	jobs    []*Job
	nextID  int64
	working bool
}

// One recording at a time in the whole server: it keeps a processor core busy.
var one = make(chan struct{}, 1)

// NewQueue returns the queue of a band; Close ends it.
func NewQueue(tools Tools, lib *media.Library, store *editor.Store) *Queue {
	q := &Queue{tools: tools, lib: lib, store: store, shift: tools.Shift}
	q.ctx, q.cancel = context.WithCancel(context.Background())
	return q
}

// Close stops the running job and waits for its end.
func (q *Queue) Close() {
	q.mu.Lock()
	q.cancel()
	q.mu.Unlock()
	q.workers.Wait()
}

// Label is the label of a recording moved by semitones, written as in the repertoire: "-1HT", "+2HT".
func Label(semitones int) string { return fmt.Sprintf("%+dHT", semitones) }

// ErrInvalid: this recording cannot be transposed like this.
var ErrInvalid = errors.New("cannot transpose")

// Add puts a recording of a song into the queue. The same job waiting already is returned instead.
func (q *Queue) Add(ctx context.Context, arrangementID, mediaID int64, semitones int, makeDefault bool, user string) (Job, error) {
	if semitones == 0 || semitones < -MaxSemitones || semitones > MaxSemitones {
		return Job{}, msg.New("choose between 1 and {max} semitones up or down", "max", MaxSemitones).Of(ErrInvalid)
	}
	rec, err := q.store.FindRecording(ctx, arrangementID, mediaID)
	if err != nil {
		return Job{}, err
	}
	if !rec.Linked {
		return Job{}, media.ErrNotFound
	}
	switch strings.ToLower(path.Ext(rec.Path)) {
	case ".m4a", ".aac":
		return Job{}, msg.New("M4A and AAC files cannot be transposed, please use an MP3").Of(ErrInvalid)
	}
	job := &Job{ArrangementID: arrangementID, MediaID: mediaID, Semitones: semitones, Kind: rec.Kind, Label: Label(semitones),
		State: Waiting, makeDefault: makeDefault, source: rec.Path, user: user}
	switch rec.Kind {
	case recording.Transposed:
		return Job{}, msg.New("this recording is transposed already, please start from the original").Of(ErrInvalid)
	case recording.Original:
		job.Kind = recording.Transposed
	default:
		job.Label = strings.TrimSpace(rec.Label + " " + job.Label)
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return Job{}, q.ctx.Err()
	}
	waiting := 0
	for _, j := range q.jobs {
		if j.State != Waiting && j.State != Running {
			continue
		}
		waiting++
		if j.ArrangementID == arrangementID && j.MediaID == mediaID && j.Semitones == semitones {
			return *j, nil
		}
	}
	if waiting >= maxWaiting {
		return Job{}, msg.New("too many recordings are waiting already, please try again later").Of(ErrInvalid)
	}
	q.nextID++
	job.ID = q.nextID
	q.jobs = append(q.jobs, job)
	if !q.working {
		q.working = true
		q.workers.Add(1)
		go q.work()
	}
	return *job, nil
}

// Jobs returns the jobs that wait or run and those that ended a short while ago.
func (q *Queue) Jobs() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	list := []Job{}
	left := q.jobs[:0]
	for _, j := range q.jobs {
		if !j.finished.IsZero() && time.Since(j.finished) > keepFinished {
			continue
		}
		left = append(left, j)
		list = append(list, *j)
	}
	clear(q.jobs[len(left):])
	q.jobs = left
	return list
}

// work does the waiting jobs until there are none.
func (q *Queue) work() {
	defer q.workers.Done()
	for {
		select {
		case one <- struct{}{}:
		case <-q.ctx.Done():
			return
		}
		job := q.next()
		if job == nil {
			<-one
			return
		}
		err := q.do(job)
		<-one
		q.mu.Lock()
		job.State, job.finished = Done, time.Now()
		if err != nil {
			job.State = Failed
			if job.Error = msg.From(err); job.Error == nil {
				job.Error = msg.New("the file could not be read or converted, details are in the server log")
			}
		}
		q.mu.Unlock()
		if err != nil && q.ctx.Err() == nil {
			slog.Error("transposing failed", "file", job.source, "semitones", job.Semitones, "err", err)
		}
	}
}

func (q *Queue) next() *Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.State == Waiting && q.ctx.Err() == nil {
			j.State = Running
			return j
		}
	}
	q.working = false
	return nil
}

func (q *Queue) do(job *Job) error {
	ctx, cancel := context.WithTimeout(q.ctx, timeout)
	defer cancel()
	dir, err := os.MkdirTemp("", "transpose-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// The programs get a copy: the file may be renamed meanwhile, and its name cannot be taken for an option.
	in := filepath.Join(dir, "in"+strings.ToLower(path.Ext(job.source)))
	if err := q.copySource(ctx, job.MediaID, in); err != nil {
		return err
	}
	out := filepath.Join(dir, "out.mp3")
	if err := q.shift(ctx, in, out, job.Semitones); err != nil {
		return err
	}
	f, err := os.Open(out)
	if err != nil {
		return err
	}
	defer f.Close()
	base := path.Base(media.DisplayPath(job.source))
	file, err := q.lib.Upload(strings.TrimSuffix(base, path.Ext(base))+" "+Label(job.Semitones)+".mp3", f)
	if err != nil {
		return err
	}
	q.keepTags(in, file, Label(job.Semitones))
	if err := q.store.AddRecordings(ctx, []editor.NewRecording{{ArrangementID: job.ArrangementID, Path: file, Kind: job.Kind, Label: job.Label,
		Default: job.makeDefault}}, job.user); err != nil {
		return err // the file stays among the files without a song
	}
	_, err = q.lib.Scan(ctx)
	if err != nil {
		slog.Warn("scan after transposing", "err", err) // e.g. MP3 folder away; the new file is linked all the same
	}
	return nil
}

// keepTags gives the new file the title and artist of the source if its name did not tell them (media.TagNew).
func (q *Queue) keepTags(source, file, label string) {
	if t, err := q.lib.TagsOf(file); err != nil || t.Error != nil || t.Title != "" {
		return
	}
	f, err := os.Open(source)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return
	}
	tags, err := id3.Read(f, info.Size())
	if err != nil || tags.Title == "" {
		return
	}
	tags.Title += " " + label
	if err := q.lib.SetTags(file, "", tags); err != nil {
		slog.Warn("tags of a transposed recording", "file", file, "err", err)
	}
}

func (q *Queue) copySource(ctx context.Context, id int64, to string) error {
	a, err := q.lib.Open(ctx, id)
	if err != nil {
		return err
	}
	defer a.Close()
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, a)
	return errors.Join(err, f.Close())
}
