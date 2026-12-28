// Connection to the Wayland compositor with its own dispatch loop.
//
// go-wayland is not thread-safe: the object table and the ID counter are used without a lock. So everything that
// creates objects, sends or handles events sits under Mu. The loop (Loop) reads from the socket without the lock and
// handles every message under Mu; handlers therefore run with the lock held and call requests directly.
package wl

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/rajveermalviya/go-wayland/wayland/client"
)

type global struct {
	name    uint32
	iface   string
	version uint32
}

// Session is a Wayland connection with registry and roundtrip.
type Session struct {
	Mu      sync.Mutex // guards all objects and requests once Loop runs
	Display *client.Display
	Ctx     *client.Context
	Reg     *client.Registry
	globals []global
	// OnGlobal reports globals that arrive after connecting (added) or leave, such as a plugged-in monitor.
	// Runs in the handler, so under Mu; may bind (BindName) but must not do a roundtrip.
	OnGlobal func(name uint32, iface string, version uint32, added bool)
	// Discarded counts events that pointed at objects already destroyed and were dropped.
	Discarded atomic.Int64
}

// Connect connects and reads the registry's globals.
func Connect() (*Session, error) {
	d, err := client.Connect("")
	if err != nil {
		return nil, err
	}
	s := &Session{Display: d, Ctx: d.Context()}
	d.SetErrorHandler(func(e client.DisplayErrorEvent) {
		fmt.Printf("PROTOCOL ERROR code=%d: %s\n", e.Code, e.Message)
	})
	if s.Reg, err = d.GetRegistry(); err != nil {
		return nil, err
	}
	s.Reg.SetGlobalHandler(func(e client.RegistryGlobalEvent) {
		s.globals = append(s.globals, global{e.Name, e.Interface, e.Version})
		if s.OnGlobal != nil {
			s.OnGlobal(e.Name, e.Interface, e.Version, true)
		}
	})
	s.Reg.SetGlobalRemoveHandler(func(e client.RegistryGlobalRemoveEvent) {
		for i, g := range s.globals {
			if g.name == e.Name {
				s.globals = append(s.globals[:i:i], s.globals[i+1:]...)
				if s.OnGlobal != nil {
					s.OnGlobal(g.name, g.iface, g.version, false)
				}
				return
			}
		}
	})
	return s, s.Roundtrip()
}

// Roundtrip waits until the compositor has processed everything so far.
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

// Bind binds the first global with this name in at most maxVersion; an error if it is missing.
// The proxy object is created only here: Wayland requires gapless object IDs in the order of the requests.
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
	return nil, fmt.Errorf("compositor does not offer %s", iface)
}

// Global is an entry of the registry.
type Global struct {
	Name    uint32
	Version uint32
}

// Globals names all globals with this name (such as one wl_output per monitor).
func (s *Session) Globals(iface string) []Global {
	var r []Global
	for _, g := range s.globals {
		if g.iface == iface {
			r = append(r, Global{g.name, g.version})
		}
	}
	return r
}

// BindName binds the global name without a roundtrip (also from inside a handler), in at most maxVersion.
func (s *Session) BindName(name uint32, iface string, version, maxVersion uint32, mk func(*client.Context) client.Proxy) (client.Proxy, error) {
	p := mk(s.Ctx)
	if maxVersion < version {
		version = maxVersion
	}
	return p, Bind(s.Reg, name, iface, version, p)
}

// BindAll binds every global with this name (such as one wl_output per monitor), in at most maxVersion.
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

// Loop reads messages and handles them until the connection ends. Runs in its own goroutine; afterwards work only
// under Mu.
func (s *Session) Loop() error {
	for {
		id, opcode, fd, data, err := s.Ctx.ReadMsg()
		if err != nil {
			return err
		}
		s.Mu.Lock()
		p := s.Ctx.GetProxy(id)
		if d, ok := p.(client.Dispatcher); ok {
			s.dispatch(d, opcode, fd, data)
		}
		s.Mu.Unlock()
	}
}

// dispatch handles one event. If it names an object we already destroyed (such as a keyboard leave for a removed edge
// strip), go-wayland converts nil and panics; the event is meaningless then and is dropped instead of ending the
// service.
func (s *Session) dispatch(d client.Dispatcher, opcode uint32, fd int, data []byte) {
	defer func() {
		if r := recover(); r != nil {
			s.Discarded.Add(1)
		}
	}()
	d.Dispatch(opcode, fd, data)
}

// Count counts the globals with this name (such as wl_output: one monitor per global).
func (s *Session) Count(iface string) int {
	n := 0
	for _, g := range s.globals {
		if g.iface == iface {
			n++
		}
	}
	return n
}

// Has says whether the compositor offers the global iface.
func (s *Session) Has(iface string) bool {
	for _, g := range s.globals {
		if g.iface == iface {
			return true
		}
	}
	return false
}
