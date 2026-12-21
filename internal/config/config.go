// Package config reads and writes a machine's settings (config.json) and knows the folders.
//
// Folders: $SEAMWALK_HOME, otherwise $XDG_CONFIG_HOME/seamwalk (settings, certificate, trust list) and
// $XDG_RUNTIME_DIR/seamwalk (the service's control socket). With SEAMWALK_HOME several nodes run side by side on one
// machine (demo, tests); then the control socket lives there too.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Default ports.
const (
	DefaultReleaseKey = 119 // KEY_PAUSE

	DefaultPort     = 4243 // own channel, tcp
	DefaultPairPort = 4244 // pairing, tcp
)

// Network modes.
const (
	NetLAN       = "lan"
	NetTailscale = "tailscale"
)

// Mic modes for dictation.
const (
	MicTarget = "target" // mic of the machine that has the mouse right now
	MicSeat   = "seat"   // mic of the seat machine
)

// MinClipBytes is the smallest allowed limit for a shared copy.
const MinClipBytes = 1 << 20

// validLang: empty, auto or a language code of two or three lowercase letters (whisper.cpp -l).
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

// Edge modes.
const (
	EdgeSeamless = "seamless"
	EdgeHold     = "hold"
	EdgeToggle   = "toggle"
	// EdgeLocked exists only for a single transition: closed, even with the key.
	EdgeLocked = "locked"
)

// ValidPeerEdge says whether kind works as the mode of a single transition ("" = like all).
func ValidPeerEdge(kind string) bool {
	switch kind {
	case "", EdgeSeamless, EdgeHold, EdgeToggle, EdgeLocked:
		return true
	}
	return false
}

// Values for dictation.lend_mic.
const (
	LendSeat = "seat"
	LendAll  = "all"
	LendOff  = "off"
)

// Dictation is the dictation settings.
type Dictation struct {
	Server  string `json:"server"`             // name of the transcription machine; empty = this machine
	Backend string `json:"backend"`            // whisper, superwhisper, fake
	Model   string `json:"model,omitempty"`    // path to the whisper.cpp model
	Mic     string `json:"mic"`                // target, seat or a machine name
	Lend    string `json:"lend_mic,omitempty"` // seat (default), all or off: who may record here
	// Lang is the language, e.g. de; empty = automatic. Without omitempty: otherwise a cleared field is left out on
	// save and becomes the default de again on the next load (fuzz finding 2026-12-21).
	Lang string `json:"language"`
}

// Config is config.json.
type Config struct {
	Name         string    `json:"name"`
	Port         int       `json:"port"`
	PairPort     int       `json:"pair_port"`
	Net          string    `json:"network"`
	Seat         bool      `json:"seat"` // the person sits here: mouse here at start, microphone for dictation.mic = seat of the controlled neighbors
	Edge         string    `json:"edge"`
	ClipMaxBytes int64     `json:"clipboard_max_bytes"`
	ClipSync     bool      `json:"clipboard"`
	Dictation    Dictation `json:"dictation"`
	Desktop      string    `json:"desktop,omitempty"` // empty = detect; otherwise hyprland, wlroots, kde, gnome, x11, fake
	Announce     bool      `json:"announce"`          // visible via mDNS (network lan only)
	SharedLock   bool      `json:"shared_lock"`       // when a neighbor locks, this one locks too
	Downloads    string    `json:"downloads,omitempty"`
	// ReleaseKey is the emergency brake: evdev code of the key that ends the visit while forwarding, instead of being
	// passed on (119 = Pause). 0 turns it off.
	ReleaseKey uint32 `json:"brake_key"`
	// ReleaseEsc: three Esc within one second end the visit like the brake key (for keyboards without Pause). Whoever
	// often presses Esc several times in a row turns it off.
	ReleaseEsc bool `json:"brake_esc"`
	// ArrangeLocked: other machines in the network may not rearrange this machine's transitions through the map.
	// A direct neighbor can still set its own transition to here (as before with seamwalk arrange).
	ArrangeLocked bool `json:"arrange_locked,omitempty"`
}

