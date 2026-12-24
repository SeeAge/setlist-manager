// Package docx reads the lyrics DOCX files into the stored lyrics format (package richtext).
//
// It replaces the Syncfusion DOCX→PDF rendering of the MAUI app and keeps what the lyrics use:
// chord font (Consolas → mono), colors, bold/italic/underline, font sizes, tabs, line breaks and
// alignment. Colors become voices where they mean one (voice 1 white,
// voice 2/background cyan); other colors (e.g. orange strumming arrows) stay colors.
// Page layout (margins, spacing, highlights, page background) is not kept: the stage shows
// lyrics white on black, scaled to the screen width.
package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/richtext"
)

const wNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// node is a minimal XML element tree.
type node struct {
	name     string            // local name, only for the WordprocessingML namespace
	attrs    map[string]string // other namespaces as "{namespace}name", without namespace "{}name"
	children []*node
	text     string
}

func (n *node) child(name string) *node {
	if n == nil {
		return nil
	}
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

func (n *node) attr(name string) (string, bool) {
	if n == nil {
		return "", false
	}
	v, ok := n.attrs[name]
	return v, ok
}

// Limits for the XML of a document, far above real ones. Everything here walks the tree recursively, and Go ends the
// whole server when a stack gets too large.
const (
	maxDepth    = 1000
	maxElements = 1_000_000
)

var errTooComplex = errors.New("the XML is nested too deeply or has too many elements")

func parseXML(r io.Reader) (*node, error) {
	dec := xml.NewDecoder(r)
	root := &node{}
	stack := []*node{root}
	elements := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if elements++; elements > maxElements || len(stack) > maxDepth {
				return nil, errTooComplex
			}
			n := &node{attrs: map[string]string{}}
			if t.Name.Space == wNS {
				n.name = t.Name.Local
			} else {
				n.name = "{" + t.Name.Space + "}" + t.Name.Local
			}
			for _, a := range t.Attr {
				if a.Name.Space == wNS {
					n.attrs[a.Name.Local] = a.Value
				} else {
					n.attrs["{"+a.Name.Space+"}"+a.Name.Local] = a.Value
				}
			}
			parent := stack[len(stack)-1]
			parent.children = append(parent.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			cur := stack[len(stack)-1]
			cur.text += string(t)
		}
	}
	if len(root.children) == 0 {
		return nil, errors.New("empty XML document")
	}
	return root.children[0], nil
}

type runFormat struct {
	sizePt                          float64
	font, color                     string
	bold, italic, underline, strike bool
	vertAlign                       string
}

func (f runFormat) apply(rPr *node) runFormat {
	if rPr == nil {
		return f
	}
	if v, ok := rPr.child("sz").attr("val"); ok {
		if half, err := strconv.ParseFloat(v, 64); err == nil {
			f.sizePt = half / 2
		}
	}
	if fonts := rPr.child("rFonts"); fonts != nil {
		if v, ok := fonts.attr("ascii"); ok {
			f.font = v
		} else if v, ok := fonts.attr("hAnsi"); ok {
			f.font = v
		}
	}
	if v, ok := rPr.child("color").attr("val"); ok {
		if c := hexColor(v); c != "" {
			f.color = c
		}
	}
	f.bold = toggle(rPr.child("b"), f.bold)
	f.italic = toggle(rPr.child("i"), f.italic)
	f.strike = toggle(rPr.child("strike"), f.strike)
	if u := rPr.child("u"); u != nil {
		v, _ := u.attr("val")
		f.underline = v != "none"
	}
	if v, ok := rPr.child("vertAlign").attr("val"); ok {
		f.vertAlign = v
	}
	return f
}

func toggle(n *node, current bool) bool {
	if n == nil {
		return current
	}
	v, ok := n.attr("val")
	return !ok || v == "1" || v == "true" || v == "on"
}

func hexColor(v string) string {
	if len(v) != 6 || v == "auto" {
		return ""
	}
	for _, c := range v {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return ""
		}
	}
	return "#" + v
}

func twips(n *node, names ...string) (float64, bool) {
	for _, name := range names {
		if v, ok := n.attr(name); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return f / 20, true
			}
		}
	}
	return 0, false
}

