// Package term holds the key type the TUI works with and ANSI-aware text measurement.
package term

type Code int

const (
	KRune Code = iota
	KEnter
	KTab
	KBackTab
	KBackspace
	KDelete
	KEsc
	KUp
	KDown
	KLeft
	KRight
	KHome
	KEnd
	KPgUp
	KPgDn
	KCtrl // Rune holds the letter, e.g. Ctrl+S → {KCtrl, 's'}
)

type Key struct {
	Code Code
	Rune rune
}

func (k Key) Is(r rune) bool     { return k.Code == KRune && k.Rune == r }
func (k Key) IsCtrl(r rune) bool { return k.Code == KCtrl && k.Rune == r }
