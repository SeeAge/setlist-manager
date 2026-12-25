// Package richtext defines the stored format of the lyrics and cleans HTML into it.
//
// Lyrics are stored as a small, semantic subset of HTML (datamodel/schema.sql, table lyrics):
//
//		<p data-align="center" data-size="20"><span data-voice="2" data-size="20" data-font="mono" data-b="1">Text</span><br></p>
//
//	  - p: one line/paragraph; data-align (center|right|justify), data-size = size of an empty line in pt
//	  - span attributes: data-voice (the band's color conventions, see Voices; the colors are
//	    configurable and come from the settings),
//	    data-color (#rrggbb, other colors such as orange strumming arrows), data-size (pt, relative to an
//	    A4 page width), data-font="mono" (chord font), data-b / data-i / data-u (bold, italic, underline)
//	  - text keeps tabs; br is a line break inside a paragraph
//	  - sheets for the keyboarder (SanitizeSheet) also have <img data-img="sha256" data-w="pt">
//
// Everything else is dropped by Sanitize, so stored lyrics can safely be shown with innerHTML.
package richtext

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// MaxLength limits stored lyrics (a long song is a few KB).
const MaxLength = 1 << 20

// Format of a run of text. The zero value is plain text in the default color (voice 1, white).
type Format struct {
	Voice     string  // "" or a voice (ValidVoice)
	Color     string  // "" or "#rrggbb"
	Size      float64 // pt, 0 = default
	Mono      bool
	Bold      bool
	Italic    bool
	Underline bool
}

// Run is text with one format, a line break or (only in sheets for the keyboarder) an image.
type Run struct {
	Text  string
	Break bool
	F     Format
	Image string  // SHA-256 (hex) of the image, stored in table sheet_image
	Width float64 // pt, width of the image; 0 = its natural size
}

