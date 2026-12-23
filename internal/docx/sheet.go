package docx

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/richtext"
)

// Sheet is a DOCX file with notes for the keyboarder. Unlike the lyrics it keeps images (scanned notes),
// plain text colors, heading styles, and the rows of tables.
type Sheet struct {
	Paras     []richtext.Para
	Images    map[string][]byte // by SHA-256 (hex), as in richtext.Run.Image
	Landscape bool
	Notes     []*msg.Message // what could not be taken over as it was
}

const (
	maxImage  = 30 << 20
	maxPixels = 50_000_000 // for cropping, which needs the decoded image
)

type sheetReader struct {
	open                      func(name string) ([]byte, error)
	rels                      map[string]string // relationship id -> file in the archive
	styles                    map[string]*node
	normal                    runFormat
	textW                     float64 // width between the margins in pt
	images                    map[string][]byte
	boxes                     []richtext.Para // text boxes of the current paragraph
	formats                   map[string]int  // unsupported image formats
	shapes                    int
	hasTable, hasBox, hasList bool
}

// ConvertSheet reads a DOCX file for the keyboarder.
func ConvertSheet(b []byte) (*Sheet, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, msg.New("not a DOCX file: {error}", "error", err)
	}
	s := &sheetReader{rels: map[string]string{}, styles: map[string]*node{}, images: map[string][]byte{}, formats: map[string]int{}}
	s.open = func(name string) ([]byte, error) {
		f, err := zr.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxImage+1))
		if err == nil && len(data) > maxImage {
			err = msg.New("{name} is too large", "name", name)
		}
		return data, err
	}
	xmlFile := func(name string) (*node, error) {
		data, err := s.open(name)
		if err != nil {
			return nil, err
		}
		return parseXML(bytes.NewReader(data))
	}
	doc, err := xmlFile("word/document.xml")
	if err != nil {
		return nil, fmt.Errorf("word/document.xml: %w", err)
	}
	body := doc.child("body")
	if body == nil {
		return nil, msg.New("the content of the document is missing")
	}
	if rels, err := xmlFile("word/_rels/document.xml.rels"); err == nil {
		for _, r := range rels.children {
			id, target := r.attrs["{}Id"], r.attrs["{}Target"]
			if r.attrs["{}TargetMode"] == "External" {
				continue
			}
			if strings.HasPrefix(target, "/") {
				s.rels[id] = strings.TrimPrefix(target, "/")
			} else {
				s.rels[id] = path.Join("word", target)
			}
		}
	}
	s.normal = runFormat{sizePt: 11}
	if styles, err := xmlFile("word/styles.xml"); err == nil {
		s.normal = s.normal.apply(styles.child("docDefaults").child("rPrDefault").child("rPr"))
		for _, st := range styles.children {
			if id, ok := st.attr("styleId"); ok && st.name == "style" {
				s.styles[id] = st
			}
		}
	}
	out := &Sheet{Images: s.images}
	out.Landscape = s.pageSize(body.child("sectPr"))
	out.Paras = s.blocks(body)
	// Empty lines at the end are page filler.
	for n := len(out.Paras); n > 0 && len(out.Paras[n-1].Runs) == 0; n-- {
		out.Paras = out.Paras[:n-1]
	}

	for format, n := range s.formats {
		out.Notes = append(out.Notes, msg.New("{n} image(s) in the format {format} are missing", "n", n, "format", format))
	}
	if s.shapes > 0 {
		out.Notes = append(out.Notes, msg.New("{n} drawn shape(s) are missing", "n", s.shapes))
	}
	if s.hasBox {
		out.Notes = append(out.Notes, msg.New("text boxes are now normal lines in the text"))
	}
	if s.hasTable {
		out.Notes = append(out.Notes, msg.New("tables are now lines with tabs in the text"))
	}
	if s.hasList {
		out.Notes = append(out.Notes, msg.New("lists now have bullets instead of numbers"))
	}
	return out, nil
}

// pageSize sets the text width and reports whether the page is landscape.
func (s *sheetReader) pageSize(sect *node) bool {
	w, okW := twips(sect.child("pgSz"), "w")
	h, okH := twips(sect.child("pgSz"), "h")
	if !okW || !okH {
		w, h = 595, 842
	}
	left, _ := twips(sect.child("pgMar"), "left", "start")
	right, _ := twips(sect.child("pgMar"), "right", "end")
	s.textW = math.Max(w-left-right, 100)
	return w > h
}

