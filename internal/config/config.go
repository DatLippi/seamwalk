// Package config liest und schreibt die Einstellungen eines Rechners (config.json) und kennt die Ordner.
//
// Ordner: $SEAMWALK_HOME, sonst $XDG_CONFIG_HOME/seamwalk (Einstellungen, Zertifikat, Vertrauensliste) und
// $XDG_RUNTIME_DIR/seamwalk (Steuer-Socket des Dienstes). Mit SEAMWALK_HOME laufen mehrere Knoten auf einem
// Rechner nebeneinander (Vorführung, Tests); dann liegt auch der Steuer-Socket dort.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Standard-Ports.
const (
	DefaultReleaseKey = 119 // KEY_PAUSE

	DefaultPort     = 4243 // eigener Kanal, tcp
	DefaultPairPort = 4244 // Kopplung, tcp
)

// Netzmodi.
const (
	NetLAN       = "lan"
	NetTailscale = "tailscale"
)

// Mikro-Modi fürs Diktat.
const (
	MicTarget = "ziel"  // Mikro des Rechners, der gerade die Maus hat
	MicSeat   = "platz" // Mikro des Platz-Rechners
)

// MinClipBytes ist die kleinste erlaubte Grenze für eine geteilte Kopie.
const MinClipBytes = 1 << 20

// validLang: leer, auto oder ein Sprachkürzel aus zwei oder drei Kleinbuchstaben (whisper.cpp -l).
func validLang(l string) bool {
	if l == "" || l == "auto" {
		return true
	}
	if len(l) < 2 || len(l) > 3 {
		return false
	}
	for _, r := range l {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

// Kantenmodi.
const (
	EdgeSeamless = "nahtlos"
	EdgeHold     = "halten"
	EdgeToggle   = "umschalten"
	// EdgeLocked gibt es nur für einen einzelnen Übergang: zu, auch mit Taste.
	EdgeLocked = "gesperrt"
)

// ValidPeerEdge sagt, ob kind als Modus für einen einzelnen Übergang taugt ("" = wie alle).
func ValidPeerEdge(kind string) bool {
	switch kind {
	case "", EdgeSeamless, EdgeHold, EdgeToggle, EdgeLocked:
		return true
	}
	return false
}

// Werte für diktat.mikro_verleihen.
const (
	LendSeat = "platz"
	LendAll  = "alle"
	LendOff  = "aus"
)

// Dictation sind die Diktat-Einstellungen.
type Dictation struct {
	Server  string `json:"server"`                    // Name des Transkriptions-Rechners; leer = dieser Rechner
	Backend string `json:"backend"`                   // whisper, superwhisper, fake
	Model   string `json:"modell,omitempty"`          // Pfad zum whisper.cpp-Modell
	Mic     string `json:"mikro"`                     // ziel, platz oder Rechnername
	Lend    string `json:"mikro_verleihen,omitempty"` // platz (Standard), alle oder aus: wer hier aufnehmen darf
	// Lang ist die Sprache, z. B. de; leer = automatisch. Ohne omitempty: Sonst wird ein geleertes Feld beim
	// Speichern weggelassen und beim nächsten Laden wieder zur Vorgabe de (Fuzz-Fund 2026-12-21).
	Lang string `json:"sprache"`
}

// Config ist config.json.
type Config struct {
	Name         string    `json:"name"`
	Port         int       `json:"port"`
	PairPort     int       `json:"kopplungs_port"`
	Net          string    `json:"netz"`
	Seat         bool      `json:"platz"` // hier sitzt man: Maus beim Start hier, Mikrofon für diktat.mikro = platz der gesteuerten Nachbarn
	Edge         string    `json:"kante"`
	ClipMaxBytes int64     `json:"zwischenablage_max_bytes"`
	ClipSync     bool      `json:"zwischenablage"`
	Dictation    Dictation `json:"diktat"`
	Desktop      string    `json:"desktop,omitempty"` // leer = erkennen; sonst hyprland, wlroots, kde, gnome, x11, fake
	Announce     bool      `json:"im_netz_melden"`    // per mDNS sichtbar (nur Netz lan)
	SharedLock   bool      `json:"sperre_gemeinsam"`  // sperrt ein Nachbar, sperrt dieser mit
	Downloads    string    `json:"downloads,omitempty"`
	// ReleaseKey ist die Notbremse: evdev-Code der Taste, die beim Weitergeben den Besuch beendet, statt weitergereicht
	// zu werden (119 = Pause). 0 schaltet sie ab.
	ReleaseKey uint32 `json:"notbremse_taste"`
	// ReleaseEsc: dreimal Esc binnen einer Sekunde beendet den Besuch wie die Notbremse-Taste (für Tastaturen ohne
	// Pause). Wer Esc oft mehrfach hintereinander drückt, schaltet es ab.
	ReleaseEsc bool `json:"notbremse_esc"`
	// ArrangeLocked: Andere Rechner im Netz dürfen die Übergänge dieses Rechners nicht über die Karte umstellen.
	// Ein direkter Nachbar kann seinen eigenen Übergang hierher trotzdem setzen (wie bisher mit seamwalk anordnen).
	ArrangeLocked bool `json:"anordnung_sperren,omitempty"`
}

// Default liefert die Standard-Einstellungen für einen Rechner namens name.
func Default(name string) Config {
	return Config{
		Name:         name,
		Port:         DefaultPort,
		PairPort:     DefaultPairPort,
		Net:          NetLAN,
		Edge:         EdgeSeamless,
		ClipMaxBytes: 20 << 20,
		ClipSync:     true,
		Announce:     true,
		SharedLock:   true,
		ReleaseKey:   DefaultReleaseKey,
		ReleaseEsc:   true,
		Dictation:    Dictation{Backend: "whisper", Mic: MicTarget, Lang: "de"},
	}
}

// Dir liefert den Einstellungsordner.
func Dir() (string, error) {
	if d := os.Getenv("SEAMWALK_HOME"); d != "" {
		return d, nil
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "seamwalk"), nil
}

// RuntimeDir liefert den Ordner für den Steuer-Socket.
func RuntimeDir() (string, error) {
	if d := os.Getenv("SEAMWALK_HOME"); d != "" {
		return filepath.Join(d, "run"), nil
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "seamwalk"), nil
	}
	return "", errors.New("XDG_RUNTIME_DIR ist nicht gesetzt")
}

// ControlSocket liefert den Pfad des Steuer-Sockets.
func ControlSocket() (string, error) {
	d, err := RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "steuer.sock"), nil
}

