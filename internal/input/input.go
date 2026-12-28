// Package input captures the mouse and keyboard of this machine and injects input from another machine.
//
// A backend belongs to one desktop (today: Wayland with wlroots protocols, such as Hyprland). The core knows only
// this interface. The backend knows no neighbors and no edge modes: it reports where the pointer touches an edge,
// captures on command and injects on command. The core decides who has the mouse.
//
// Handover: machine A has a strip in mode EdgeGrab at its right edge. When the pointer touches it, the backend
// captures at once and reports Cross. Then motion, keys, modifiers, mouse buttons and scrolling follow as events.
// Machine B gets Warp(Left, frac) and injects with Inject; its left strip is in mode EdgeWatch and reports Cross
// when the pointer reaches the edge. A then calls Ungrab(Right, frac).
package input

import "fmt"

// Side is a screen edge.
type Side int

const (
	Left Side = iota
	Right
	Top
	Bottom
)

func (s Side) String() string {
	switch s {
	case Left:
		return "left"
	case Right:
		return "right"
	case Top:
		return "top"
	case Bottom:
		return "bottom"
	}
	return fmt.Sprintf("edge(%d)", int(s))
}

// Opposite is the facing edge: whoever leaves on the right comes in on the left over there.
func (s Side) Opposite() Side {
	switch s {
	case Left:
		return Right
	case Right:
		return Left
	case Top:
		return Bottom
	}
	return Top
}

// EdgeKind says what an edge strip does.
type EdgeKind int

const (
	// EdgeOff: no strip, the pointer runs along the edge unhindered.
	EdgeOff EdgeKind = iota
	// EdgeGrab: when the pointer touches the strip, the backend captures and reports Cross.
	EdgeGrab
	// EdgeWatch: the strip reports Cross but does not capture (the way back on the receiver).
	EdgeWatch
)

// Kind tells the events apart.
type Kind int

const (
	// Cross: the pointer touched a strip (Side, Frac). With EdgeGrab it is already captured.
	Cross Kind = iota
	// Move: relative motion without acceleration (DX, DY), only while capturing.
	Move
	// Key: a key (Code as evdev code, State 1 pressed, 0 released).
	Key
	// Mods: state of the modifiers (Depressed, Latched, Locked, Group).
	Mods
	// Button: a mouse button (Code evdev, State).
	Button
	// Axis: scroll wheel (AxisID 0 vertical, 1 horizontal; Value).
	Axis
	// Lost: the capture is over (lock, keyboard focus lost, the desktop's own shortcut). It may also follow an Ungrab.
	Lost
)

// Event is an input or an edge event. Only the fields for its Kind are set.
type Event struct {
	Kind   Kind
	Side   Side    // Cross
	Frac   float64 // Cross: share along the edge, 0 to 1
	Watch  bool    // Cross: from an EdgeWatch strip, so nothing is captured
	DX     float64 // Move
	DY     float64
	Code   uint32    // Key, Button
	State  uint32    // Key, Button
	Mods   [4]uint32 // Mods: depressed, latched, locked, group
	AxisID uint32    // Axis
	Value  float64   // Axis
}

// Backend connects the core with the desktop.
type Backend interface {
	// SetEdges sets which edges have a strip. Edges not named are EdgeOff.
	SetEdges(kinds map[Side]EdgeKind) error
	// Events delivers Cross, Lost and, while capturing, the input. It is closed on Close.
	Events() <-chan Event
	// Ungrab releases the capture and puts the pointer just inside the screen at side, at share frac.
	Ungrab(side Side, frac float64) error
	// Warp puts the pointer just past the edge side at share frac (entry on the receiver).
	Warp(side Side, frac float64) error
	// Inject injects Move, Key, Mods, Button or Axis.
	Inject(Event) error
	// Close ends the backend; a running capture is released.
	Close() error
}

// KeymapSource is a backend that knows the own keyboard layout, so that it can travel with a visit.
type KeymapSource interface {
	// Keymap is the own keymap as XKB text; nil if unknown.
	Keymap() []byte
}

// Keymapper is a backend that can also swap the keyboard layout. The sender sends its keymap along, the receiver injects
// the visit's keys with it: so the keyboard types over there as it does here, also with different keymaps (AltGr,
// layout switching). Modifier masks always belong to the keymap they come from.
type Keymapper interface {
	KeymapSource
	// UseKeymap injects with km from now on; nil restores the own keymap. On an error (such as a foreign keymap that
	// fails the check) the previous one stays in effect.
	UseKeymap(km []byte) error
}

// Consent says whether the desktop still wants a yes from the user before the mouse may cross.
type Consent string

const (
	// ConsentNone: nothing to ask.
	ConsentNone Consent = ""
	// ConsentNeeded: nobody agreed yet, or the desktop was told no; Ask starts it.
	ConsentNeeded Consent = "needed"
	// ConsentAsking: the desktop shows its dialog.
	ConsentAsking Consent = "asking"
)

// Asker is a Readier whose desktop asks the user in dialogs of its own. It asks only after Ask, so that seamwalk can
// explain the dialogs before they appear.
type Asker interface {
	Readier
	Consent() Consent
	// Ask lets the desktop ask now, and from then on at every start if it has to. Without need it does nothing.
	Ask()
}

// Readier is a backend that needs the user's consent or loses its access for a while (desktop portals, lock screen).
// While it is not ready, Warp and Inject return an error.
type Readier interface {
	// Ready says whether the mouse can cross in both directions right now; otherwise why not, in one sentence.
	Ready() (ok bool, why string)
	// ReadyChanged delivers a signal after a change; several changes may come as one.
	ReadyChanged() <-chan struct{}
}
