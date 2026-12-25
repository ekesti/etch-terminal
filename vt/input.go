package vt

// Mod is a bitmask of keyboard/mouse modifier keys.
type Mod uint16

const (
	ModShift Mod = 1 << iota
	ModAlt
	ModCtrl
	ModMeta
	ModSuper
	ModHyper
	ModCapsLock
	ModNumLock
	ModScrollLock
)

// Has reports whether all bits in m are present.
func (mods Mod) Has(m Mod) bool { return mods&m == m }

// KeyCode identifies a keyboard key (either a printable Unicode rune or a
// special non-printable key constant).
type KeyCode rune

// Special key codes (values in the private/extended range beyond Unicode).
const (
	KeyBackspace KeyCode = 0x7f
	KeyTab       KeyCode = '\t'
	KeyEnter     KeyCode = '\r'
	KeyEscape    KeyCode = 0x1b
	KeySpace     KeyCode = ' '

	keySpecialBase KeyCode = 0x110000

	KeyUp KeyCode = keySpecialBase + iota
	KeyDown
	KeyRight
	KeyLeft
	KeyBegin
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDown
	KeyInsert
	KeyDelete

	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	KeyF13
	KeyF14
	KeyF15
	KeyF16
	KeyF17
	KeyF18
	KeyF19
	KeyF20
	KeyF21
	KeyF22
	KeyF23
	KeyF24

	KeyKp0
	KeyKp1
	KeyKp2
	KeyKp3
	KeyKp4
	KeyKp5
	KeyKp6
	KeyKp7
	KeyKp8
	KeyKp9
	KeyKpDecimal
	KeyKpDivide
	KeyKpMultiply
	KeyKpMinus
	KeyKpPlus
	KeyKpEnter
	KeyKpEqual
	KeyKpComma
	KeyKpUp
	KeyKpDown
	KeyKpLeft
	KeyKpRight
	KeyKpPgUp
	KeyKpPgDown
	KeyKpHome
	KeyKpEnd
	KeyKpInsert
	KeyKpDelete
	KeyKpBegin
)

// KeyEvent describes a keyboard press, repeat, or release event.
type KeyEvent struct {
	// Code is the base/unshifted key code (e.g. 'a', '1', KeyEnter, KeyUp).
	Code KeyCode
	// Text is the resolved Unicode text produced by the keystroke, if any.
	Text string
	// Mod holds the active modifier keys.
	Mod Mod
	// ShiftedCode is the shifted character for Kitty keyboard disambiguation.
	ShiftedCode rune
	// BaseCode is the base layout key code for Kitty keyboard disambiguation.
	BaseCode rune
	// Repeat is true for auto-repeated keystrokes.
	Repeat bool
	// Release is true for key-up events (used by Kitty keyboard protocol).
	Release bool
}

// MouseAction identifies the kind of mouse event.
type MouseAction uint8

const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
	MouseWheel
)

// MouseButton identifies which mouse button or wheel direction triggered an event.
type MouseButton uint8

const (
	MouseNone MouseButton = iota
	MouseLeft
	MouseMiddle
	MouseRight
	MouseWheelUp
	MouseWheelDown
	MouseWheelLeft
	MouseWheelRight
	MouseBackward
	MouseForward
)

// MouseEvent describes a terminal mouse event in 0-based viewport cell coords.
type MouseEvent struct {
	Action MouseAction
	Button MouseButton
	Col    int
	Row    int
	Mod    Mod
}
