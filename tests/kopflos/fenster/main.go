// fenster ist ein Wayland-Fenster, das jede Taste (mit Zeitstempel), jeden Modifier-Stand, jede Belegung und den Fokus
// mitschreibt. Anders als xkbcli interactive-wayland endet es nicht bei Esc.
package main

import (
	"fmt"

	"github.com/lippistudio/seamwalk/internal/input/wayland/wl"
	"github.com/rajveermalviya/go-wayland/wayland/client"
	xdg "github.com/rajveermalviya/go-wayland/wayland/stable/xdg-shell"
	"golang.org/x/sys/unix"
)

func main() {
	s, err := wl.Connect()
	if err != nil {
		panic(err)
	}
	cp, _ := s.Bind("wl_compositor", 4, func(c *client.Context) client.Proxy { return client.NewCompositor(c) })
	sp, _ := s.Bind("wl_shm", 1, func(c *client.Context) client.Proxy { return client.NewShm(c) })
	st, _ := s.Bind("wl_seat", 5, func(c *client.Context) client.Proxy { return client.NewSeat(c) })
	xp, _ := s.Bind("xdg_wm_base", 1, func(c *client.Context) client.Proxy { return xdg.NewWmBase(c) })
	wm := xp.(*xdg.WmBase)
	wm.SetPingHandler(func(e xdg.WmBasePingEvent) { wm.Pong(e.Serial) })
	surf, _ := cp.(*client.Compositor).CreateSurface()
	xs, _ := wm.GetXdgSurface(surf)
	xs.GetToplevel() // ohne Titel: go-wayland schreibt Strings mit falscher Länge
	shm := sp.(*client.Shm)
	xs.SetConfigureHandler(func(e xdg.SurfaceConfigureEvent) {
		xs.AckConfigure(e.Serial)
		const w, h = 3840, 2160 // größer als jeder Testmonitor: Klicks treffen immer das Fenster
		fd, _ := unix.MemfdCreate("fenster", unix.MFD_CLOEXEC)
		unix.Ftruncate(fd, w*h*4)
		pool, _ := shm.CreatePool(fd, w*h*4)
		buf, _ := pool.CreateBuffer(0, w, h, w*4, uint32(client.ShmFormatXrgb8888))
		surf.Attach(buf, 0, 0)
		surf.Commit()
	})
	surf.Commit()
	kb, _ := st.(*client.Seat).GetKeyboard()
	kb.SetKeyHandler(func(e client.KeyboardKeyEvent) { fmt.Printf("taste %d %d %d\n", e.Key, e.State, e.Time) })
	kb.SetModifiersHandler(func(e client.KeyboardModifiersEvent) {
		fmt.Printf("mods %d %d %d %d\n", e.ModsDepressed, e.ModsLatched, e.ModsLocked, e.Group)
	})
	kb.SetKeymapHandler(func(e client.KeyboardKeymapEvent) { fmt.Printf("belegung %d\n", e.Size); unix.Close(e.Fd) })
	kb.SetRepeatInfoHandler(func(e client.KeyboardRepeatInfoEvent) { fmt.Printf("wiederholung %d %d\n", e.Rate, e.Delay) })
	kb.SetEnterHandler(func(client.KeyboardEnterEvent) { fmt.Println("fokus") })
	kb.SetLeaveHandler(func(client.KeyboardLeaveEvent) { fmt.Println("fokus weg") })
	s.Roundtrip()
	fmt.Println("bereit")
	s.Loop()
}
