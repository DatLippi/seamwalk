// sitz gibt einem kopflosen Sway eine Tastatur (Belegung aus xkbcli) und einen Zeiger und hält beide am Leben.
// Aufruf: sitz <layout> [variant]
package main

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/lippistudio/seamwalk/internal/input/wayland/proto/vkbd"
	"github.com/lippistudio/seamwalk/internal/input/wayland/proto/vpointer"
	"github.com/lippistudio/seamwalk/internal/input/wayland/wl"
	"github.com/rajveermalviya/go-wayland/wayland/client"
	"golang.org/x/sys/unix"
)

func main() {
	args := []string{"compile-keymap", "--layout", os.Args[1]}
	if len(os.Args) > 2 {
		args = append(args, "--variant", os.Args[2])
	}
	km, err := exec.Command("xkbcli", args...).Output()
	if err != nil {
		panic(err)
	}
	km = append(km, 0)
	s, err := wl.Connect()
	if err != nil {
		panic(err)
	}
	sp, _ := s.Bind("wl_seat", 5, func(c *client.Context) client.Proxy { return client.NewSeat(c) })
	seat := sp.(*client.Seat)
	kp, _ := s.Bind("zwp_virtual_keyboard_manager_v1", 1, func(c *client.Context) client.Proxy { return vkbd.NewVirtualKeyboardManager(c) })
	pp, _ := s.Bind("zwlr_virtual_pointer_manager_v1", 1, func(c *client.Context) client.Proxy { return vpointer.NewVirtualPointerManager(c) })
	vk, err := kp.(*vkbd.VirtualKeyboardManager).CreateVirtualKeyboard(seat)
	if err != nil {
		panic(err)
	}
	fd, _ := unix.MemfdCreate("km", unix.MFD_CLOEXEC)
	unix.Write(fd, km)
	if err := vk.Keymap(1, fd, uint32(len(km))); err != nil {
		panic(err)
	}
	if _, err := pp.(*vpointer.VirtualPointerManager).CreateVirtualPointer(seat); err != nil {
		panic(err)
	}
	if err := s.Roundtrip(); err != nil {
		panic(err)
	}
	fmt.Println("bereit")
	s.Loop()
}
