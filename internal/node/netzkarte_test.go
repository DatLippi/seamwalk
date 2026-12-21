package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/netz"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/wire"
)

// chain baut a – b – c in einer Reihe (b rechts von a, c rechts von b) und lässt alle zweimal pingen, damit jeder das
// ganze Netz kennt.
func chain(t *testing.T, mutB func(*config.Config)) (a, b, c *testNode) {
	t.Helper()
	a = start(t, "rechner-a", true, nil, nil)
	b = start(t, "rechner-b", false, nil, mutB)
	c = start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Right)
	link(b, c, trust.Right)
	gossip(a, b, c)
	return a, b, c
}

func gossip(ns ...*testNode) {
	for i := 0; i < 2; i++ {
		for _, n := range ns {
			n.n.PingAll(context.Background())
		}
	}
}

func posOf(m netz.Map) map[string]netz.Pos {
	out := map[string]netz.Pos{}
	for _, n := range m.Nodes {
		out[n.Name] = n.Pos
	}
	return out
}

func TestNetSeesMachineBehindNeighbour(t *testing.T) {
	a, _, _ := chain(t, nil)
	p := posOf(netz.Layout("rechner-a", a.n.NetEntries()))
	if p["rechner-c"] != (netz.Pos{X: 2, Y: 0}) {
		t.Fatalf("a sieht c nicht hinter b: %+v", p)
	}
	st := a.n.Status()
	if len(st.Net) != 3 || st.Net[0].Origin != "rechner-a" {
		t.Fatalf("Status trägt das Netz nicht: %+v", st.Net)
	}
}

func TestMoveOtherMachineOverMap(t *testing.T) {
	a, b, c := chain(t, nil)
	// a stellt c unter b: ein Übergang, an dem a nicht beteiligt ist; der Auftrag geht über b.
	res, err := a.n.ApplyLayout(context.Background(), map[string]netz.Pos{"rechner-a": {X: 0}, "rechner-b": {X: 1}, "rechner-c": {X: 1, Y: 1}}, nil)
	if err != nil || len(res.Failed) != 0 || len(res.Done) != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if p, _ := b.n.store.Get("rechner-c"); p.Side != trust.Bottom || p.Away {
		t.Fatalf("b sieht c: %+v", p)
	}
	if p, _ := c.n.store.Get("rechner-b"); p.Side != trust.Top || p.Away {
		t.Fatalf("c sieht b: %+v", p)
	}
	gossip(a, b, c)
	if err := netz.Fits(a.n.NetEntries(), map[string]netz.Pos{"rechner-a": {X: 0}, "rechner-b": {X: 1}, "rechner-c": {X: 1, Y: 1}}); err != nil {
		t.Fatalf("a sieht danach nicht die neue Lage: %v", err)
	}
}

func TestMoveAwayParksTransition(t *testing.T) {
	a, b, c := chain(t, nil)
	up(b, c)
	if !b.n.sideOpen(input.Right) {
		t.Fatal("vorher: Übergang b → c sollte offen sein")
	}
	// c zwei Felder weiter rechts: berührt b nicht mehr, die Kopplung bleibt, der Übergang ist zu.
	res, err := a.n.ApplyLayout(context.Background(), map[string]netz.Pos{"rechner-a": {X: 0}, "rechner-b": {X: 1}, "rechner-c": {X: 3}}, nil)
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	pb, _ := b.n.store.Get("rechner-c")
	pc, _ := c.n.store.Get("rechner-b")
	if !pb.Away || !pc.Away {
		t.Fatalf("nicht abseits: b=%+v c=%+v", pb, pc)
	}
	if b.n.sideOpen(input.Right) || c.n.sideOpen(input.Left) {
		t.Fatal("abseits, aber der Übergang ist offen")
	}
	// Zurückziehen öffnet ihn wieder.
	if res, err := a.n.ApplyLayout(context.Background(), map[string]netz.Pos{"rechner-a": {X: 0}, "rechner-b": {X: 1}, "rechner-c": {X: 2}}, nil); err != nil || len(res.Failed) != 0 {
		t.Fatalf("zurück: res=%+v err=%v", res, err)
	}
	if p, _ := b.n.store.Get("rechner-c"); p.Away {
		t.Fatal("zurückgezogen, aber noch abseits")
	}
}