// Default returns the default settings for a machine called name.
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
		Dictation:    Dictation{Backend: "whisper", Mic: MicTarget, Lang: "auto"},
	}
}

// Dir returns the settings folder.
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

// RuntimeDir returns the folder for the control socket.
func RuntimeDir() (string, error) {
	if d := os.Getenv("SEAMWALK_HOME"); d != "" {
		return filepath.Join(d, "run"), nil
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "seamwalk"), nil
	}
	return "", errors.New("XDG_RUNTIME_DIR is not set")
}

// ControlSocket returns the path of the control socket.
func ControlSocket() (string, error) {
	d, err := RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "control.sock"), nil
}

// DownloadDir returns the target folder for received files.
func (c Config) DownloadDir() string {
	if c.Downloads != "" {
		return c.Downloads
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads", "seamwalk")
}

// Load reads config.json from dir. If it is missing, it is created with the machine name; if it has no "name" (or an
// empty one), the machine name is filled in and saved the same way, so a hand-written {"desktop":"fake"} works. An
// invalid value is named with the file.
func Load(dir string) (Config, error) {
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		c := Default(hostName())
		return c, Save(dir, c)
	}
	if err != nil {
		return Config{}, err
	}
	c := Default("")
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("%s is damaged (%s) – repair or delete it, then seamwalk creates it anew", path, jsonReason(err))
	}
	if strings.TrimSpace(c.Name) == "" {
		c.Name = hostName()
		if c.Validate() == nil {
			return c, Save(dir, c)
		}
	}
	if err := c.Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// hostName is the machine name a new config.json gets: the host name, cleaned.
func hostName() string {
	host, _ := os.Hostname()
	return SanitizeName(host)
}

// Save writes config.json.
func Save(dir string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	path := filepath.Join(dir, "config.json")
	tmp := path + ".new"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Validate checks the values.
func (c Config) Validate() error {
	if c.Name == "" || SanitizeName(c.Name) != c.Name {
		return fmt.Errorf("name %q: only a–z, 0–9 and hyphen", c.Name)
	}
	if c.Net != NetLAN && c.Net != NetTailscale {
		return fmt.Errorf("network %q: allowed are lan and tailscale", c.Net)
	}
	switch c.Edge {
	case EdgeSeamless, EdgeHold, EdgeToggle:
	default:
		return fmt.Errorf("edge %q: allowed are seamless, hold, toggle", c.Edge)
	}
	if c.ClipMaxBytes < MinClipBytes {
		return fmt.Errorf("clipboard_max_bytes %d: at least 1 MB (%d), otherwise every copy is refused", c.ClipMaxBytes, MinClipBytes)
	}
	if !validLang(c.Dictation.Lang) {
		return fmt.Errorf("dictation.language %q: two or three lowercase letters like de or en, auto or empty", c.Dictation.Lang)
	}
	switch c.Dictation.Lend {
	case "", LendSeat, LendAll, LendOff:
	default:
		return fmt.Errorf("dictation.lend_mic %q: allowed are seat, all, off", c.Dictation.Lend)
	}
	for _, p := range []int{c.Port, c.PairPort} {
		if p <= 0 || p > 65535 {
			return fmt.Errorf("port %d is invalid", p)
		}
	}
	if c.Port == c.PairPort {
		return fmt.Errorf("port and pair_port are both %d: channel and pairing need different ports", c.Port)
	}
	return nil
}

// SanitizeName turns a host name into a machine name: lowercase, a–z, 0–9, hyphen.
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
		return "machine"
	}
	return out
}

// jsonReason turns a JSON error into a short reason.
func jsonReason(err error) string {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case strings.Contains(err.Error(), "unexpected end of JSON input"):
		return "the file stops in the middle"
	case errors.As(err, &se):
		return fmt.Sprintf("syntax error at byte %d", se.Offset)
	case errors.As(err, &te):
		return fmt.Sprintf("field %q has the wrong type", te.Field)
	}
	return err.Error()
}
