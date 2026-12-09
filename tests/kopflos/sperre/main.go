// sperre sperrt den Bildschirm (ext-session-lock) für die angegebene Dauer und entsperrt dann. Aufruf: sperre 2s
package main

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/lippistudio/seamwalk/internal/input/wayland/wl"
	"github.com/lippistudio/seamwalk/tests/kopflos/sperre/proto"
	"github.com/rajveermalviya/go-wayland/wayland/client"
	"golang.org/x/sys/unix"
)

func main() {
	d, _ := time.ParseDuration(os.Args[1])
	s, err := wl.Connect()
	if err != nil {
		panic(err)
	}
	cp, _ := s.Bind("wl_compositor", 4, func(c *client.Context) client.Proxy { return client.NewCompositor(c) })
	sp, _ := s.Bind("wl_shm", 1, func(c *client.Context) client.Proxy { return client.NewShm(c) })
	op, _ := s.Bind("wl_output", 3, func(c *client.Context) client.Proxy { return client.NewOutput(c) })
	mp, err := s.Bind("ext_session_lock_manager_v1", 1, func(c *client.Context) client.Proxy { return proto.NewExtSessionLockManagerV1(c) })
	if err != nil {
		panic(err)
	}
	lk, _ := mp.(*proto.ExtSessionLockManagerV1).Lock()
	var once sync.Once
	locked := make(chan struct{})
	lk.SetLockedHandler(func(proto.ExtSessionLockV1LockedEvent) { once.Do(func() { close(locked) }) })
	lk.SetFinishedHandler(func(proto.ExtSessionLockV1FinishedEvent) { fmt.Println("Sperre abgelehnt"); os.Exit(1) })
	surf, _ := cp.(*client.Compositor).CreateSurface()
	ls, _ := lk.GetLockSurface(surf, op.(*client.Output))
	shm := sp.(*client.Shm)
	ls.SetConfigureHandler(func(e proto.ExtSessionLockSurfaceV1ConfigureEvent) {
		ls.AckConfigure(e.Serial)
		w, h := int32(e.Width), int32(e.Height)
		fd, _ := unix.MemfdCreate("lock", 0)
		unix.Ftruncate(fd, int64(w*h*4))
		pool, _ := shm.CreatePool(fd, w*h*4)
		buf, _ := pool.CreateBuffer(0, w, h, w*4, uint32(client.ShmFormatXrgb8888))
		surf.Attach(buf, 0, 0)
		surf.Commit()
	})
	s.Roundtrip()
	go s.Loop()
	select {
	case <-locked:
		fmt.Println("gesperrt")
	case <-time.After(3 * time.Second):
		fmt.Println("keine Sperre")
		os.Exit(1)
	}
	time.Sleep(d)
	s.Mu.Lock()
	lk.UnlockAndDestroy()
	s.Mu.Unlock()
	time.Sleep(200 * time.Millisecond)
	fmt.Println("entsperrt")
}