// Convert reads a DOCX file.
func Convert(r io.ReaderAt, size int64) ([]richtext.Para, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, msg.New("not a DOCX file: {error}", "error", err)
	}
	open := func(name string) (*node, error) {
		f, err := zr.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return parseXML(f)
	}

	doc, err := open("word/document.xml")
	if err != nil {
		return nil, fmt.Errorf("word/document.xml: %w", err)
	}

	defaults := runFormat{sizePt: 11}
	if styles, err := open("word/styles.xml"); err == nil {
		defaults = defaults.apply(styles.child("docDefaults").child("rPrDefault").child("rPr"))
		for _, s := range styles.children {
			if id, _ := s.attr("styleId"); s.name == "style" && id == "Normal" {
				defaults = defaults.apply(s.child("rPr"))
			}
		}
	}

	body := doc.child("body")
	if body == nil {
		return nil, msg.New("the content of the document is missing")
	}
	var paras []richtext.Para
	var walk func(n *node)
	walk = func(n *node) {
		for _, c := range n.children {
			switch c.name {
			case "p":
				paras = append(paras, paragraph(c, defaults))
			case "sectPr", "del":
			default:
				walk(c) // tables, content controls, …
			}
		}
	}
	walk(body)
	// Empty lines at the end are page filler.
	for len(paras) > 0 && len(paras[len(paras)-1].Runs) == 0 {
		paras = paras[:len(paras)-1]
	}
	return paras, nil
}

// ConvertBytes reads an in-memory DOCX file and returns it in the stored HTML format.
func ConvertBytes(b []byte) (string, error) {
	paras, err := Convert(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return "", err
	}
	return richtext.Render(paras), nil
}

func paragraph(p *node, defaults runFormat) richtext.Para {
	pPr := p.child("pPr")
	var para richtext.Para
	switch v, _ := pPr.child("jc").attr("val"); v {
	case "center":
		para.Align = "center"
	case "right", "end":
		para.Align = "right"
	case "both":
		para.Align = "justify"
	}
	// The paragraph mark's formatting decides the height of an empty line.
	para.Size = defaults.apply(pPr.child("rPr")).sizePt

	var runs func(n *node)
	runs = func(n *node) {
		for _, c := range n.children {
			switch c.name {
			case "r":
				para.Runs = append(para.Runs, run(c, defaults)...)
			case "pPr", "del", "p":
			default:
				runs(c) // hyperlinks, fields, insertions, smart tags
			}
		}
	}
	runs(p)
	return para
}

func run(r *node, defaults runFormat) []richtext.Run {
	f := defaults.apply(r.child("rPr"))
	format := richtext.Format{
		Size:      f.sizePt,
		Mono:      isMono(f.font),
		Bold:      f.bold,
		Italic:    f.italic,
		Underline: f.underline,
	}
	format.Voice, format.Color = voiceOf(f.color)
	if format.Mono && format.Voice != "" && format.Voice != "2" {
		// Colored chord lines (e.g. orange strumming arrows) are not sung: keep the color.
		format.Voice, format.Color = "", strings.ToLower(f.color)
	}

	var out []richtext.Run
	text := func(s string) {
		if n := len(out); n > 0 && !out[n-1].Break {
			out[n-1].Text += s
		} else {
			out = append(out, richtext.Run{Text: s, F: format})
		}
	}
	for _, c := range r.children {
		switch c.name {
		case "t":
			text(c.text)
		case "tab":
			text("\t")
		case "br", "cr":
			out = append(out, richtext.Run{Break: true})
		case "noBreakHyphen":
			text("\u2011")
		case "sym":
			if v, ok := c.attr("char"); ok {
				if cp, err := strconv.ParseInt(v, 16, 32); err == nil {
					if cp >= 0xF000 {
						cp -= 0xF000
					}
					if utf8.ValidRune(rune(cp)) {
						text(string(rune(cp)))
					}
				}
			}
		}
	}
	return out
}

func isMono(font string) bool {
	f := strings.ToLower(font)
	return strings.Contains(f, "consolas") || strings.Contains(f, "courier") || strings.Contains(f, "mono")
}

// voiceOf maps a DOCX text color to a voice or a color (richtext.VoiceForColor).
// Black/auto on white pages is the default text as well.
func voiceOf(color string) (voice, hex string) {
	if color == "" {
		return "", ""
	}
	r, _ := strconv.ParseUint(color[1:3], 16, 8)
	g, _ := strconv.ParseUint(color[3:5], 16, 8)
	b, _ := strconv.ParseUint(color[5:7], 16, 8)
	if r <= 0x30 && g <= 0x30 && b <= 0x30 {
		return "", ""
	}
	return richtext.VoiceForColor(color)
}