func TestArrangeLockedRefusesOrders(t *testing.T) {
	a, b, c := chain(t, func(c *config.Config) { c.ArrangeLocked = true })
	// Ob der Auftrag an b selbst geht oder über c (das andere Ende, das b dann „anordnen“ schickt): b lehnt ab, und c
	// nimmt seine Änderung zurück.
	res, err := a.n.ApplyLayout(context.Background(), map[string]netz.Pos{"rechner-a": {X: 0}, "rechner-b": {X: 1}, "rechner-c": {X: 1, Y: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0], "abgeschaltet") {
		t.Fatalf("nicht abgelehnt: %+v", res)
	}
	if p, _ := b.n.store.Get("rechner-c"); p.Side != trust.Right {
		t.Fatalf("b trotz Sperre umgestellt: %+v", p)
	}
	if p, _ := c.n.store.Get("rechner-b"); p.Side != trust.Left {
		t.Fatalf("c hat seine Änderung nicht zurückgenommen: %+v", p)
	}
	// Ein direkter Befehl auf c (seamwalk anordnen) bleibt erlaubt.
	if err := c.n.Arrange(context.Background(), "rechner-b", trust.Top, ""); err != nil {
		t.Fatalf("direktes Anordnen trotz Sperre abgelehnt: %v", err)
	}
}

// Auch wenn der Rechner mit der Karte selbst ein Ende ist, kommt die Änderung „von der Karte“: Ein gesperrter
// Nachbar lehnt sie ab, und hier bleibt nichts halb geändert.
func TestArrangeLockedRefusesMapOfDirectNeighbour(t *testing.T) {
	a, b, _ := chain(t, func(c *config.Config) { c.ArrangeLocked = true })
	res, err := a.n.ApplyLayout(context.Background(), map[string]netz.Pos{"rechner-a": {X: 0}, "rechner-b": {X: 0, Y: 1}, "rechner-c": {X: 1, Y: 1}}, []string{"rechner-b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) == 0 || !strings.Contains(strings.Join(res.Failed, " "), "abgeschaltet") {
		t.Fatalf("nicht abgelehnt: %+v", res)
	}
	if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Left {
		t.Fatalf("b trotz Sperre umgestellt: %+v", p)
	}
	if p, _ := a.n.store.Get("rechner-b"); p.Side != trust.Right {
		t.Fatalf("a hat seine Änderung nicht zurückgenommen: %+v", p)
	}
}

func TestOrderNeedsPairedPartnerAndValidInput(t *testing.T) {
	a, b, _ := chain(t, nil)
	pb, _ := a.n.store.Get("rechner-b")
	cl := channel.NewClient(a.id, a.n.store)
	call := func(meta map[string]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, err := cl.Call(ctx, pb, "netzauftrag", meta, nil, 0, 1<<10)
		return err
	}
	base := func() map[string]string {
		return map[string]string{"ziel": "rechner-b", "mit": "rechner-x", "seite": "oben", "drueben": "unten", "ttl": "3"}
	}
	if err := call(base()); err == nil || !strings.Contains(err.Error(), "nicht gekoppelt") {
		t.Fatalf("Auftrag mit ungekoppeltem Partner: %v", err)
	}
	for k, c := range map[string][2]string{"ttl": {"99", "Stationen"}, "seite": {"quer", "quer"}, "ziel": {"../x", "ungültiger Auftrag"}, "mit": {"rechner-b", "ungültiger Auftrag"}} {
		m := base()
		m["mit"] = "rechner-c"
		m[k] = c[0]
		if err := call(m); err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s=%s: %v, erwartet eine Ablehnung mit %q", k, c[0], err, c[1])
		}
	}
	m0 := base()
	m0["mit"], m0["von"] = "rechner-c", "../x"
	if err := call(m0); err == nil || !strings.Contains(err.Error(), "ungültiger Auftrag") {
		t.Errorf("ungültiger Ursprung angenommen: %v", err)
	}
	// Ein Auftrag für einen Rechner, den b nicht erreicht, endet mit einer Meldung statt im Kreis.
	m := base()
	m["ziel"], m["mit"] = "rechner-z", "rechner-c"
	if err := call(m); err == nil || !strings.Contains(err.Error(), "nicht erreichbar") {
		t.Fatalf("Auftrag ohne Weg: %v", err)
	}
	_ = b
}

// Die Bremse wirkt im Empfang des Auftrags, vor jeder Prüfung: Auch ungültige Aufträge zählen.
func TestOrderHandlerBrakesSender(t *testing.T) {
	a, _, _ := chain(t, nil)
	pb, _ := a.n.store.Get("rechner-b")
	cl := channel.NewClient(a.id, a.n.store)
	bad := map[string]string{"ziel": "rechner-b", "mit": "rechner-c", "seite": "oben", "drueben": "unten", "ttl": "99"}
	var last error
	for i := 0; i <= orderBurst; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, _, last = cl.Call(ctx, pb, "netzauftrag", bad, nil, 0, 1<<10)
		cancel()
		if i < orderBurst && (last == nil || strings.Contains(last.Error(), "zu viele")) {
			t.Fatalf("Auftrag %d: %v", i, last)
		}
	}
	if last == nil || !strings.Contains(last.Error(), "zu viele Aufträge") {
		t.Fatalf("Auftrag über der Grenze: %v", last)
	}
}

