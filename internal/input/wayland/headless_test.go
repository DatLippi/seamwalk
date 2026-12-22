package wayland

// Checks against a real, invisible Sway the test starts itself (WLR_BACKENDS=headless, its own XDG_RUNTIME_DIR).
// They run only with SEAMWALK_HEADLESS=1 and sway, swaymsg and xkbcli installed; tests/headless.sh (scenario
// foreign_keymap) sets that. They do not touch the real desktop.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/vkbd"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/vpointer"
	"github.com/datlippi/seamwalk/internal/input/wayland/wl"
	"github.com/rajveermalviya/go-wayland/wayland/client"
	"golang.org/x/sys/unix"
)

func headlessXkb(t *testing.T, layout string) []byte {
	t.Helper()
	km, err := exec.Command("xkbcli", "compile-keymap", "--layout", layout).Output()
	if err != nil {
		t.Fatalf("xkbcli: %v", err)
	}
	return km
}

// headlessSway starts an invisible Sway with a seat (virtual keyboard with keymap us), points WAYLAND_DISPLAY and
// XDG_RUNTIME_DIR there and returns its folder.
func headlessSway(t *testing.T) string {
	t.Helper()
	if os.Getenv("SEAMWALK_HEADLESS") != "1" {
		t.Skip("only with SEAMWALK_HEADLESS=1 (tests/headless.sh foreign_keymap)")
	}
	for _, p := range []string{"sway", "swaymsg", "xkbcli"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " missing")
		}
	}
	base := os.Getenv("HEADLESS_RUN")
	if base == "" {
		base = os.Getenv("XDG_RUNTIME_DIR")
	}
	dir, err := os.MkdirTemp(base, "w") // short: Wayland sockets allow at most 108 characters of path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cfg := filepath.Join(dir, "config")
	if err := os.WriteFile(cfg, []byte("output HEADLESS-1 resolution 1920x1080 position 0 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sway", "-c", cfg)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "WLR_BACKENDS=headless",
		"WLR_HEADLESS_OUTPUTS=1", "WLR_LIBINPUT_NO_DEVICES=1", "WLR_RENDERER=pixman"}
	logf, err := os.Create(filepath.Join(dir, "sway.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		logf.Close()
	})
	sock := filepath.Join(dir, "wayland-1")
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(sock); err != nil {
		b, _ := os.ReadFile(filepath.Join(dir, "sway.log"))
		t.Fatalf("Sway does not start:\n%s", b)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	headlessSeat(t)
	return dir
}

// headlessSeat gives the seat a keyboard and a pointer (like tests/headless/seat), so it has a keymap.
func headlessSeat(t *testing.T) {
	t.Helper()
	km := append(headlessXkb(t, "us"), 0)
	s, err := wl.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Ctx.Close() })
	sp, err := s.Bind("wl_seat", 5, func(c *client.Context) client.Proxy { return client.NewSeat(c) })
	if err != nil {
		t.Fatal(err)
	}
	kp, err := s.Bind("zwp_virtual_keyboard_manager_v1", 1, func(c *client.Context) client.Proxy { return vkbd.NewVirtualKeyboardManager(c) })
	if err != nil {
		t.Fatal(err)
	}
	pp, err := s.Bind("zwlr_virtual_pointer_manager_v1", 1, func(c *client.Context) client.Proxy { return vpointer.NewVirtualPointerManager(c) })
	if err != nil {
		t.Fatal(err)
	}
	vk, err := kp.(*vkbd.VirtualKeyboardManager).CreateVirtualKeyboard(sp.(*client.Seat))
	if err != nil {
		t.Fatal(err)
	}
	fd, err := unix.MemfdCreate("seat", unix.MFD_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	unix.Write(fd, km)
	if err := vk.Keymap(1, fd, uint32(len(km))); err != nil {
		t.Fatal(err)
	}
	if _, err := pp.(*vpointer.VirtualPointerManager).CreateVirtualPointer(sp.(*client.Seat)); err != nil {
		t.Fatal(err)
	}
	if err := s.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	go s.Loop()
	time.Sleep(300 * time.Millisecond)
}

// swayAnswers says whether Sway answers an IPC request within 3 s (so it does not hang in its main loop).
func swayAnswers(dir string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, "sway-ipc.*.sock"))
	if len(m) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "swaymsg", "-s", m[0], "-t", "get_version").Run() == nil
}

