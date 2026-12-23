package docx

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/richtext"
)

const sheetDocument = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
  xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"
  xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"
  xmlns:v="urn:schemas-microsoft-com:vml">
  <w:body>
    <w:p><w:pPr><w:pStyle w:val="Head"/></w:pPr><w:r><w:t>Intro</w:t></w:r></w:p>
    <w:p><w:r><w:rPr><w:color w:val="1F3864"/></w:rPr><w:t>Strings</w:t></w:r><w:r><w:rPr><w:color w:val="00FFFF"/></w:rPr><w:t>Pad</w:t></w:r></w:p>
    <w:p><w:r><w:t>vor</w:t><w:drawing><wp:inline><wp:extent cx="2540000" cy="1270000"/><a:graphic><a:graphicData><pic:pic><pic:blipFill><a:blip r:embed="rId1"/><a:srcRect l="50000"/></pic:blipFill><pic:spPr><a:xfrm><a:ext cx="2540000" cy="1"/></a:xfrm></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing><w:t>nach</w:t></w:r></w:p>
    <w:p><w:r><w:pict><v:shape style="width:120pt;height:20pt"><v:imagedata r:id="rId2"/></v:shape></w:pict></w:r></w:p>
    <w:p><w:r><mc:AlternateContent><mc:Choice><w:drawing><wp:anchor><w:txbxContent><w:p><w:r><w:t>Box</w:t></w:r></w:p></w:txbxContent></wp:anchor></w:drawing></mc:Choice><mc:Fallback><w:pict><w:txbxContent><w:p><w:r><w:t>Box</w:t></w:r></w:p></w:txbxContent></w:pict></mc:Fallback></mc:AlternateContent></w:r></w:p>
    <w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="3"/></w:numPr></w:pPr><w:r><w:t>Orgel</w:t></w:r></w:p>
    <w:tbl><w:tr><w:tc><w:p><w:r><w:t>Am</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>F</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
    <w:sectPr><w:pgSz w:w="16838" w:h="11906"/><w:pgMar w:left="1440" w:right="1440"/></w:sectPr>
  </w:body>
</w:document>`

const sheetStyles = `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults>
  <w:style w:styleId="Base"><w:rPr><w:b/></w:rPr></w:style>
  <w:style w:styleId="Head"><w:basedOn w:val="Base"/><w:rPr><w:sz w:val="40"/></w:rPr></w:style>
</w:styles>`

const sheetRels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Target="media/a.png"/><Relationship Id="rId2" Target="media/b.emf"/></Relationships>`

func TestConvertSheet(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 10, 4))
	img.Set(9, 0, color.White)
	var buf bytes.Buffer
	png.Encode(&buf, img)
	s, err := ConvertSheet(makeDocx(t, map[string]string{"word/document.xml": sheetDocument, "word/styles.xml": sheetStyles,
		"word/_rels/document.xml.rels": sheetRels, "word/media/a.png": buf.String(), "word/media/b.emf": "\x01\x00\x00\x00emf"}))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Landscape || len(s.Images) != 1 {
		t.Fatalf("landscape %v, %d images", s.Landscape, len(s.Images))
	}
	html := richtext.Render(s.Paras)
	for hash, data := range s.Images {
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != 5 || cfg.Height != 4 {
			t.Errorf("not cropped: %v %v", cfg, err)
		}
		html = strings.ReplaceAll(html, hash, "HASH")
	}
	want := `<p data-size="20"><span data-size="20" data-b="1">Intro</span></p>` +
		`<p data-size="12"><span data-color="` + readableColor("#1F3864") + `" data-size="12">Strings</span><span data-color="#00ffff" data-size="12">Pad</span></p>` +
		`<p data-size="12"><span data-size="12">vor</span><img data-img="HASH" data-w="200"><span data-size="12">nach</span></p>` +
		`<p data-size="12"><br></p>` +
		`<p data-size="12"><br></p><p data-size="12"><span data-size="12">Box</span></p>` +
		`<p data-size="12"><span data-size="12">• Orgel</span></p>` +
		`<p data-size="12"><span data-size="12">Am</span>` + "\t" + `<span data-size="12">F</span></p>`
	if html != want {
		t.Errorf("got\n%s\nwant\n%s", html, want)
	}
	notes := ""
	for _, n := range s.Notes {
		notes += n.Error() + "|"
	}
	if !strings.Contains(notes, "1 image(s) in the format EMF are missing") || len(s.Notes) != 4 {
		t.Errorf("notes: %s", notes)
	}
}

func TestReadableColor(t *testing.T) {
	for in, want := range map[string]string{"": "", "#000000": "", "#404040": "", "#FFFFFF": "", "#FF9900": "#ff9900"} {
		if got := readableColor(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	if got := readableColor("#00007f"); got <= "#50" {
		t.Errorf("dark blue stays dark: %s", got)
	}
}