// DownloadDir liefert den Zielordner für empfangene Dateien.
func (c Config) DownloadDir() string {
	if c.Downloads != "" {
		return c.Downloads
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads", "seamwalk")
}

// Load liest config.json aus dir. Fehlt sie, wird sie mit dem Rechnernamen angelegt.
func Load(dir string) (Config, error) {
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		host, _ := os.Hostname()
		c := Default(SanitizeName(host))
		return c, Save(dir, c)
	}
	if err != nil {
		return Config{}, err
	}
	c := Default("")
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("%s ist beschädigt (%s) – reparieren oder löschen, dann legt seamwalk sie neu an", path, jsonReason(err))
	}
	return c, c.Validate()
}

// Save schreibt config.json.
func Save(dir string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	path := filepath.Join(dir, "config.json")
	tmp := path + ".neu"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Validate prüft die Werte.
func (c Config) Validate() error {
	if c.Name == "" || SanitizeName(c.Name) != c.Name {
		return fmt.Errorf("Rechnername %q: nur a–z, 0–9 und Bindestrich", c.Name)
	}
	if c.Net != NetLAN && c.Net != NetTailscale {
		return fmt.Errorf("netz %q: erlaubt sind lan und tailscale", c.Net)
	}
	switch c.Edge {
	case EdgeSeamless, EdgeHold, EdgeToggle:
	default:
		return fmt.Errorf("kante %q: erlaubt sind nahtlos, halten, umschalten", c.Edge)
	}
	if c.ClipMaxBytes < MinClipBytes {
		return fmt.Errorf("zwischenablage_max_bytes %d: mindestens 1 MB (%d), sonst wird jede Kopie abgewiesen", c.ClipMaxBytes, MinClipBytes)
	}
	if !validLang(c.Dictation.Lang) {
		return fmt.Errorf("diktat.sprache %q: zwei oder drei Kleinbuchstaben wie de oder en, auto oder leer", c.Dictation.Lang)
	}
	switch c.Dictation.Lend {
	case "", LendSeat, LendAll, LendOff:
	default:
		return fmt.Errorf("diktat.mikro_verleihen %q: erlaubt sind platz, alle, aus", c.Dictation.Lend)
	}
	for _, p := range []int{c.Port, c.PairPort} {
		if p <= 0 || p > 65535 {
			return fmt.Errorf("Port %d ungültig", p)
		}
	}
	if c.Port == c.PairPort {
		return fmt.Errorf("port und kopplungs_port sind beide %d: Kanal und Koppeln brauchen verschiedene Ports", c.Port)
	}
	return nil
}

// SanitizeName macht aus einem Hostnamen einen Rechnernamen: klein, a–z, 0–9, Bindestrich.
func SanitizeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexByte(s, '.'); i > 0 {
		s = s[:i]
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		case r == '_' || r == ' ':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "rechner"
	}
	return out
}

// jsonReason macht aus einem JSON-Fehler einen kurzen deutschen Grund.
func jsonReason(err error) string {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case strings.Contains(err.Error(), "unexpected end of JSON input"):
		return "die Datei bricht mitten ab"
	case errors.As(err, &se):
		return fmt.Sprintf("Syntaxfehler bei Byte %d", se.Offset)
	case errors.As(err, &te):
		return fmt.Sprintf("Feld %q hat den falschen Typ", te.Field)
	}
	return err.Error()
}