// stillConnected reads the backend's events for d; false if the connection to the compositor ends meanwhile.
func stillConnected(b *Backend, d time.Duration) bool {
	end := time.After(d)
	for {
		select {
		case _, ok := <-b.Events():
			if !ok {
				return false
			}
		case <-end:
			return true
		}
	}
}

// A keymap that does not compile does not cost the Wayland connection: UseKeymap refuses it, and the backend keeps
// injecting with the previous keymap (before, the compositor disconnected and the service kept restarting).
func TestHeadlessBrokenForeignKeymapKeepsConnection(t *testing.T) {
	headlessSway(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.UseKeymap([]byte("xkb_keymap { broken };")); err == nil {
		t.Error("broken keymap taken")
	}
	if !stillConnected(b, time.Second) {
		t.Fatal("connection to the compositor ended after a broken keymap")
	}
	if err := b.UseKeymap(headlessXkb(t, "de")); err != nil {
		t.Fatalf("no valid keymap anymore afterwards: %v", err)
	}
	if !stillConnected(b, 300*time.Millisecond) {
		t.Fatal("connection ended after a valid keymap")
	}
}

// A keymap with include on a FIFO without a writer reaches neither the compositor nor xkbcli; Sway keeps answering
// (before, its main loop hung until someone wrote into the FIFO).
func TestHeadlessIncludeOnFifoDoesNotFreezeCompositor(t *testing.T) {
	dir := headlessSway(t)
	fifo := filepath.Join(dir, "f")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // in case someone reads after all: release it so Sway can be stopped
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Write([]byte("x"))
			f.Close()
		}
	})
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	km := []byte("xkb_keymap {\n\txkb_keycodes { include \"evdev+aliases(qwerty)\" };\n\txkb_types { include \"complete\" };\n" +
		"\txkb_compat { include \"complete\" };\n\txkb_symbols { include \"pc+us\" include \"" + fifo + "\" };\n};\n")
	done := make(chan error, 1)
	go func() { done <- b.UseKeymap(km) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("keymap with include taken")
		}
	case <-time.After(5 * time.Second):
		t.Error("UseKeymap hangs")
	}
	if !swayAnswers(dir) {
		t.Fatal("Sway no longer answers")
	}
}

// No keymap switch leaves a descriptor open (before, one plus the compositor's keymap file per switch).
func TestHeadlessKeymapSwitchDoesNotLeakFds(t *testing.T) {
	headlessSway(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	de := headlessXkb(t, "de")
	press := func() {
		b.Inject(input.Event{Kind: input.Key, Code: 30, State: 1})
		b.Inject(input.Event{Kind: input.Key, Code: 30, State: 0})
		time.Sleep(60 * time.Millisecond)
	}
	press()
	time.Sleep(300 * time.Millisecond)
	before := openFds(t)
	const n = 10
	for i := 0; i < n; i++ {
		if err := b.UseKeymap(de); err != nil {
			t.Fatal(err)
		}
		press()
		if err := b.UseKeymap(nil); err != nil {
			t.Fatal(err)
		}
		press()
	}
	time.Sleep(300 * time.Millisecond)
	after := openFds(t)
	if after-before >= n/2 {
		t.Fatalf("%d more descriptors after %d keymap switches", after-before, 2*n)
	}
}

// The same foreign keymap is checked only once, the own one not at all: without xkbcli both still pass.
func TestHeadlessSameKeymapIsNotCheckedAgain(t *testing.T) {
	headlessSway(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	de := headlessXkb(t, "de")
	if err := b.UseKeymap(de); err != nil {
		t.Fatal(err)
	}
	old := xkbcli
	xkbcli = filepath.Join(t.TempDir(), "does-not-exist")
	t.Cleanup(func() { xkbcli = old })
	if err := b.UseKeymap(de); err != nil {
		t.Errorf("same keymap checked again: %v", err)
	}
	if err := b.UseKeymap(b.Keymap()); err != nil {
		t.Errorf("own keymap checked as foreign: %v", err)
	}
	if err := b.UseKeymap(headlessXkb(t, "fr")); err == nil {
		t.Error("new foreign keymap taken without xkbcli")
	}
	if !stillConnected(b, 300*time.Millisecond) {
		t.Fatal("connection ended")
	}
}

func openFds(t *testing.T) int {
	t.Helper()
	es, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range es {
		if l, _ := os.Readlink("/proc/self/fd/" + e.Name()); !strings.HasPrefix(l, "pipe:") {
			n++
		}
	}
	return n
}
