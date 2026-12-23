package msg

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestMessage(t *testing.T) {
	kind := New("not found")
	m := New("the song “{title}” is used in {n} setlists {x}", "title", "Lichter {n}", "n", 2).Of(kind)
	if want := "the song “Lichter {n}” is used in 2 setlists {x}"; m.Error() != want {
		t.Errorf("got %s", m)
	}
	if !errors.Is(m, kind) || errors.Is(kind, m) {
		t.Error("kind")
	}
	if From(m) != m || From(fmt.Errorf("more: %w", m)) != nil || From(errors.New("not found")) != nil {
		t.Error("From must only return a message that says everything")
	}
}

func TestJSON(t *testing.T) {
	got, err := json.Marshal(New("failed: {error}, {other}", "error", New("too long"), "other", errors.New("EOF")))
	want := `{"message":"failed: {error}, {other}","params":{"error":{"message":"too long","params":{}},"other":"EOF"}}`
	if err != nil || string(got) != want {
		t.Errorf("got %s %v", got, err)
	}
}
