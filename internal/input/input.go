// Package input fängt Maus und Tastatur dieses Rechners ab und spielt Eingaben eines anderen Rechners ein.
//
// Ein Backend gehört zu einem Desktop (heute: Wayland mit wlroots-Protokollen, etwa Hyprland). Der Kern kennt nur
// diese Schnittstelle. Das Backend kennt keine Nachbarn und keine Kantenmodi: Es meldet, wo der Zeiger einen Rand
// berührt, fängt auf Befehl ab und spielt auf Befehl ein. Wer die Maus hat, entscheidet der Kern.
//
// Ablauf Weitergabe: Rechner A hat an der rechten Kante einen Streifen im Modus EdgeGrab. Berührt der Zeiger ihn,
// fängt das Backend sofort ab und meldet Cross. Danach kommen Bewegung, Tasten, Modifier, Maustasten und Scrollen als
// Ereignisse. Rechner B bekommt Warp(Left, frac) und spielt Inject ein; sein linker Streifen steht im Modus EdgeWatch
// und meldet Cross, wenn der Zeiger den Rand erreicht. Daraufhin ruft A Ungrab(Right, frac) auf.
package input

import "fmt"

// Side ist eine Bildschirmkante.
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
		return "links"
	case Right:
		return "rechts"
	case Top:
		return "oben"
	case Bottom:
		return "unten"
	}
	return fmt.Sprintf("Kante(%d)", int(s))
}

// Opposite ist die gegenüberliegende Kante: Wer rechts hinausgeht, kommt drüben links hinein.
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

// EdgeKind sagt, was ein Randstreifen tut.
type EdgeKind int

const (
	// EdgeOff: kein Streifen, der Zeiger läuft ungehindert am Rand entlang.
	EdgeOff EdgeKind = iota
	// EdgeGrab: Berührt der Zeiger den Streifen, fängt das Backend ab und meldet Cross.
	EdgeGrab
	// EdgeWatch: Der Streifen meldet Cross, fängt aber nicht ab (Rückweg auf dem Empfänger).
	EdgeWatch
)

// Kind unterscheidet die Ereignisse.
type Kind int

const (
	// Cross: Der Zeiger hat einen Streifen berührt (Side, Frac). Bei EdgeGrab ist bereits abgefangen.
	Cross Kind = iota
	// Move: relative Bewegung ohne Beschleunigung (DX, DY), nur während des Abfangens.
	Move
	// Key: Taste (Code als evdev-Code, State 1 gedrückt, 0 losgelassen).
	Key
	// Mods: Stand der Modifier (Depressed, Latched, Locked, Group).
	Mods
	// Button: Maustaste (Code evdev, State).
	Button
	// Axis: Scrollrad (AxisID 0 senkrecht, 1 waagerecht; Value).
	Axis
	// Lost: Der Compositor hat das Abfangen beendet (Sperre oder Tastaturfokus verloren).
	Lost
)

// Event ist eine Eingabe oder ein Randereignis. Nur die Felder zur jeweiligen Kind sind belegt.
type Event struct {
	Kind   Kind
	Side   Side    // Cross
	Frac   float64 // Cross: Anteil entlang der Kante, 0 bis 1
	DX     float64 // Move
	DY     float64
	Code   uint32    // Key, Button
	State  uint32    // Key, Button
	Mods   [4]uint32 // Mods: depressed, latched, locked, group
	AxisID uint32    // Axis
	Value  float64   // Axis
}

// Backend verbindet den Kern mit dem Desktop.
type Backend interface {
	// SetEdges legt fest, welche Kanten einen Streifen haben. Nicht genannte Kanten sind EdgeOff.
	SetEdges(kinds map[Side]EdgeKind) error
	// Events liefert Cross, Lost und, solange abgefangen wird, die Eingaben. Wird beim Schließen geschlossen.
	Events() <-chan Event
	// Ungrab gibt das Abfangen frei und setzt den Zeiger bei side an Anteil frac knapp in den Bildschirm.
	Ungrab(side Side, frac float64) error
	// Warp setzt den Zeiger knapp hinter die Kante side bei Anteil frac (Eintritt auf dem Empfänger).
	Warp(side Side, frac float64) error
	// Inject spielt Move, Key, Mods, Button oder Axis ein.
	Inject(Event) error
	// Close beendet das Backend; ein laufendes Abfangen wird freigegeben.
	Close() error
}

// Keymapper ist ein Backend, das die Tastaturbelegung tauschen kann. Der Sender schickt seine Belegung mit, der
// Empfänger spielt die Tasten des Besuchs damit ein: So tippt die Tastatur drüben wie hier, auch bei verschiedenen
// Belegungen (AltGr, Layout-Wechsel). Modifier-Masken gehören immer zu der Belegung, aus der sie stammen.
type Keymapper interface {
	// Keymap ist die eigene Belegung als XKB-Text; nil, wenn unbekannt.
	Keymap() []byte
	// UseKeymap spielt ab jetzt mit km ein; nil stellt die eigene Belegung wieder her. Bei einem Fehler (etwa eine
	// fremde Belegung, die die Prüfung nicht besteht) gilt weiter die bisherige.
	UseKeymap(km []byte) error
}
