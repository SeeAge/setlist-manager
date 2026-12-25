package richtext

import "testing"

func TestSanitizeKeepsFormatAndDropsTheRest(t *testing.T) {
	in := `<p data-align="center" onclick="x()"><span data-voice="2" data-size="20" style="color:red">Hallo</span>` +
		`<span data-voice="2" data-size="20"> Welt</span><script>alert(1)</script><img src=x onerror=alert(1)>` +
		`<a href="javascript:alert(1)">Link</a></p>` +
		`<div><span data-color="#FF9900" data-font="mono" data-b="1">↓↑</span>&lt;b&gt;</div>` +
		`<p><br></p><p>a<br>b</p>`
	got, err := Sanitize(in)
	if err != nil {
		t.Fatal(err)
	}
	want := `<p data-align="center"><span data-voice="2" data-size="20">Hallo Welt</span>Link</p>` +
		`<p><span data-color="#ff9900" data-font="mono" data-b="1">↓↑</span>&lt;b&gt;</p>` +
		`<p><br></p><p>a<br>b</p>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestSanitizeIsStable(t *testing.T) {
	in := `<p data-size="20"><span data-voice="bg" data-i="1">\tooh</span><br><br></p><b>bold</b> text`
	once, _ := Sanitize(in)
	twice, _ := Sanitize(once)
	if once != twice {
		t.Errorf("not stable:\n%s\n%s", once, twice)
	}
	if once != `<p data-size="20"><span data-voice="bg" data-i="1">\tooh</span><br><br></p><p><span data-b="1">bold</span> text</p>` {
		t.Errorf("got %s", once)
	}
}

func TestInvalidValuesAreDropped(t *testing.T) {
	got, _ := Sanitize(`<p data-align="evil"><span data-voice="3" data-color="red;x" data-size="9999">x</span></p>`)
	if got != `<p>x</p>` {
		t.Errorf("got %s", got)
	}
}

func TestVoiceOneIsDefault(t *testing.T) {
	got, _ := Sanitize(`<span data-voice="1">a</span>b`)
	if got != `<p>ab</p>` {
		t.Errorf("got %s", got)
	}
}

func TestVoices(t *testing.T) {
	in := `<p><span data-voice="duet">a</span><span data-voice="p12">b</span><span data-voice="multi">c</span>` +
		`<span data-voice="p0">d</span><span data-voice="pX">e</span><span data-voice="cue">f</span></p>`
	got, _ := Sanitize(in)
	want := `<p><span data-voice="duet">a</span><span data-voice="p12">b</span><span data-voice="multi">c</span>de<span data-voice="cue">f</span></p>`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestPlainText(t *testing.T) {
	got, err := PlainText(`<p data-size="20"><span data-voice="2">Erste</span> Zeile<br>zweite &amp; mehr</p><p></p><p>Refrain</p><p></p>`)
	if want := "Erste Zeile\nzweite & mehr\n\nRefrain"; err != nil || got != want {
		t.Errorf("%q, want %q (%v)", got, want, err)
	}
}
