// Package id3 reads and changes title and artist in the ID3 tags of MP3s. Everything else in the tag (album, cover,
// comments ...) and the audio stay as they are, byte by byte.
package id3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Tags are the ones the app knows.
type Tags struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

var (
	// ErrDamaged: the tag cannot be read, so it is not changed either.
	ErrDamaged = msg.New("the ID3 tag in the file is damaged")
	// ErrNotMP3: the content is something else than the file name says.
	ErrNotMP3 = msg.New("the file is not a real MP3")
)

const (
	maxTag = 64 << 20 // bytes, far more than any cover
	v1Size = 128      // the old ID3v1 tag at the end of the file

	flagUnsync   = 0x80
	flagExtended = 0x40 // in version 2.2: compressed, never used
	flagFooter   = 0x10
)

type frame struct {
	id   string // 4 characters, 3 in version 2.2
	raw  []byte // flags and content as in the file; without the flags in version 2.2
	size int    // of the content
}

// tag is what a file has. Version 0 = no ID3v2 tag.
type tag struct {
	version byte // 2, 3 or 4
	flags   byte
	frames  []frame
	start   int64  // of the audio
	end     int64  // of the audio
	v1      []byte // nil = none
}

func parse(r io.ReaderAt, size int64) (tag, error) {
	t := tag{end: size}
	if size >= v1Size {
		b := make([]byte, v1Size)
		if err := readAt(r, b, size-v1Size); err != nil {
			return t, err
		}
		if string(b[:3]) == "TAG" {
			t.v1, t.end = b, size-v1Size
		}
	}
	head := make([]byte, min(12, size))
	if err := readAt(r, head, 0); err != nil {
		return t, err
	}
	if len(head) < 10 || string(head[:3]) != "ID3" {
		for _, other := range []string{"RIFF", "fLaC", "OggS"} {
			if bytes.HasPrefix(head, []byte(other)) {
				return t, ErrNotMP3
			}
		}
		if len(head) >= 8 && string(head[4:8]) == "ftyp" { // MP4
			return t, ErrNotMP3
		}
		return t, nil
	}
	n, ok := synchsafe(head[6:10])
	t.version, t.flags, t.start = head[3], head[5], int64(10+n)
	if t.version == 4 && t.flags&flagFooter != 0 {
		t.start += 10
	}
	if !ok || t.version < 2 || t.version > 4 || n > maxTag || t.start > t.end || t.version == 2 && t.flags&flagExtended != 0 {
		return t, ErrDamaged
	}
	body := make([]byte, n)
	if err := readAt(r, body, 10); err != nil {
		return t, err
	}
	if t.version < 4 && t.flags&flagUnsync != 0 { // in version 2.4 every frame has it on its own
		body = resync(body)
	}
	if t.version > 2 && t.flags&flagExtended != 0 {
		if len(body) < 4 {
			return t, ErrDamaged
		}
		skip, ok := int(binary.BigEndian.Uint32(body))+4, true
		if t.version == 4 {
			skip, ok = synchsafe(body)
		}
		if !ok || skip < 4 || skip > len(body) {
			return t, ErrDamaged
		}
		body = body[skip:]
	}
	if t.version < 4 {
		t.frames, ok = parseFrames(body, t.version, false, false)
	} else if t.frames, ok = parseFrames(body, 4, true, true); !ok {
		// Some programs write the sizes as in version 2.3.
		if t.frames, ok = parseFrames(body, 4, false, true); !ok {
			t.frames, ok = parseFrames(body, 4, true, false)
		}
	}
	if !ok {
		return t, ErrDamaged
	}
	return t, nil
}

// parseFrames cuts the tag into frames. safe: how sizes are written. strict: nothing but zeros may follow the last frame.
func parseFrames(b []byte, version byte, safe, strict bool) ([]frame, bool) {
	var frames []frame
	idLen, head := 4, 10
	if version == 2 {
		idLen, head = 3, 6
	}
	for len(b) >= head && b[0] != 0 {
		for i, c := range b[:idLen] {
			if (c < 'A' || c > 'Z') && (c < '0' || c > '9') && (i < 3 || c != 0 && c != ' ') { // "TT2\0" is a common mistake
				return nil, false
			}
		}
		var size int
		ok := true
		switch {
		case version == 2:
			size = int(b[3])<<16 | int(b[4])<<8 | int(b[5])
		case safe:
			size, ok = synchsafe(b[4:8])
		default:
			size = int(binary.BigEndian.Uint32(b[4:8]))
		}
		if !ok || size < 0 || size > len(b)-head {
			return nil, false
		}
		raw := b[min(head, 8) : head+size] // flags, if any, and content
		frames = append(frames, frame{string(b[:idLen]), raw, size})
		b = b[head+size:]
	}
	return frames, !strict || len(bytes.Trim(b, "\x00")) == 0
}

// is reports whether the frame is id or its name in version 2.2.
func (f frame) is(id, old string) bool { return f.id == id || strings.TrimRight(f.id, "\x00 ") == old }

func (t tag) text(id, old string) string {
	for _, f := range t.frames {
		if f.is(id, old) {
			if s := decode(t.content(f)); s != "" {
				return s
			}
		}
	}
	return ""
}

// content returns what a frame holds, nil if it is compressed or encrypted.
func (t tag) content(f frame) []byte {
	if t.version == 2 {
		return f.raw
	}
	flags, b := f.raw[1], f.raw[2:]
	skip := 0
	if t.version == 3 {
		if flags&0xc0 != 0 {
			return nil
		}
		if flags&0x20 != 0 { // group
			skip = 1
		}
	} else {
		if flags&0x0c != 0 {
			return nil
		}
		if flags&0x02 != 0 {
			b = resync(b)
		}
		if flags&0x40 != 0 { // group
			skip++
		}
		if flags&0x01 != 0 { // length
			skip += 4
		}
	}
	return b[min(skip, len(b)):]
}

