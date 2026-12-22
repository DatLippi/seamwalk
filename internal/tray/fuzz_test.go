package tray

// Fuzz target for the methods the bar calls over D-Bus (dbusmenu: Event, EventGroup, GetLayout, GetGroupProperties,
// GetProperty, AboutToShow; StatusNotifierItem: Activate, Scroll), called directly without a real bus. Any process on
// the session bus can call them with any values. Without -fuzz it runs only with the seed corpus. Run it longer:
//
//	go test -run '^$' -fuzz '^FuzzMenuEvent$' -fuzztime 10m ./internal/tray/

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// badRuns counts actions that must never run (grayed out or separator). They run in a goroutine of their own and can
// arrive after their run ended, so every run also checks the count of the previous ones.
var badRuns atomic.Int64

// FuzzMenuEvent: foreign IDs, event names and data trigger at most the action of the matching enabled entry, and
// only on "clicked"; none of it crashes the service.
func FuzzMenuEvent(f *testing.F) {
	f.Add(int32(1), "clicked", "", uint32(0), int32(-1), "label")
	f.Add(int32(3), "clicked", "x", uint32(1), int32(0), "enabled")
	f.Add(int32(2), "clicked", "", uint32(0), int32(2), "type")
	f.Add(int32(1), "hovered", "\x00", ^uint32(0), int32(1<<30), "")
	f.Add(int32(-1), "opened", "\u00e4", uint32(5), int32(-1<<31), "visible")
	f.Fuzz(func(t *testing.T, id int32, event, data string, ts uint32, other int32, name string) {
		if n := badRuns.Load(); n != 0 {
			t.Fatalf("%d blocked actions ran", n)
		}
		ran := make(chan int32, 16)
		items := []Item{
			{ID: 1, Label: "Open seamwalk", Run: func() { ran <- 1 }},
			{ID: 2, Separator: true, Run: func() { badRuns.Add(1) }},
			{ID: 3, Label: "Mouse: here", Disabled: true, Run: func() { badRuns.Add(1) }},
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
				t.Fatalf("action %d of %d did not run", i+1, want)
			}
		}
		select {
		case r := <-ran:
			t.Fatalf("action %d ran without a click", r)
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
				t.Fatalf("properties of %d without a request", p.ID)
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
		s := sni{tr} // without OnActivate: a click on the icon does nothing
		if s.Activate(id, other) != nil || s.SecondaryActivate(other, id) != nil || s.Scroll(id, name) != nil || s.ContextMenu(id, other) != nil {
			t.Fatal("icon method reports an error")
		}
	})
}
