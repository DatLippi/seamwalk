package tray

// Fuzz-Ziel für die Methoden, die die Leiste über D-Bus ruft (dbusmenu: Event, EventGroup, GetLayout,
// GetGroupProperties, GetProperty, AboutToShow; StatusNotifierItem: Activate, Scroll), direkt aufgerufen ohne echten
// Bus. Jeder Prozess auf dem Sitzungsbus kann sie mit beliebigen Werten rufen. Ohne -fuzz läuft es nur mit dem
// Saat-Korpus. Länger laufen lassen:
//
//	go test -run '^$' -fuzz '^FuzzMenuEvent$' -fuzztime 10m ./internal/tray/

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// badRuns zählt Aktionen, die nie laufen dürfen (ausgegraut oder Trenner). Sie laufen in einer eigenen Goroutine und
// können nach dem Ende ihres Durchlaufs ankommen, deshalb prüft jeder Durchlauf auch den Stand der vorigen.
var badRuns atomic.Int64

// FuzzMenuEvent: Fremde Kennungen, Ereignisnamen und Daten lösen höchstens die Aktion des passenden, aktiven Eintrags
// aus, und zwar nur bei „clicked“; nichts davon bringt den Dienst zum Absturz.
func FuzzMenuEvent(f *testing.F) {
	f.Add(int32(1), "clicked", "", uint32(0), int32(-1), "label")
	f.Add(int32(3), "clicked", "x", uint32(1), int32(0), "enabled")
	f.Add(int32(2), "clicked", "", uint32(0), int32(2), "type")
	f.Add(int32(1), "hovered", "\x00", ^uint32(0), int32(1<<30), "")
	f.Add(int32(-1), "opened", "ä", uint32(5), int32(-1<<31), "visible")
	f.Fuzz(func(t *testing.T, id int32, event, data string, ts uint32, other int32, name string) {
		if n := badRuns.Load(); n != 0 {
			t.Fatalf("%d gesperrte Aktionen liefen", n)
		}
		ran := make(chan int32, 16)
		items := []Item{
			{ID: 1, Label: "seamwalk öffnen", Run: func() { ran <- 1 }},
			{ID: 2, Separator: true, Run: func() { badRuns.Add(1) }},
			{ID: 3, Label: "Maus: hier", Disabled: true, Run: func() { badRuns.Add(1) }},
			{ID: 4, Label: name, Run: func() { ran <- 4 }},
		}
		tr := &Tray{opt: Options{Title: "seamwalk", Menu: func() []Item { return items }}, items: items, rev: 1}
		m := dmenu{tr}

		want := 0
		if event == "clicked" && (id == 1 || id == 4) {
			want++
		}
		if e := m.Event(id, event, dbus.MakeVariant(data), ts); e != nil {
			t.Fatalf("Event: %v", e)
		}
		group := []eventReq{{ID: id, Event: event, Data: dbus.MakeVariant(data), Time: ts}, {ID: other, Event: "clicked", Data: dbus.MakeVariant(id), Time: ts}}
		if other == 1 || other == 4 {
			want++
		}
		if event == "clicked" && (id == 1 || id == 4) {
			want++
		}
		if _, e := m.EventGroup(group); e != nil {
			t.Fatalf("EventGroup: %v", e)
		}
		for i := 0; i < want; i++ {
			select {
			case <-ran:
			case <-time.After(2 * time.Second):
				t.Fatalf("Aktion %d von %d lief nicht", i+1, want)
			}
		}
		select {
		case r := <-ran:
			t.Fatalf("Aktion %d lief ohne Klick", r)
		default:
		}

		rev, root, e := m.GetLayout(id, other, []string{name})
		if e != nil || rev != 1 || len(root.Children) != len(items) {
			t.Fatalf("GetLayout: %v %d %d", e, rev, len(root.Children))
		}
		props, e := m.GetGroupProperties([]int32{id, other, id}, []string{name})
		if e != nil {
			t.Fatalf("GetGroupProperties: %v", e)
		}
		for _, p := range props {
			if p.ID != id && p.ID != other {
				t.Fatalf("Eigenschaften von %d ohne Anfrage", p.ID)
			}
		}
		if _, e := m.GetProperty(id, name); e != nil {
			t.Fatalf("GetProperty: %v", e)
		}
		if _, e := m.AboutToShow(id); e != nil {
			t.Fatalf("AboutToShow: %v", e)
		}
		if _, _, e := m.AboutToShowGroup([]int32{id, other}); e != nil {
			t.Fatalf("AboutToShowGroup: %v", e)
		}
		s := sni{tr} // ohne OnActivate: Klick auf das Symbol tut nichts
		if s.Activate(id, other) != nil || s.SecondaryActivate(other, id) != nil || s.Scroll(id, name) != nil || s.ContextMenu(id, other) != nil {
			t.Fatal("Symbol-Methode meldet Fehler")
		}
	})
}
