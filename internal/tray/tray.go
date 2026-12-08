// Package tray zeigt seamwalk als Symbol im Systemabschnitt der Leiste (StatusNotifierItem über D-Bus, wie es
// Waybar, KDE, Hyprland-Leisten und GNOME mit Erweiterung verstehen). Das Menü kommt über com.canonical.dbusmenu.
// Es braucht keinen Toolkit und kein cgo.
package tray

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

// Look bestimmt das Aussehen des Symbols.
type Look struct {
	Down    bool   // Dienst läuft nicht
	Remote  bool   // die Maus ist auf einem anderen Rechner
	Tooltip string // Text beim Darüberfahren
}

// Item ist ein Eintrag des Menüs. ID muss je Menü eindeutig und größer 0 sein.
type Item struct {
	ID        int32
	Label     string
	Disabled  bool
	Separator bool
	Run       func() // beim Anklicken
}

// Options sind die Einstellungen des Symbols.
type Options struct {
	Title      string
	OnActivate func()        // Linksklick auf das Symbol
	Menu       func() []Item // wird bei jedem Öffnen des Menüs neu gefragt
}

const (
	sniPath    = dbus.ObjectPath("/StatusNotifierItem")
	menuPath   = dbus.ObjectPath("/MenuBar")
	sniIface   = "org.kde.StatusNotifierItem"
	menuIface  = "com.canonical.dbusmenu"
	watchPath  = dbus.ObjectPath("/StatusNotifierWatcher")
	watchKDE   = "org.kde.StatusNotifierWatcher"
	watchFDO   = "org.freedesktop.StatusNotifierWatcher"
	iconSizeSm = 22
)

type pixmap struct {
	W, H int32
	Pix  []byte
}

type tooltip struct {
	Icon  string
	Data  []pixmap
	Title string
	Desc  string
}

type layout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// Tray ist das Symbol. Start liefert es, Close entfernt es.
type Tray struct {
	conn  *dbus.Conn
	opt   Options
	name  string
	props *prop.Properties

	mu    sync.Mutex
	look  Look
	items []Item
	rev   uint32
}

// Start meldet das Symbol an. Gibt es keinen D-Bus der Sitzung, kommt ein Fehler; gibt es keine Leiste mit
// Systemabschnitt, wartet das Symbol, bis eine auftaucht.
func Start(ctx context.Context, opt Options) (*Tray, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("kein D-Bus der Sitzung: %w", err)
	}
	return StartOn(ctx, conn, opt)
}

// StartOn wie Start auf einer vorhandenen Verbindung (für Tests).
func StartOn(ctx context.Context, conn *dbus.Conn, opt Options) (*Tray, error) {
	t := &Tray{conn: conn, opt: opt, name: fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid()), rev: 1}
	t.items = nil
	if opt.Menu != nil {
		t.items = opt.Menu()
	}
	reply, err := conn.RequestName(t.name, dbus.NameFlagDoNotQueue)
	if err != nil {
		return nil, err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return nil, errors.New("der Name " + t.name + " ist schon vergeben")
	}
	if err := t.export(); err != nil {
		return nil, err
	}
	go t.keepRegistered(ctx)
	go func() {
		<-ctx.Done()
		t.Close()
	}()
	return t, nil
}

// Close entfernt das Symbol.
func (t *Tray) Close() {
	t.conn.ReleaseName(t.name)
	t.conn.Close()
}

type sni struct{ t *Tray }

func (s sni) Activate(x, y int32) *dbus.Error {
	if s.t.opt.OnActivate != nil {
		go s.t.opt.OnActivate()
	}
	return nil
}
func (s sni) SecondaryActivate(x, y int32) *dbus.Error { return s.Activate(x, y) }
func (s sni) ContextMenu(x, y int32) *dbus.Error       { return nil } // das Menü zeichnet die Leiste selbst
func (s sni) Scroll(delta int32, orientation string) *dbus.Error {
	return nil
}

type dmenu struct{ t *Tray }

func (m dmenu) GetLayout(parent, depth int32, names []string) (uint32, layout, *dbus.Error) {
	m.t.refreshItems()
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	root := layout{ID: 0, Props: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}}
	for _, it := range m.t.items {
		root.Children = append(root.Children, dbus.MakeVariant(itemLayout(it)))
	}
	return m.t.rev, root, nil
}

func itemLayout(it Item) layout {
	p := map[string]dbus.Variant{}
	if it.Separator {
		p["type"] = dbus.MakeVariant("separator")
	} else {
		p["label"] = dbus.MakeVariant(it.Label)
		p["enabled"] = dbus.MakeVariant(!it.Disabled)
	}
	p["visible"] = dbus.MakeVariant(true)
	return layout{ID: it.ID, Props: p}
}

type groupProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

func (m dmenu) GetGroupProperties(ids []int32, names []string) ([]groupProps, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	var out []groupProps
	for _, it := range m.t.items {
		for _, id := range ids {
			if id == it.ID {
				out = append(out, groupProps{ID: it.ID, Props: itemLayout(it).Props})
			}
		}
	}
	return out, nil
}