// Read returns the tags of an MP3; empty if it has none.
func Read(r io.ReaderAt, size int64) (Tags, error) {
	t, err := parse(r, size)
	if err != nil {
		return Tags{}, err
	}
	out := Tags{Title: t.text("TIT2", "TT2"), Artist: t.text("TPE1", "TP1")}
	if t.v1 != nil {
		if out.Title == "" {
			out.Title = latin1(t.v1[3:33])
		}
		if out.Artist == "" {
			out.Artist = latin1(t.v1[33:63])
		}
	}
	return out, nil
}

// Audio returns where the audio of the file starts and ends, without the tags.
func Audio(r io.ReaderAt, size int64) (start, end int64, err error) {
	t, err := parse(r, size)
	return t.start, t.end, err
}

// Replace returns the MP3 with other tags, and its size. An empty one is taken away.
func Replace(r io.ReaderAt, size int64, tags Tags) (io.Reader, int64, error) {
	t, err := parse(r, size)
	if err != nil {
		return nil, 0, err
	}
	if t.version == 0 {
		t.version = 3 // the one every player and Windows know
	}
	var body bytes.Buffer
	for _, x := range []struct{ id, old, text string }{{"TIT2", "TT2", tags.Title}, {"TPE1", "TP1", tags.Artist}} {
		if x.text == "" {
			continue
		}
		b := encode(x.text, t.version)
		if t.version == 2 {
			t.write(&body, frame{x.old, b, len(b)})
		} else {
			t.write(&body, frame{x.id, append([]byte{0, 0}, b...), len(b)})
		}
	}
	for _, f := range t.frames {
		if !f.is("TIT2", "TT2") && !f.is("TPE1", "TP1") {
			t.write(&body, f)
		}
	}
	if body.Len() > maxTag {
		return nil, 0, ErrDamaged
	}
	var out []byte
	if body.Len() > 0 {
		// The extended header (check sum, limits) no longer fits and is optional.
		flags := t.flags & 0x20
		if t.version == 4 {
			flags |= t.flags & flagUnsync // new frames are UTF-8, there it makes no difference
		}
		out = append([]byte{'I', 'D', '3', t.version, 0, flags}, putSynchsafe(body.Len())...)
		out = append(out, body.Bytes()...)
	}
	v1 := slices.Clone(t.v1)
	if v1 != nil {
		putLatin1(v1[3:33], tags.Title)
		putLatin1(v1[33:63], tags.Artist)
	}
	audio := io.NewSectionReader(r, t.start, t.end-t.start)
	return io.MultiReader(bytes.NewReader(out), audio, bytes.NewReader(v1)), int64(len(out)) + audio.Size() + int64(len(v1)), nil
}

func (t tag) write(w *bytes.Buffer, f frame) {
	w.WriteString(f.id)
	switch t.version {
	case 2:
		w.Write([]byte{byte(f.size >> 16), byte(f.size >> 8), byte(f.size)})
	case 3:
		w.Write(binary.BigEndian.AppendUint32(nil, uint32(f.size)))
	default:
		w.Write(putSynchsafe(f.size))
	}
	w.Write(f.raw)
}

// ------------------------------------------------------------ bytes and text

func readAt(r io.ReaderAt, b []byte, off int64) error {
	n, err := r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// synchsafe reads a number of 4 bytes with 7 bits each; false if it is none.
func synchsafe(b []byte) (int, bool) {
	n := 0
	for _, c := range b[:4] {
		if c >= 0x80 {
			return 0, false
		}
		n = n<<7 | int(c)
	}
	return n, true
}

func putSynchsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

// resync takes out the zeros that keep old players from taking a tag for audio.
func resync(b []byte) []byte { return bytes.ReplaceAll(b, []byte{0xff, 0}, []byte{0xff}) }

func latin1(b []byte) string {
	b, _, _ = bytes.Cut(b, []byte{0})
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return strings.TrimSpace(string(r))
}

func putLatin1(field []byte, s string) {
	clear(field)
	i := 0
	for _, r := range s {
		if i == len(field) {
			return
		}
		if r > 0xff {
			r = '?'
		}
		field[i] = byte(r)
		i++
	}
}

// decode reads a text frame: the encoding, then the text. Version 2.4 allows several values, divided by zeros.
func decode(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	enc, b := b[0], b[1:]
	var s string
	switch enc {
	case 0:
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		s = string(r)
	case 1, 2:
		order := binary.ByteOrder(binary.LittleEndian)
		if enc == 2 || b[0] == 0xfe && len(b) > 1 && b[1] == 0xff {
			order = binary.BigEndian
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = order.Uint16(b[2*i:])
		}
		s = strings.ReplaceAll(string(utf16.Decode(u)), "\ufeff", "")
	case 3:
		s = strings.ToValidUTF8(string(b), "")
	}
	var values []string
	for _, v := range strings.Split(s, "\x00") {
		if v = strings.TrimSpace(v); v != "" {
			values = append(values, v)
		}
	}
	return strings.Join(values, " / ")
}

// encode writes the content of a text frame.
func encode(s string, version byte) []byte {
	if version == 4 {
		return append([]byte{3}, s...)
	}
	simple := make([]byte, 1, len(s)+1)
	for _, r := range s {
		if r > 0xff || r >= 0x80 && r < 0xa0 || r == utf8.RuneError {
			b := []byte{1, 0xff, 0xfe}
			for _, u := range utf16.Encode([]rune(s)) {
				b = binary.LittleEndian.AppendUint16(b, u)
			}
			return b
		}
		simple = append(simple, byte(r))
	}
	return simple
}
