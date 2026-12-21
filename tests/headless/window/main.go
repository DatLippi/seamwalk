// window is a Wayland window that records every key (with timestamp), every modifier state, every keymap and the
// focus. Unlike xkbcli interactive-wayland it does not end on Esc.
package main

import (
	"fmt"

	"github.com/datlippi/seamwalk/internal/input/wayland/wl"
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
	xs.GetToplevel() // no title: go-wayland writes strings with the wrong length
	shm := sp.(*client.Shm)
	xs.SetConfigureHandler(func(e xdg.SurfaceConfigureEvent) {
		xs.AckConfigure(e.Serial)
		const w, h = 3840, 2160 // larger than any test monitor: clicks always hit the window
		fd, _ := unix.MemfdCreate("window", unix.MFD_CLOEXEC)
		unix.Ftruncate(fd, w*h*4)
		pool, _ := shm.CreatePool(fd, w*h*4)
		buf, _ := pool.CreateBuffer(0, w, h, w*4, uint32(client.ShmFormatXrgb8888))
		surf.Attach(buf, 0, 0)
		surf.Commit()
	})
	surf.Commit()
	kb, _ := st.(*client.Seat).GetKeyboard()
	kb.SetKeyHandler(func(e client.KeyboardKeyEvent) { fmt.Printf("key %d %d %d\n", e.Key, e.State, e.Time) })
	kb.SetModifiersHandler(func(e client.KeyboardModifiersEvent) {
		fmt.Printf("mods %d %d %d %d\n", e.ModsDepressed, e.ModsLatched, e.ModsLocked, e.Group)
	})
	kb.SetKeymapHandler(func(e client.KeyboardKeymapEvent) { fmt.Printf("keymap %d\n", e.Size); unix.Close(e.Fd) })
	kb.SetRepeatInfoHandler(func(e client.KeyboardRepeatInfoEvent) { fmt.Printf("repeat %d %d\n", e.Rate, e.Delay) })
	kb.SetEnterHandler(func(client.KeyboardEnterEvent) { fmt.Println("focus") })
	kb.SetLeaveHandler(func(client.KeyboardLeaveEvent) { fmt.Println("focus gone") })
	s.Roundtrip()
	fmt.Println("ready")
	s.Loop()
}
