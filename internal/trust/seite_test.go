package trust

// An einer Kante steht höchstens ein Nachbar: Add, Update und SetSide prüfen es unter der Dateisperre, und eine
// unbekannte Seite in peers.json lässt das Laden scheitern.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddRefusesOccupiedSide(t *testing.T) {
	s := Memory()
	if err := s.Add(Peer{Name: "rechner-b", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatal(err)
	}
	var taken *SideTakenError
	if err := s.Add(Peer{Name: "rechner-c", Fingerprint: fp("cc"), Side: Left}); !errors.As(err, &taken) || taken.Holder != "rechner-b" {
		t.Fatalf("zweiter Nachbar links: %v", err)
	}
	if _, ok := s.Get("rechner-c"); ok {
		t.Fatal("rechner-c trotz belegter Seite eingetragen")
	}
	// Derselbe Rechner darf neu koppeln, auch unter neuem Namen, und behält seine Seite.
	if err := s.Add(Peer{Name: "rechner-b", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatalf("neu koppeln: %v", err)
	}
	if err := s.Add(Peer{Name: "buero", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatalf("umbenannt: %v", err)
	}
	if err := s.Add(Peer{Name: "rechner-d", Fingerprint: fp("dd"), Side: "x"}); err == nil {
		t.Fatal("unbekannte Seite angenommen")
	}
}

// Zwei Prozesse mit eigenem Stand (Dienst und Befehl): Der zweite sieht die Kante noch frei, darf sie aber nicht
// belegen, weil die Prüfung unter der Dateisperre gegen die Datei läuft.
func TestStaleStoreCannotPutSecondNeighbourOnSide(t *testing.T) {
	dir := t.TempDir()
	dienst, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Peer{{Name: "rechner-b", Fingerprint: fp("bb"), Side: Left}, {Name: "rechner-c", Fingerprint: fp("cc"), Side: Right}} {
		if err := dienst.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	befehl, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := dienst.SetSide("rechner-b", Top, "", 1); err != nil {
		t.Fatal(err)
	}
	var taken *SideTakenError
	if err := befehl.SetSide("rechner-c", Top, "", 2); !errors.As(err, &taken) {
		t.Fatalf("zweiter Nachbar oben: %v", err)
	}
	if err := befehl.Update("rechner-c", func(p *Peer) { p.Side = Top }); !errors.As(err, &taken) {
		t.Fatalf("Update auf belegte Seite: %v", err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := again.Get("rechner-c"); p.Side != Right {
		t.Fatalf("rechner-c steht jetzt %q, erwartet rechts", p.Side)
	}
	// Die eigene Seite neu setzen und andere Felder ändern geht weiter.
	if err := dienst.SetSide("rechner-b", Top, Left, 3); err != nil {
		t.Fatal(err)
	}
	if err := befehl.Update("rechner-c", func(p *Peer) { p.Addr = "192.0.2.3" }); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRefusesUnknownSide(t *testing.T) {
	dir := t.TempDir()
	data := `[{"name":"rechner-b","fingerabdruck":"` + fp("ab") + `","adresse":"192.0.2.2","port":4243,"seite":"x"}]`
	if err := os.WriteFile(filepath.Join(dir, "peers.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "Seite von") {
		t.Fatalf("unbekannte Seite geladen: %v", err)
	}
}