// blocks reads paragraphs and tables below n.
func (s *sheetReader) blocks(n *node) []richtext.Para {
	var out []richtext.Para
	for _, c := range n.children {
		switch c.name {
		case "p":
			out = append(out, s.paragraph(c))
			out = append(out, s.boxes...)
			s.boxes = nil
		case "tbl":
			out = append(out, s.table(c)...)
		case "sectPr", "del", "tblPr", "tblGrid", "trPr", "tcPr":
		default:
			out = append(out, s.blocks(c)...) // content controls, …
		}
	}
	return out
}

// table writes every table row as lines with a tab between the cells.
func (s *sheetReader) table(tbl *node) []richtext.Para {
	var out []richtext.Para
	for _, tr := range tbl.children {
		if tr.name != "tr" {
			continue
		}
		var cells [][]richtext.Para
		lines := 0
		for _, tc := range tr.children {
			if tc.name == "tc" {
				cell := s.blocks(tc)
				cells = append(cells, cell)
				lines = max(lines, len(cell))
			}
		}
		if len(cells) > 1 {
			s.hasTable = true
		}
		for i := 0; i < lines; i++ {
			var line richtext.Para
			for j, cell := range cells {
				if j > 0 {
					line.Runs = append(line.Runs, richtext.Run{Text: "\t"})
				}
				if i < len(cell) {
					line.Runs = append(line.Runs, cell[i].Runs...)
					line.Size = math.Max(line.Size, cell[i].Size)
				}
			}
			out = append(out, line)
		}
	}
	return out
}

// styleFormat applies a paragraph style (e.g. a heading) including the styles it is based on.
func (s *sheetReader) styleFormat(id string, depth int) runFormat {
	st := s.styles[id]
	if st == nil || depth > 10 {
		return s.normal
	}
	base, _ := st.child("basedOn").attr("val")
	return s.styleFormat(base, depth+1).apply(st.child("rPr"))
}

func (s *sheetReader) paragraph(p *node) richtext.Para {
	pPr := p.child("pPr")
	style, ok := pPr.child("pStyle").attr("val")
	if !ok {
		style = "Normal"
	}
	defaults := s.styleFormat(style, 0)
	para := richtext.Para{Size: defaults.apply(pPr.child("rPr")).sizePt}
	switch v, _ := pPr.child("jc").attr("val"); v {
	case "center":
		para.Align = "center"
	case "right", "end":
		para.Align = "right"
	case "both":
		para.Align = "justify"
	}
	if num, ok := pPr.child("numPr").child("numId").attr("val"); ok && num != "0" {
		s.hasList = true
		level, _ := pPr.child("numPr").child("ilvl").attr("val")
		depth, _ := strconv.Atoi(level)
		f := s.format(defaults)
		para.Runs = append(para.Runs, richtext.Run{Text: strings.Repeat("\t", min(max(depth, 0), 8)) + "• ", F: f})
	}
	var runs func(n *node)
	runs = func(n *node) {
		for _, c := range n.children {
			switch c.name {
			case "r":
				para.Runs = append(para.Runs, s.run(c, defaults)...)
			case "pPr", "del", "p":
			default:
				runs(c) // hyperlinks, fields, insertions, smart tags
			}
		}
	}
	runs(p)
	return para
}

func (s *sheetReader) format(f runFormat) richtext.Format {
	return richtext.Format{Color: readableColor(f.color), Size: f.sizePt, Mono: isMono(f.font), Bold: f.bold, Italic: f.italic, Underline: f.underline}
}

func (s *sheetReader) run(r *node, defaults runFormat) []richtext.Run {
	format := s.format(defaults.apply(r.child("rPr")))
	var out []richtext.Run
	// Text pieces of the run stay in order with its images.
	var walk func(n *node)
	walk = func(n *node) {
		for _, c := range n.children {
			switch local(c.name) {
			case "rPr", "del", "Fallback":
			case "drawing", "pict", "object":
				out = append(out, s.drawing(c)...)
			case "AlternateContent", "Choice":
				walk(c)
			default:
				for _, t := range run(&node{children: []*node{c}}, defaults) {
					t.F = format
					out = append(out, t)
				}
			}
		}
	}
	walk(r)
	return out
}

func local(name string) string { return name[strings.LastIndexByte(name, '}')+1:] }

var vmlWidth = regexp.MustCompile(`(?:^|;)\s*width:\s*([0-9.]+)(pt|in)`)

