package main

import (
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
)

func fpx(b string) string { return strings.TrimSuffix(strings.Repeat(b+":", 32), ":") }

// Der Nabel a hat b links. Ein dritter Rechner c, der sich auf a ebenfalls links einordnen würde (er schlägt
// „rechts“ vor und steht damit links von a), wird abgelehnt – mit dem Flag, das passt.
func TestWaitingSideRefusesTakenSide(t *testing.T) {
	st := trust.Memory()
	if err := st.Add(trust.Peer{Name: "b", Fingerprint: fpx("bb"), Addr: "10.0.0.2", Side: trust.Left}); err != nil {
		t.Fatal(err)
	}
	e := &env{cfg: config.Default("a"), store: st}
	check := pairCheck(e, false)
	err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc"), Side: string(trust.Right)}) // c: „a steht rechts von mir“
	if err == nil || !strings.Contains(err.Error(), "auf a liegt b schon links") || !strings.Contains(err.Error(), "--seite") {
		t.Fatalf("Kollision nicht abgelehnt: %v", err)
	}
	// Freie Seite: a steht oben von c, also steht c unten von a.
	if err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc"), Side: string(trust.Top)}); err != nil {
		t.Fatalf("freie Seite abgelehnt: %v", err)
	}
	// Der Rechner b selbst darf neu koppeln (--ersetzen / gleicher Name auf derselben Seite).
	if err := check(pairing.Hello{Name: "b", Fingerprint: fpx("bb"), Side: string(trust.Right)}); err != nil {
		t.Fatalf("b gegen sich selbst abgelehnt: %v", err)
	}
	// Die beitretende Seite (Hello ohne Seite) wird nicht nach einer Seite gefragt.
	if err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc")}); err != nil {
		t.Fatalf("Hello ohne Seite: %v", err)
	}
}

// Ein neu installierter Rechner unter bekanntem Namen wird ohne Ersetzen abgelehnt. Der Hinweis nennt im Terminal den
// Befehl, in der Oberfläche den Schalter (ohne Terminal-Befehl); mit Ersetzen geht er durch.
func TestReplaceHintFitsWhereThePersonIs(t *testing.T) {
	st := trust.Memory()
	if err := st.Add(trust.Peer{Name: "b", Fingerprint: fpx("bb"), Addr: "10.0.0.2", Side: trust.Left}); err != nil {
		t.Fatal(err)
	}
	neu := pairing.Hello{Name: "b", Fingerprint: fpx("cc")}
	e := &env{cfg: config.Default("a"), store: st}
	if err := pairCheck(e, false)(neu); err == nil || !strings.Contains(err.Error(), "seamwalk koppeln --ersetzen") {
		t.Fatalf("Terminal: %v", err)
	}
	e.viaGUI = true
	err := pairCheck(e, false)(neu)
	if err == nil || strings.Contains(err.Error(), "`") || strings.Contains(err.Error(), "seamwalk koppeln") ||
		!strings.Contains(err.Error(), "„gleichnamigen, früher gekoppelten Rechner ersetzen“") {
		t.Fatalf("Oberfläche: %v", err)
	}
	if err := pairCheck(e, true)(neu); err != nil {
		t.Fatalf("mit Ersetzen abgelehnt: %v", err)
	}
}
