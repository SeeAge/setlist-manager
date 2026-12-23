// Package msg holds the messages the app shows to the user. The server writes them in English and keeps the
// parameters apart from the text, so the app can translate them: the English text is the key in the catalogs of
// the app (ui/js/lang).
package msg

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// Message is an error or a note for the user.
type Message struct {
	Text   string // with placeholders: "unknown singer {name}"
	Params map[string]any
	kind   error
}

// New makes a message. params are pairs of name and value: New("unknown singer {name}", "name", name).
func New(text string, params ...any) *Message {
	m := &Message{Text: text, Params: map[string]any{}}
	for i := 0; i+1 < len(params); i += 2 {
		m.Params[params[i].(string)] = params[i+1]
	}
	return m
}

// Of makes the message a special case of kind: errors.Is(m, kind) holds.
func (m *Message) Of(kind error) *Message {
	m.kind = kind
	return m
}

func (m *Message) Unwrap() error { return m.kind }

var placeholder = regexp.MustCompile(`\{\w+\}`)

// Error is the English text.
func (m *Message) Error() string {
	return placeholder.ReplaceAllStringFunc(m.Text, func(p string) string {
		if v, ok := m.Params[p[1:len(p)-1]]; ok {
			return fmt.Sprint(v)
		}
		return p
	})
}

// MarshalJSON gives {"message": …, "params": …} for serverText in ui/js/i18n.js.
func (m *Message) MarshalJSON() ([]byte, error) {
	params := map[string]any{}
	for name, v := range m.Params {
		if err, ok := v.(error); ok {
			if v = err.Error(); From(err) != nil {
				v = From(err)
			}
		}
		params[name] = v
	}
	return json.Marshal(struct {
		Message string         `json:"message"`
		Params  map[string]any `json:"params"`
	}{m.Text, params})
}

// From returns the message in err if it is all that err says, otherwise nil.
func From(err error) *Message {
	var m *Message
	if errors.As(err, &m) && m.Error() == err.Error() {
		return m
	}
	return nil
}
