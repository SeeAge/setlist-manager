package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"
)

const document = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:background w:color="000000"/>
  <w:body>
    <w:p>
      <w:pPr><w:spacing w:after="0" w:line="276" w:lineRule="auto"/></w:pPr>
      <w:r><w:rPr><w:rFonts w:ascii="Consolas"/><w:b w:val="1"/><w:color w:val="ffffff"/><w:sz w:val="40"/></w:rPr><w:t xml:space="preserve">| G | Am |</w:t><w:tab/></w:r>
      <w:r><w:rPr><w:rFonts w:ascii="Consolas"/><w:b/><w:color w:val="ff9900"/><w:sz w:val="40"/><w:highlight w:val="yellow"/></w:rPr><w:t>↓↑</w:t></w:r>
    </w:p>
    <w:p><w:pPr><w:rPr><w:sz w:val="40"/></w:rPr></w:pPr></w:p>
    <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:hyperlink><w:r><w:rPr><w:i/><w:color w:val="00FFFF"/></w:rPr><w:t>Line &lt;one&gt;</w:t><w:br/><w:t>two</w:t></w:r></w:hyperlink></w:p>
    <w:p><w:del><w:r><w:t>deleted</w:t></w:r></w:del><w:r><w:rPr><w:color w:val="00ff00"/></w:rPr><w:t>whoohooo</w:t></w:r></w:p>
    <w:tbl><w:tr><w:tc><w:p><w:r><w:t>in table</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
    <w:p/>
    <w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:left="1440" w:right="1440"/></w:sectPr>
  </w:body>
</w:document>`

const styles = `<?xml version="1.0" encoding="UTF-8"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Arial"/><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults>
</w:styles>`

func makeDocx(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestConvert(t *testing.T) {
	got, err := ConvertBytes(makeDocx(t, map[string]string{"word/document.xml": document, "word/styles.xml": styles}))
	if err != nil {
		t.Fatal(err)
	}
	want := `<p data-size="11"><span data-size="20" data-font="mono" data-b="1">| G | Am |` + "\t" + `</span>` +
		`<span data-color="#ff9900" data-size="20" data-font="mono" data-b="1">↓↑</span></p>` +
		`<p data-size="20"><br></p>` +
		`<p data-align="center" data-size="11"><span data-voice="2" data-size="11" data-i="1">Line &lt;one&gt;</span><br>` +
		`<span data-voice="2" data-size="11" data-i="1">two</span></p>` +
		`<p data-size="11"><span data-voice="duet" data-size="11">whoohooo</span></p>` +
		`<p data-size="11"><span data-size="11">in table</span></p>`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestConvertRejectsNonDocx(t *testing.T) {
	if _, err := ConvertBytes([]byte("not a zip")); err == nil {
		t.Error("expected error")
	}
	if _, err := ConvertBytes(makeDocx(t, map[string]string{"other.xml": "<a/>"})); err == nil {
		t.Error("expected error for missing document.xml")
	}
}

func TestVoiceOf(t *testing.T) {
	for color, want := range map[string]string{
		"#ffffff": "", "#000000": "", "#00ffff": "2", "#00ff00": "duet", "#ff00ff": "all", "#ff66ff": "all",
		"#ffa500": "audience", "#ff9900": "audience", "#ffff00": "cue", "#ff0000": "#ff0000", "#9933ff": "#9933ff",
	} {
		v, c := voiceOf(color)
		if got := v + c; got != want {
			t.Errorf("voiceOf(%s) = %q, want %q", color, got, want)
		}
	}
}

func TestConvertRejectsExtremeXML(t *testing.T) {
	const start, end = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`, `</w:body></w:document>`
	for name, content := range map[string]string{
		"nested": strings.Repeat("<a>", 100_000) + strings.Repeat("</a>", 100_000),
		"many":   strings.Repeat("<a/>", maxElements),
	} {
		b := makeDocx(t, map[string]string{"word/document.xml": start + content + end})
		if _, err := ConvertSheet(b); !errors.Is(err, errTooComplex) {
			t.Errorf("%s: sheet: %v", name, err)
		}
		if _, err := ConvertBytes(b); !errors.Is(err, errTooComplex) {
			t.Errorf("%s: lyrics: %v", name, err)
		}
	}
}
