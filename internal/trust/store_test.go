package trust

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fp(b string) string { return strings.TrimSuffix(strings.Repeat(b+":", 32), ":") }

// Ein zweiter Rechner unter einem vergebenen Namen verdrängt den ersten nicht.
func TestNameTakenKeepsFirst(t *testing.T) {
	s := Memory()
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("aa")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("bb")}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("zweiter laptop: %v", err)
	}
	if p, _ := s.Get("laptop"); p.Fingerprint != fp("aa") {
		t.Fatal("erster Rechner verdrängt")
	}
	// Derselbe Rechner darf neu koppeln und den Namen wechseln.
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("aa"), Addr: "198.51.100.7"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "buero", Fingerprint: fp("aa")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("laptop"); ok || len(s.List()) != 1 {
		t.Fatalf("Umbenennung: %+v", s.List())
	}
}

func TestPeerNameChecked(t *testing.T) {
	for _, n := range []string{"", "a b", "../x", "Laptop", "-x", "x-", strings.Repeat("a", 64)} {
		if err := Memory().Add(Peer{Name: n, Fingerprint: fp("aa")}); err == nil {
			t.Errorf("Name %q angenommen", n)
		}
	}
}

// Zwei Prozesse mit eigenem Stand: Speichert der eine nach einem alten Stand, holt er einen inzwischen vom anderen
// entkoppelten Rechner nicht zurück, und der andere erfährt beim Neulesen, wer weg ist.
func TestStaleStoreDoesNotRestoreRemovedPeer(t *testing.T) {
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
	befehl, err := Open(dir) // z. B. `seamwalk entkoppeln`
	if err != nil {
		t.Fatal(err)
	}
	if err := befehl.Remove("rechner-b"); err != nil {
		t.Fatal(err)
	}
	// Der Dienst hat noch den alten Stand und schreibt etwas anderes.
	if err := dienst.Update("rechner-c", func(p *Peer) { p.Addr = "192.0.2.3" }); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("rechner-b"); ok {
		t.Fatal("entkoppelter Rechner ist wieder in der Datei")
	}
	if p, _ := again.Get("rechner-c"); p.Addr != "192.0.2.3" {
		t.Fatalf("Änderung des Dienstes fehlt: %+v", p)
	}
	if g := dienst.TakeGone(); len(g) != 1 || g[0].Name != "rechner-b" {
		t.Fatalf("verschwunden: %+v", g)
	}
	if err := dienst.Update("rechner-b", func(p *Peer) {}); err == nil {
		t.Fatal("Update holt einen entkoppelten Rechner zurück")
	}
}

// Neu koppeln (gleicher Rechner, auch unter neuem Namen) behält den eigenen Modus des Übergangs.
func TestAddKeepsTransitionMode(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := fp("ab")
	if err := s.Add(Peer{Name: "rechner-b", Fingerprint: f, Addr: "192.0.2.2", Port: 4243, Side: Left, Edge: "gesperrt"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "rechner-b", Fingerprint: f, Addr: "192.0.2.3", Port: 4243, Side: Left}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Get("rechner-b"); p.Edge != "gesperrt" {
		t.Fatalf("nach dem Neukoppeln: %q", p.Edge)
	}
	if err := s.Add(Peer{Name: "rechner-neu", Fingerprint: f, Addr: "192.0.2.3", Port: 4243, Side: Left}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Get("rechner-neu"); p.Edge != "gesperrt" {
		t.Fatalf("nach dem Umbenennen: %q", p.Edge)
	}
}

// Eine ungültige Seite oder ein unbekannter Kantenmodus in peers.json bricht das Laden mit einer Meldung ab, die den
// Rechner nennt, statt still eine offene Kante zu ergeben; was in die Datei geht, muss beim Lesen wieder durchgehen
// (Audit 2026-12-20, S38).
func TestPeersFileRejectsInvalidSideAndEdge(t *testing.T) {
	bad := []struct{ entry, want string }{
		{`"seite":"x"`, "Seite von"},
		{`"seite":""`, "Seite von"},
		{`"seite":"links","kante":"Gesperrt"`, "Kantenmodus von"},
		{`"seite":"links","kante":"offen"`, "Kantenmodus von"},
		{`"seite":"links","seite_drueben":"quer"`, "Seite drüben von"},
	}
	for _, c := range bad {
		dir := t.TempDir()
		data := `[{"name":"rechner-b","fingerabdruck":"` + fp("ab") + `","adresse":"192.0.2.2","port":4243,` + c.entry + `}]`
		if err := os.WriteFile(filepath.Join(dir, "peers.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Open(dir)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "rechner-b") {
			t.Errorf("%s: %v", c.entry, err)
		}
	}
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "rechner-b", Fingerprint: fp("bb"), Side: "quer"}); err == nil {
		t.Error("ungültige Seite gespeichert")
	}
	if err := s.Add(Peer{Name: "rechner-b", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatal(err)
	}
	if err := s.Update("rechner-b", func(p *Peer) { p.Edge = "offen" }); err == nil {
		t.Error("unbekannter Kantenmodus gespeichert")
	}
	if _, err := Open(dir); err != nil {
		t.Fatalf("Datei nach abgelehnten Änderungen unlesbar: %v", err)
	}
	for _, e := range []string{"", "nahtlos", "halten", "umschalten", "gesperrt"} {
		if err := s.Update("rechner-b", func(p *Peer) { p.Edge = e }); err != nil {
			t.Errorf("Kantenmodus %q abgelehnt: %v", e, err)
		}
	}
}