// Para is one paragraph.
type Para struct {
	Align string  // "", "center", "right", "justify"
	Size  float64 // pt, height of an empty paragraph; 0 = default
	Runs  []Run
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Voices are the fixed voice keys of the color conventions.
// Mode "voices": 1 Hauptstimme, 2 Zweitstimme ("bg" = old name of 2), duet Duett, all Alle,
// audience Publikum, cue Anweisungen. Mode "persons": multi Mehrstimmig and p<person id>.
var Voices = []string{"1", "2", "duet", "all", "audience", "cue", "multi"}

var personVoiceRe = regexp.MustCompile(`^p[1-9][0-9]{0,8}$`)

// VoiceForColor maps a text color of old documents to the voice of the conventions:
// white/light gray = default text, cyan Zweitstimme, green Duett, pink/magenta Alle,
// orange Publikum, yellow Anweisungen. Other colors (e.g. red, which only means a person
// in the persons mode) are returned as color.
func VoiceForColor(color string) (voice, hex string) {
	if !colorRe.MatchString(color) {
		return "", ""
	}
	r, _ := strconv.ParseUint(color[1:3], 16, 8)
	g, _ := strconv.ParseUint(color[3:5], 16, 8)
	b, _ := strconv.ParseUint(color[5:7], 16, 8)
	switch {
	case r >= 0xd0 && g >= 0xd0 && b >= 0xd0:
		return "", ""
	case r <= 0x60 && g >= 0xc0 && b >= 0xc0:
		return "2", ""
	case r <= 0x80 && g >= 0xa0 && b <= 0x80:
		return "duet", ""
	case r >= 0xc0 && g <= 0x80 && b >= 0xa0:
		return "all", ""
	case r >= 0xd0 && g >= 0xd0 && b <= 0x60:
		return "cue", ""
	case r >= 0xd0 && g >= 0x60 && g <= 0xb8 && b <= 0x50:
		return "audience", ""
	}
	return "", strings.ToLower(color)
}

// MapColors turns colors of the conventions into voices (text imported before the
// conventions existed). Colored chord lines keep their color (e.g. orange strumming arrows).
// It reports whether anything changed.
func MapColors(paras []Para) bool {
	changed := false
	for i := range paras {
		for j := range paras[i].Runs {
			f := &paras[i].Runs[j].F
			if f.Color == "" || f.Mono {
				continue
			}
			if v, c := VoiceForColor(f.Color); c == "" {
				f.Voice, f.Color, changed = v, "", true
			}
		}
	}
	return changed
}

// ValidVoice reports whether v may be stored in data-voice.
func ValidVoice(v string) bool {
	if v == "bg" || personVoiceRe.MatchString(v) {
		return true
	}
	for _, k := range Voices {
		if v == k {
			return true
		}
	}
	return false
}
func validAlign(v string) bool { return v == "center" || v == "right" || v == "justify" }

func parseSize(v string) float64 {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 4 || f > 200 {
		return 0
	}
	return roundSize(f)
}

func roundSize(f float64) float64 { return float64(int(f*2+0.5)) / 2 }

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func (f Format) attrs() string {
	var b strings.Builder
	if ValidVoice(f.Voice) && f.Voice != "1" {
		fmt.Fprintf(&b, ` data-voice="%s"`, f.Voice)
	}
	if colorRe.MatchString(f.Color) {
		fmt.Fprintf(&b, ` data-color="%s"`, strings.ToLower(f.Color))
	}
	if f.Size > 0 {
		fmt.Fprintf(&b, ` data-size="%s"`, num(roundSize(f.Size)))
	}
	if f.Mono {
		b.WriteString(` data-font="mono"`)
	}
	if f.Bold {
		b.WriteString(` data-b="1"`)
	}
	if f.Italic {
		b.WriteString(` data-i="1"`)
	}
	if f.Underline {
		b.WriteString(` data-u="1"`)
	}
	return b.String()
}

// Render writes paragraphs in the stored format. Adjacent runs with the same format are merged.
func Render(paras []Para) string {
	var b strings.Builder
	for _, p := range paras {
		b.WriteString("<p")
		if validAlign(p.Align) {
			fmt.Fprintf(&b, ` data-align="%s"`, p.Align)
		}
		if p.Size > 0 {
			fmt.Fprintf(&b, ` data-size="%s"`, num(roundSize(p.Size)))
		}
		b.WriteString(">")
		runs := merge(p.Runs)
		for _, r := range runs {
			if r.Break {
				b.WriteString("<br>")
				continue
			}
			if r.Image != "" {
				fmt.Fprintf(&b, `<img data-img="%s"`, r.Image)
				if r.Width > 0 {
					fmt.Fprintf(&b, ` data-w="%s"`, num(roundSize(r.Width)))
				}
				b.WriteString(">")
				continue
			}
			a := r.F.attrs()
			if a == "" {
				b.WriteString(html.EscapeString(r.Text))
				continue
			}
			b.WriteString("<span" + a + ">" + html.EscapeString(r.Text) + "</span>")
		}
		// An empty paragraph, or one ending in a line break, needs a trailing <br> to keep its height.
		if len(runs) == 0 || runs[len(runs)-1].Break {
			b.WriteString("<br>")
		}
		b.WriteString("</p>")
	}
	return b.String()
}

func merge(runs []Run) []Run {
	var out []Run
	for _, r := range runs {
		if r.Image != "" {
			out = append(out, r)
			continue
		}
		if !r.Break && r.Text == "" {
			continue
		}
		if r.F.Voice == "1" {
			r.F.Voice = ""
		}
		if n := len(out); n > 0 && !r.Break && !out[n-1].Break && out[n-1].Image == "" && out[n-1].F == r.F {
			out[n-1].Text += r.Text
			continue
		}
		out = append(out, r)
	}
	return out
}

// Sanitize parses HTML (as sent by the editor) and returns it in the stored format.
// Unknown elements and attributes are dropped, their text is kept.
func Sanitize(s string) (string, error) {
	paras, err := Parse(s)
	if err != nil {
		return "", err
	}
	return Render(paras), nil
}

// sheetColors are the colors of voices in a text without voices, e.g. pasted from the lyrics.
var sheetColors = map[string]string{"2": "#00ffff", "bg": "#00ffff", "duet": "#00ff00", "all": "#ff66ff", "audience": "#ff9900", "cue": "#ffff00"}

// SanitizeSheet is Sanitize for the sheets of the keyboarder: images stay, voices become plain colors.
func SanitizeSheet(s string) (string, error) {
	paras, err := parse(s, true)
	if err != nil {
		return "", err
	}
	for i := range paras {
		for j := range paras[i].Runs {
			f := &paras[i].Runs[j].F
			if f.Voice != "" {
				f.Voice, f.Color = "", sheetColors[f.Voice]
			}
		}
	}
	return Render(paras), nil
}

// ImageRe finds the images in the stored format; group 1 is the hash.
var ImageRe = regexp.MustCompile(`<img data-img="([0-9a-f]{64})"`)

var imageHashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Parse reads HTML into paragraphs. Images are dropped.
func Parse(s string) ([]Para, error) { return parse(s, false) }

// PlainText returns the text of stored lyrics without any format, one line per paragraph or line break.
func PlainText(s string) (string, error) {
	paras, err := Parse(s)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for _, p := range paras {
		for _, r := range p.Runs {
			if r.Break {
				text.WriteByte('\n')
			}
			text.WriteString(r.Text)
		}
		text.WriteByte('\n')
	}
	return strings.TrimSpace(text.String()), nil
}

func parse(s string, images bool) ([]Para, error) {
	if len(s) > MaxLength {
		return nil, msg.New("the text is too long")
	}
	body := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := xhtml.ParseFragment(strings.NewReader(s), body)
	if err != nil {
		return nil, err
	}
	p := &parser{images: images}
	for _, n := range nodes {
		p.walk(n, Format{})
	}
	p.flush()
	return p.paras, nil
}

type parser struct {
	paras  []Para
	cur    *Para
	images bool
}

func (p *parser) para() *Para {
	if p.cur == nil {
		p.cur = &Para{}
	}
	return p.cur
}

func (p *parser) flush() {
	if p.cur != nil {
		p.paras = append(p.paras, *p.cur)
		p.cur = nil
	}
}

func attr(n *xhtml.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func (p *parser) walk(n *xhtml.Node, f Format) {
	switch n.Type {
	case xhtml.TextNode:
		text := strings.ReplaceAll(n.Data, "\r", "")
		for i, line := range strings.Split(text, "\n") {
			if i > 0 {
				p.para().Runs = append(p.para().Runs, Run{Break: true})
			}
			if line != "" {
				p.para().Runs = append(p.para().Runs, Run{Text: line, F: f})
			}
		}
		return
	case xhtml.ElementNode:
	default:
		return
	}

	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Template, atom.Iframe, atom.Object, atom.Noscript, atom.Head, atom.Title:
		return
	case atom.Br:
		p.para().Runs = append(p.para().Runs, Run{Break: true})
		return
	case atom.Img:
		if hash := attr(n, "data-img"); p.images && imageHashRe.MatchString(hash) {
			w, err := strconv.ParseFloat(attr(n, "data-w"), 64)
			if err != nil || !(w >= 4 && w <= 2000) {
				w = 0
			}
			p.para().Runs = append(p.para().Runs, Run{Image: hash, Width: w})
		}
		return
	case atom.B, atom.Strong:
		f.Bold = true
	case atom.I, atom.Em:
		f.Italic = true
	case atom.U:
		f.Underline = true
	case atom.Span:
		if v := attr(n, "data-voice"); ValidVoice(v) {
			f.Voice, f.Color = v, ""
		}
		if c := attr(n, "data-color"); colorRe.MatchString(c) {
			f.Color, f.Voice = strings.ToLower(c), ""
		}
		if s := parseSize(attr(n, "data-size")); s > 0 {
			f.Size = s
		}
		if attr(n, "data-font") == "mono" {
			f.Mono = true
		}
		if attr(n, "data-b") == "1" {
			f.Bold = true
		}
		if attr(n, "data-i") == "1" {
			f.Italic = true
		}
		if attr(n, "data-u") == "1" {
			f.Underline = true
		}
	case atom.P, atom.Div, atom.Li, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Blockquote, atom.Pre:
		p.flush()
		para := p.para()
		if a := attr(n, "data-align"); validAlign(a) {
			para.Align = a
		}
		para.Size = parseSize(attr(n, "data-size"))
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			p.walk(c, f)
		}
		// A trailing <br> only keeps an empty line visible in the browser; it is not content.
		if runs := p.cur.Runs; len(runs) > 0 && runs[len(runs)-1].Break {
			p.cur.Runs = runs[:len(runs)-1]
		}
		p.flush()
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		p.walk(c, f)
	}
}
