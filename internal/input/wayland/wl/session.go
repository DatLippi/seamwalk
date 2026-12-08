// Verbindung zum Wayland-Compositor mit eigener Dispatch-Schleife.
//
// go-wayland ist nicht thread-sicher: Objektverzeichnis und ID-Zähler werden ohne Sperre benutzt. Darum liegt alles,
// was Objekte anlegt, sendet oder Ereignisse behandelt, unter Mu. Die Schleife (Loop) liest ohne Sperre vom Socket
// und behandelt jede Nachricht unter Mu; Handler laufen also mit gehaltener Sperre und rufen Anfragen direkt auf.
package wl

import (
	"fmt"
	"sync"

	"github.com/rajveermalviya/go-wayland/wayland/client"
)

type global struct {
	name    uint32
	iface   string
	version uint32
}

// Session ist eine Wayland-Verbindung mit Registry und Roundtrip.
type Session struct {
	Mu      sync.Mutex // schützt alle Objekte und Anfragen, sobald Loop läuft
	Display *client.Display
	Ctx     *client.Context
	Reg     *client.Registry
	globals []global
}

// Connect verbindet und liest die Globals der Registry.
func Connect() (*Session, error) {
	d, err := client.Connect("")
	if err != nil {
		return nil, err
	}
	s := &Session{Display: d, Ctx: d.Context()}
	d.SetErrorHandler(func(e client.DisplayErrorEvent) {
		fmt.Printf("PROTOKOLLFEHLER code=%d: %s\n", e.Code, e.Message)
	})
	if s.Reg, err = d.GetRegistry(); err != nil {
		return nil, err
	}
	s.Reg.SetGlobalHandler(func(e client.RegistryGlobalEvent) {
		s.globals = append(s.globals, global{e.Name, e.Interface, e.Version})
	})
	return s, s.Roundtrip()
}

// Roundtrip wartet, bis der Compositor alles Bisherige verarbeitet hat.
func (s *Session) Roundtrip() error {
	cb, err := s.Display.Sync()
	if err != nil {
		return err
	}
	done := false
	cb.SetDoneHandler(func(client.CallbackDoneEvent) { done = true })
	for !done {
		if err := s.Ctx.Dispatch(); err != nil {
			return err
		}
	}
	return nil
}

// Bind bindet das erste Global mit diesem Namen höchstens in maxVersion; false, wenn es fehlt.
// Das Proxy-Objekt entsteht erst hier: Wayland verlangt lückenlose Objekt-IDs in der Reihenfolge der Anfragen.
func (s *Session) Bind(iface string, maxVersion uint32, mk func(*client.Context) client.Proxy) (client.Proxy, error) {
	for _, g := range s.globals {
		if g.iface == iface {
			p := mk(s.Ctx)
			v := g.version
			if maxVersion < v {
				v = maxVersion
			}
			if err := Bind(s.Reg, g.name, iface, v, p); err != nil {
				return nil, err
			}
			return p, s.Roundtrip()
		}
	}
	return nil, fmt.Errorf("Compositor bietet %s nicht an", iface)
}

// BindAll bindet jedes Global mit diesem Namen (etwa einen wl_output je Monitor), höchstens in maxVersion.
func (s *Session) BindAll(iface string, maxVersion uint32, mk func(*client.Context) client.Proxy) ([]client.Proxy, error) {
	var out []client.Proxy
	for _, g := range s.globals {
		if g.iface != iface {
			continue
		}
		p := mk(s.Ctx)
		v := g.version
		if maxVersion < v {
			v = maxVersion
		}
		if err := Bind(s.Reg, g.name, iface, v, p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, s.Roundtrip()
}

// Loop liest Nachrichten und behandelt sie, bis die Verbindung endet. Läuft in einer eigenen Goroutine;
// danach nur noch unter Mu arbeiten.
func (s *Session) Loop() error {
	for {
		id, opcode, fd, data, err := s.Ctx.ReadMsg()
		if err != nil {
			return err
		}
		s.Mu.Lock()
		p := s.Ctx.GetProxy(id)
		if d, ok := p.(client.Dispatcher); ok {
			d.Dispatch(opcode, fd, data)
		}
		s.Mu.Unlock()
	}
}

// Count zählt die Globals mit diesem Namen (etwa wl_output: ein Monitor je Global).
func (s *Session) Count(iface string) int {
	n := 0
	for _, g := range s.globals {
		if g.iface == iface {
			n++
		}
	}
	return n
}

// Has sagt, ob der Compositor das Global iface anbietet.
func (s *Session) Has(iface string) bool {
	for _, g := range s.globals {
		if g.iface == iface {
			return true
		}
	}
	return false
}