func TestOrderBrakePerSender(t *testing.T) {
	br := newBrakes()
	now := time.Unix(100, 0)
	br.now = func() time.Time { return now }
	for i := 0; i < orderBurst; i++ {
		if !br.allowN("netzauftrag", "rechner-a", orderBurst, orderWindow) {
			t.Fatalf("Auftrag %d gebremst", i)
		}
	}
	if br.allowN("netzauftrag", "rechner-a", orderBurst, orderWindow) {
		t.Fatal("Auftrag über der Grenze angenommen")
	}
	if !br.allowN("netzauftrag", "rechner-b", orderBurst, orderWindow) {
		t.Fatal("anderer Absender gebremst")
	}
	now = now.Add(orderWindow)
	if !br.allowN("netzauftrag", "rechner-a", orderBurst, orderWindow) {
		t.Fatal("nach dem Fenster weiter gebremst")
	}
}

func TestAwayDriftIsAdoptedWhenNewer(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Right)
	up(a, b)
	// b war aus, als a den Übergang abseits stellte: a trägt es ein, b übernimmt es beim nächsten Ping.
	now := time.Now().UnixMilli()
	a.n.store.SetLink("rechner-b", trust.Right, "", now, true, false)
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("rechner-a"); !p.Away {
		t.Fatal("b hat das neuere „abseits“ nicht übernommen")
	}
}