func (m dmenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	for _, it := range m.t.items {
		if it.ID == id {
			if v, ok := itemLayout(it).Props[name]; ok {
				return v, nil
			}
		}
	}
	return dbus.MakeVariant(""), nil
}

func (m dmenu) Event(id int32, event string, data dbus.Variant, ts uint32) *dbus.Error {
	if event != "clicked" {
		return nil
	}
	m.t.mu.Lock()
	var run func()
	for _, it := range m.t.items {
		if it.ID == id && !it.Disabled && !it.Separator {
			run = it.Run
		}
	}
	m.t.mu.Unlock()
	if run != nil {
		go run()
	}
	return nil
}

type eventReq struct {
	ID    int32
	Event string
	Data  dbus.Variant
	Time  uint32
}

func (m dmenu) EventGroup(events []eventReq) ([]int32, *dbus.Error) {
	for _, e := range events {
		m.Event(e.ID, e.Event, e.Data, e.Time)
	}
	return nil, nil
}

func (m dmenu) AboutToShow(id int32) (bool, *dbus.Error) {
	m.t.refreshItems()
	return true, nil
}

func (m dmenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	m.t.refreshItems()
	return nil, nil, nil
}

func (t *Tray) refreshItems() {
	if t.opt.Menu == nil {
		return
	}
	items := t.opt.Menu()
	t.mu.Lock()
	t.items = items
	t.mu.Unlock()
}

func (t *Tray) export() error {
	t.mu.Lock()
	look := t.look
	t.mu.Unlock()
	if err := t.conn.Export(sni{t}, sniPath, sniIface); err != nil {
		return err
	}
	if err := t.conn.Export(dmenu{t}, menuPath, menuIface); err != nil {
		return err
	}
	props, err := prop.Export(t.conn, sniPath, map[string]map[string]*prop.Prop{
		sniIface: {
			"Category":           {Value: "ApplicationStatus", Writable: false, Emit: prop.EmitFalse},
			"Id":                 {Value: "seamwalk", Writable: false, Emit: prop.EmitFalse},
			"Title":              {Value: t.opt.Title, Writable: false, Emit: prop.EmitTrue},
			"Status":             {Value: "Active", Writable: false, Emit: prop.EmitTrue},
			"WindowId":           {Value: uint32(0), Writable: false, Emit: prop.EmitFalse},
			"IconName":           {Value: "", Writable: false, Emit: prop.EmitTrue},
			"IconPixmap":         {Value: Pixmaps(look), Writable: false, Emit: prop.EmitTrue},
			"OverlayIconName":    {Value: "", Writable: false, Emit: prop.EmitFalse},
			"AttentionIconName":  {Value: "", Writable: false, Emit: prop.EmitFalse},
			"AttentionMovieName": {Value: "", Writable: false, Emit: prop.EmitFalse},
			"ToolTip":            {Value: tooltip{Title: t.opt.Title, Data: []pixmap{}}, Writable: false, Emit: prop.EmitTrue},
			"ItemIsMenu":         {Value: false, Writable: false, Emit: prop.EmitFalse},
			"Menu":               {Value: menuPath, Writable: false, Emit: prop.EmitFalse},
		},
	})
	if err != nil {
		return err
	}
	t.props = props
	menuProps, err := prop.Export(t.conn, menuPath, map[string]map[string]*prop.Prop{
		menuIface: {
			"Version":       {Value: uint32(3), Writable: false, Emit: prop.EmitFalse},
			"TextDirection": {Value: "ltr", Writable: false, Emit: prop.EmitFalse},
			"Status":        {Value: "normal", Writable: false, Emit: prop.EmitFalse},
			"IconThemePath": {Value: []string{}, Writable: false, Emit: prop.EmitFalse},
		},
	})
	if err != nil {
		return err
	}
	for _, e := range []struct {
		path  dbus.ObjectPath
		iface string
		obj   any
		p     *prop.Properties
		sigs  []introspect.Signal
	}{
		{sniPath, sniIface, sni{t}, props, []introspect.Signal{{Name: "NewIcon"}, {Name: "NewToolTip"}, {Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}}}},
		{menuPath, menuIface, dmenu{t}, menuProps, []introspect.Signal{{Name: "LayoutUpdated", Args: []introspect.Arg{{Name: "revision", Type: "u"}, {Name: "parent", Type: "i"}}}}},
	} {
		n := introspect.Node{Name: string(e.path), Interfaces: []introspect.Interface{
			introspect.IntrospectData, prop.IntrospectData,
			{Name: e.iface, Methods: introspect.Methods(e.obj), Properties: e.p.Introspection(e.iface), Signals: e.sigs},
		}}
		if err := t.conn.Export(introspect.NewIntrospectable(&n), e.path, "org.freedesktop.DBus.Introspectable"); err != nil {
			return err
		}
	}
	return nil
}