// drawing returns the images of a drawing (DrawingML or the older VML) and collects its text boxes.
func (s *sheetReader) drawing(d *node) []richtext.Run {
	var out []richtext.Run
	boxes := false
	missing := false
	add := func(rel string, width float64, crop [4]float64) {
		file := s.rels[rel]
		data, err := s.open(file)
		if err != nil {
			missing = true
			s.formats["unbekannt"]++
			return
		}
		switch http.DetectContentType(data) {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
		default:
			missing = true
			s.formats[strings.ToUpper(strings.TrimPrefix(path.Ext(file), "."))]++
			return
		}
		data = cropImage(data, crop)
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		s.images[hash] = data
		out = append(out, richtext.Run{Image: hash, Width: math.Min(width, s.textW)})
	}
	var walk func(n *node, width float64)
	walk = func(n *node, width float64) {
		switch local(n.name) {
		case "Fallback":
			return
		case "txbxContent":
			boxes = true
			s.hasBox = true
			// blocks() resets s.boxes for its own paragraphs, so keep what is there.
			before := s.boxes
			s.boxes = nil
			inner := s.blocks(n)
			s.boxes = append(before, inner...)
			return
		case "inline", "anchor", "pic", "spPr", "xfrm", "shape":
			if w := extent(n); w > 0 {
				width = w
			}
		case "blipFill":
			var blip *node
			var crop [4]float64
			for _, c := range n.children {
				switch local(c.name) {
				case "blip":
					blip = c
				case "srcRect":
					for i, side := range []string{"l", "t", "r", "b"} {
						v, _ := strconv.ParseFloat(c.attrs["{}"+side], 64)
						crop[i] = math.Max(v, 0) / 100000
					}
				}
			}
			if blip != nil {
				if id := attrLocal(blip, "embed"); id != "" {
					add(id, width, crop)
				}
			}
			return
		case "imagedata":
			if id := attrLocal(n, "id"); id != "" {
				add(id, width, [4]float64{})
			}
			return
		}
		for _, c := range n.children {
			walk(c, width)
		}
	}
	walk(d, 0)
	if len(out) == 0 && !boxes && !missing {
		s.shapes++
	}
	return out
}

func attrLocal(n *node, name string) string {
	for k, v := range n.attrs {
		if k != "{}"+name && local(k) == name {
			return v
		}
	}
	return ""
}

// extent is the width in pt of a drawing: <wp:extent cx>, <a:ext cx> (EMU) or the VML style.
func extent(n *node) float64 {
	if m := vmlWidth.FindStringSubmatch(n.attrs["{}style"]); m != nil {
		w, _ := strconv.ParseFloat(m[1], 64)
		if m[2] == "in" {
			w *= 72
		}
		return w
	}
	for _, c := range n.children {
		if l := local(c.name); l == "extent" || l == "ext" {
			if cx, err := strconv.ParseFloat(c.attrs["{}cx"], 64); err == nil {
				return cx / 12700
			}
		}
	}
	return 0
}

// cropImage cuts off the parts hidden in Word (shares of the size: left, top, right, bottom).
// An image that cannot be decoded is shown completely.
func cropImage(data []byte, crop [4]float64) []byte {
	if crop == [4]float64{} || crop[0]+crop[2] >= 1 || crop[1]+crop[3] >= 1 {
		return data
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width*cfg.Height > maxPixels {
		return data
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return data
	}
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	r := image.Rect(b.Min.X+int(crop[0]*w), b.Min.Y+int(crop[1]*h), b.Max.X-int(crop[2]*w), b.Max.Y-int(crop[3]*h))
	var buf bytes.Buffer
	if r.Empty() || png.Encode(&buf, sub.SubImage(r)) != nil {
		return data
	}
	return buf.Bytes()
}

// readableColor is the text color on the black screen: black and white are the default color "",
// dark colors (made for white paper) get lighter.
func readableColor(color string) string {
	if color == "" {
		return ""
	}
	v, err := strconv.ParseUint(color[1:], 16, 32)
	if err != nil {
		return ""
	}
	c := [3]float64{float64(v >> 16 & 255), float64(v >> 8 & 255), float64(v & 255)}
	low, high := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	if low >= 0xd0 || high <= 0x30 || (high-low < 0x18 && high <= 0x80) {
		return "" // white, black, dark gray
	}
	// Blend with white until it is bright enough (luma of 60 %).
	const want = 153
	if luma := .299*c[0] + .587*c[1] + .114*c[2]; luma < want {
		t := (want - luma) / (255 - luma)
		for i := range c {
			c[i] += (255 - c[i]) * t
		}
	}
	return fmt.Sprintf("#%02x%02x%02x", int(c[0]+.5), int(c[1]+.5), int(c[2]+.5))
}