func TestNetChangeSpreadsWithoutWaitingForTick(t *testing.T) {
	a, b, c := chain(t, nil)
	_ = b
	// a stellt b nach unten (Befehl auf a); c hört davon über b, ohne auf den 15-s-Takt zu warten.
	if err := a.n.Arrange(context.Background(), "rechner-b", trust.Bottom, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range c.n.net.Entries() {
			if e.Origin == "rechner-a" && len(e.Links) == 1 && e.Links[0].Side == trust.Bottom {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("c kennt die neue Lage von a nicht: %+v", c.n.net.Entries())
}

// Abseits gilt auch eingehend: Ein Nachbar, der „abseits“ nicht kennt (seamwalk 0.4.0 und älter) und seine Kante
// offen hält, kommt mit der Maus nicht herein. Simuliert durch einen Eintritt direkt über den Eingabekanal.
func TestAwayRefusesIncomingVisit(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	enter := func() {
		pb, _ := a.n.store.Get("rechner-b")
		conn, err := a.n.client.Stream(context.Background(), pb, "eingabe", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		if err := wire.Write(conn, wire.Frame{Type: wire.TEnter, Event: input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.n.store.Update("rechner-a", func(p *trust.Peer) { p.Away = true }); err != nil {
		t.Fatal(err)
	}
	b.n.Reload()
	enter()
	time.Sleep(300 * time.Millisecond)
	if got := receivingFrom(b); got != "" {
		t.Fatalf("B nimmt einen Besuch von %q an, obwohl A dort abseits steht", got)
	}
	// Gegenprobe: ohne abseits kommt derselbe Eintritt an.
	if err := b.n.store.Update("rechner-a", func(p *trust.Peer) { p.Away = false }); err != nil {
		t.Fatal(err)
	}
	b.n.Reload()
	enter()
	waitUntil(t, "Besuch von A ohne abseits", func() bool { return receivingFrom(b) == "rechner-a" })
}

// „von“ ist nur die Angabe einer Station: Nennt rechner-a bei rechner-b einen fremden Ursprung (rechner-q) bis zur
// Grenze, bekommt rechner-c mit demselben Ursprung trotzdem keine Bremse (Runde 1 des Richters, F6).
func TestOriginBrakeCountsPerStation(t *testing.T) {
	a, b, c := chain(t, nil)
	pb, _ := a.n.store.Get("rechner-b")
	order := map[string]string{"ziel": "rechner-b", "mit": "rechner-z", "seite": "oben", "drueben": "unten", "ttl": "2", "von": "rechner-q"}
	call := func(from *testNode) error {
		cl := channel.NewClient(from.id, from.n.store)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, err := cl.Call(ctx, pb, "netzauftrag", order, nil, 0, 1<<10)
		return err
	}
	for i := 0; i < orderBurst; i++ {
		if err := call(a); err == nil || !strings.Contains(err.Error(), "nicht gekoppelt") {
			t.Fatalf("Auftrag %d von a: %v", i, err)
		}
	}
	if err := call(c); err == nil || strings.Contains(err.Error(), "zu viele") {
		t.Fatalf("c wird gebremst, weil a den Ursprung rechner-q verbraucht hat: %v", err)
	}
	_ = b
}

// Ist das andere Ende eines entfernten Übergangs aus, trägt der erreichbare Rechner den Auftrag ein, und die Karte
// sagt es als Hinweis statt als Erfolg (Richter Runde 2, F1).
func TestOrderToOffMachineSaysSo(t *testing.T) {
	a, b, c := chain(t, nil)
	c.stop()
	time.Sleep(200 * time.Millisecond)
	res, err := a.n.ApplyLayout(context.Background(), map[string]netz.Pos{"rechner-a": {X: 0}, "rechner-b": {X: 1}, "rechner-c": {X: 1, Y: 1}}, []string{"rechner-c"})
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "Auf rechner-b eingetragen") || !strings.Contains(res.Notes[0], "rechner-c ist gerade nicht erreichbar") {
		t.Fatalf("kein Hinweis auf den ausgeschalteten Rechner: %+v", res)
	}
	if p, _ := b.n.store.Get("rechner-c"); p.Side != trust.Bottom {
		t.Fatalf("b hat den Auftrag nicht eingetragen: %+v", p)
	}
}

// Hardware-Test O830: Ist das erste Ende des Auftrags aus (hier a, Auftrag über b), trägt das andere Ende ihn ein,
// und die Karte bekommt den gelben Hinweis statt des Fehlers „a ist von b aus nicht erreichbar“.
func TestOrderWhoseFirstEndIsOffSaysSo(t *testing.T) {
	a, b, c := chain(t, nil)
	a.stop()
	time.Sleep(200 * time.Millisecond)
	res, err := c.n.ApplyLayout(context.Background(), map[string]netz.Pos{"rechner-a": {X: 1, Y: 1}, "rechner-b": {X: 1}, "rechner-c": {X: 2}}, []string{"rechner-a"})
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "Auf rechner-b eingetragen") || !strings.Contains(res.Notes[0], "rechner-a ist gerade nicht erreichbar") {
		t.Fatalf("kein Hinweis auf den ausgeschalteten Rechner: %+v", res)
	}
	if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Bottom {
		t.Fatalf("b hat den Auftrag nicht eingetragen: %+v", p)
	}
}

// O831: Ein Dritter stellt per Karte um, während der gesperrte Rechner aus ist; das andere Ende trägt es ein. Beim
// Seitenabgleich danach übernimmt der gesperrte Rechner die Kartenänderung nicht, und das andere Ende erfährt es.
func TestArrangeLockedIgnoresMapDriftFromNeighbour(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(a *testNode, now int64)
	}{
		{"seite", func(a *testNode, now int64) { a.n.store.SetLink("rechner-b", trust.Bottom, "", now, false, true) }},
		{"abseits", func(a *testNode, now int64) { a.n.store.SetLink("rechner-b", trust.Right, "", now, true, true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := start(t, "rechner-a", true, nil, nil)
			b := start(t, "rechner-b", false, nil, func(c *config.Config) { c.ArrangeLocked = true })
			link(a, b, trust.Right)
			up(a, b)
			tc.set(a, time.Now().UnixMilli())
			b.n.PingAll(context.Background())
			if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Left || p.Away {
				t.Fatalf("gesperrter Rechner hat die Kartenänderung übernommen: %+v", p)
			}
			if d := driftOf(b, "rechner-a"); !strings.Contains(d, "gesperrt") {
				t.Fatalf("kein Hinweis auf dem gesperrten Rechner: %q", d)
			}
			a.n.PingAll(context.Background())
			if d := driftOf(a, "rechner-b"); !strings.Contains(d, "nicht übernehmen") {
				t.Fatalf("das andere Ende erfährt die Ablehnung nicht: %q", d)
			}
		})
	}
	// Ein Befehl (nicht von der Karte) gilt weiter auch auf dem gesperrten Rechner.
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, func(c *config.Config) { c.ArrangeLocked = true })
	link(a, b, trust.Right)
	up(a, b)
	a.n.store.SetLink("rechner-b", trust.Bottom, "", time.Now().UnixMilli(), false, false)
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Top {
		t.Fatalf("Befehl nicht übernommen: %+v", p)
	}
}

func driftOf(n *testNode, peer string) string {
	n.n.mu.Lock()
	defer n.n.mu.Unlock()
	return n.n.drift[peer]
}