// keepRegistered meldet das Symbol beim Systemabschnitt an – jetzt und jedes Mal, wenn einer neu erscheint
// (die Leiste startet oft später als wir).
func (t *Tray) keepRegistered(ctx context.Context) {
	register := func() {
		for _, w := range []string{watchKDE, watchFDO} {
			obj := t.conn.Object(w, watchPath)
			if err := obj.Call(w+".RegisterStatusNotifierItem", 0, t.name).Err; err == nil {
				return
			}
		}
	}
	register()
	if err := t.conn.AddMatchSignal(dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged")); err != nil {
		return
	}
	ch := make(chan *dbus.Signal, 16)
	t.conn.Signal(ch)
	defer t.conn.RemoveSignal(ch)
	for {
		select {
		case <-ctx.Done():
			return
		case s, ok := <-ch:
			if !ok {
				return
			}
			if s.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(s.Body) == 3 {
				name, _ := s.Body[0].(string)
				newOwner, _ := s.Body[2].(string)
				if (name == watchKDE || name == watchFDO) && newOwner != "" {
					register()
				}
			}
		}
	}
}

// SetLook ändert Symbol und Tooltip.
func (t *Tray) SetLook(l Look) {
	t.mu.Lock()
	same := t.look == l
	t.look = l
	t.mu.Unlock()
	if same || t.props == nil {
		return
	}
	t.props.SetMust(sniIface, "IconPixmap", Pixmaps(l))
	title := t.opt.Title
	t.props.SetMust(sniIface, "ToolTip", tooltip{Title: title, Desc: l.Tooltip, Data: []pixmap{}})
	t.conn.Emit(sniPath, sniIface+".NewIcon")
	t.conn.Emit(sniPath, sniIface+".NewToolTip")
}

// Refresh sagt der Leiste, dass sich das Menü geändert hat.
func (t *Tray) Refresh() {
	t.refreshItems()
	t.mu.Lock()
	t.rev++
	rev := t.rev
	t.mu.Unlock()
	t.conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
}

// Name nennt den Bus-Namen des Symbols.
func (t *Tray) Name() string { return t.name }

// ---- Symbol zeichnen ----

// Pixmaps zeichnet das Symbol in drei Größen als ARGB (Netzwerk-Byte-Folge A, R, G, B).
func Pixmaps(l Look) []pixmap {
	var out []pixmap
	for _, s := range []int32{iconSizeSm, 32, 48} {
		out = append(out, pixmap{W: s, H: s, Pix: Draw(int(s), l)})
	}
	return out
}

type rgb struct{ r, g, b float64 }

var (
	amber = rgb{245, 165, 36}
	dim   = rgb{120, 126, 140}
	red   = rgb{242, 109, 109}
)

// Draw zeichnet zwei Rechner nebeneinander: der mit der Maus leuchtet. Läuft der Dienst nicht, sind beide grau mit
// rotem Punkt.
func Draw(size int, l Look) []byte {
	buf := make([]byte, size*size*4)
	s := float64(size)
	left, right := amber, dim
	switch {
	case l.Down:
		left, right = dim, dim
	case l.Remote:
		left, right = dim, amber
	}
	box := func(x, y float64, x0, y0, x1, y1, r float64) float64 { // Deckung 0…1 eines Rechtecks mit runden Ecken
		cx, cy := (x0+x1)/2, (y0+y1)/2
		hx, hy := (x1-x0)/2-r, (y1-y0)/2-r
		dx, dy := math.Abs(x-cx)-hx, math.Abs(y-cy)-hy
		d := math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - r
		return math.Min(1, math.Max(0, 0.5-d))
	}
	set := func(i int, c rgb, a float64) {
		if a <= 0 {
			return
		}
		// über vorhandene Farbe legen
		oa := float64(buf[i*4]) / 255
		na := a + oa*(1-a)
		mix := func(old byte, nw float64) byte {
			return byte(math.Round((float64(old)*oa*(1-a) + nw*a) / na))
		}
		buf[i*4+1], buf[i*4+2], buf[i*4+3] = mix(buf[i*4+1], c.r), mix(buf[i*4+2], c.g), mix(buf[i*4+3], c.b)
		buf[i*4] = byte(math.Round(na * 255))
	}
	pad, gap := s*0.08, s*0.07
	w := (s - 2*pad - gap) / 2
	top, bot := s*0.2, s*0.8
	rad := s * 0.14
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			set(y*size+x, left, box(px, py, pad, top, pad+w, bot, rad))
			set(y*size+x, right, box(px, py, pad+w+gap, top, s-pad, bot, rad)*0.9)
		}
	}
	if l.Down { // roter Punkt unten rechts
		cx, cy, r := s*0.78, s*0.78, s*0.17
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) - r
				set(y*size+x, red, math.Min(1, math.Max(0, 0.5-d)))
			}
		}
	}
	return buf
}
