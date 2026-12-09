package keymap

import "github.com/gdamore/tcell/v2"

// Key is a structure that represents a key that can be bound
// to an command
type Key struct {
	Code tcell.Key // Special character codes.
	Char rune      // used when the key represents a single ascii char like "a" or "2".
}

func (k Key) String() string {
	if k.Char == ' ' {
		return "<Space>"
	}

	if k.Char != 0 {
		return string(k.Char)
	}

	if desc, ok := tcell.KeyNames[k.Code]; ok {
		return "<" + desc + ">"
	}
	return ""
}

// Matches reports whether event is this key.
func (k Key) Matches(event *tcell.EventKey) bool {
	if event.Key() == tcell.KeyRune {
		return k.Char == event.Rune()
	}
	return k.Code == event.Key()
}
