package wayland

// Prüfungen gegen einen echten, unsichtbaren Sway, den der Test selbst startet (WLR_BACKENDS=headless, eigener
// XDG_RUNTIME_DIR). Laufen nur mit SEAMWALK_KOPFLOS=1 und installiertem sway, swaymsg und xkbcli; tests/kopflos.sh
// (Szenario fremde_belegung) setzt das. Fassen den echten Desktop nicht an.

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

func kopflosXkb(t *testing.T, layout string) []byte {
	t.Helper()
	km, err := exec.Command("xkbcli", "compile-keymap", "--layout", layout).Output()
	if err != nil {
		t.Fatalf("xkbcli: %v", err)
	}
	return km
}

// kopflosSway startet einen unsichtbaren Sway samt Sitz (virtuelle Tastatur mit Belegung us), lenkt
// WAYLAND_DISPLAY und XDG_RUNTIME_DIR dorthin und liefert seinen Ordner.
func kopflosSway(t *testing.T) string {
	t.Helper()
	if os.Getenv("SEAMWALK_KOPFLOS") != "1" {
		t.Skip("nur mit SEAMWALK_KOPFLOS=1 (tests/kopflos.sh fremde_belegung)")
	}
	for _, p := range []string{"sway", "swaymsg", "xkbcli"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " fehlt")
		}
	}
	base := os.Getenv("KOPFLOS_RUN")
	if base == "" {
		base = os.Getenv("XDG_RUNTIME_DIR")
	}
	dir, err := os.MkdirTemp(base, "w") // kurz: Wayland-Sockets vertragen höchstens 108 Zeichen Pfad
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
		t.Fatalf("Sway startet nicht:\n%s", b)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	kopflosSeat(t)
	return dir
}

// kopflosSeat gibt dem Sitz eine Tastatur und einen Zeiger (wie tests/kopflos/sitz), damit er eine Belegung hat.
func kopflosSeat(t *testing.T) {
	t.Helper()
	km := append(kopflosXkb(t, "us"), 0)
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
	fd, err := unix.MemfdCreate("sitz", unix.MFD_CLOEXEC)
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

// swayAnswers sagt, ob Sway innerhalb von 3 s auf eine IPC-Anfrage antwortet (also nicht in seiner Hauptschleife hängt).
func swayAnswers(dir string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, "sway-ipc.*.sock"))
	if len(m) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "swaymsg", "-s", m[0], "-t", "get_version").Run() == nil
}

// stillConnected liest d lang die Ereignisse des Backends; false, wenn die Verbindung zum Compositor dabei endet.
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

// Eine Belegung, die nicht übersetzt, kostet nicht die Wayland-Verbindung: UseKeymap weist sie ab, und das Backend
// spielt mit der bisherigen Belegung weiter ein (vorher trennte der Compositor, der Dienst startete immer neu).
func TestKopflosBrokenForeignKeymapKeepsConnection(t *testing.T) {
	kopflosSway(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.UseKeymap([]byte("xkb_keymap { kaputt };")); err == nil {
		t.Error("kaputte Belegung angenommen")
	}
	if !stillConnected(b, time.Second) {
		t.Fatal("Verbindung zum Compositor nach kaputter Belegung beendet")
	}
	if err := b.UseKeymap(kopflosXkb(t, "de")); err != nil {
		t.Fatalf("danach keine gültige Belegung mehr: %v", err)
	}
	if !stillConnected(b, 300*time.Millisecond) {
		t.Fatal("Verbindung nach gültiger Belegung beendet")
	}
}

// Eine Belegung mit include auf eine FIFO ohne Schreiber erreicht weder den Compositor noch xkbcli; Sway antwortet
// weiter (vorher hing seine Hauptschleife, bis jemand in die FIFO schrieb).
func TestKopflosIncludeOnFifoDoesNotFreezeCompositor(t *testing.T) {
	dir := kopflosSway(t)
	fifo := filepath.Join(dir, "f")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // falls doch jemand liest: lösen, damit Sway beendet werden kann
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
			t.Error("Belegung mit include angenommen")
		}
	case <-time.After(5 * time.Second):
		t.Error("UseKeymap hängt")
	}
	if !swayAnswers(dir) {
		t.Fatal("Sway antwortet nicht mehr")
	}
}

// Jeder Belegungswechsel lässt keinen Deskriptor offen (vorher einer samt Belegungsdatei des Compositors je Wechsel).
func TestKopflosKeymapSwitchDoesNotLeakFds(t *testing.T) {
	kopflosSway(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	de := kopflosXkb(t, "de")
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
		t.Fatalf("%d Deskriptoren mehr nach %d Belegungswechseln", after-before, 2*n)
	}
}

// Dieselbe fremde Belegung wird nur einmal geprüft, die eigene gar nicht: Ohne xkbcli kommen beide noch durch.
func TestKopflosSameKeymapIsNotCheckedAgain(t *testing.T) {
	kopflosSway(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	de := kopflosXkb(t, "de")
	if err := b.UseKeymap(de); err != nil {
		t.Fatal(err)
	}
	old := xkbcli
	xkbcli = filepath.Join(t.TempDir(), "gibt-es-nicht")
	t.Cleanup(func() { xkbcli = old })
	if err := b.UseKeymap(de); err != nil {
		t.Errorf("dieselbe Belegung noch einmal geprüft: %v", err)
	}
	if err := b.UseKeymap(b.Keymap()); err != nil {
		t.Errorf("eigene Belegung als fremde geprüft: %v", err)
	}
	if err := b.UseKeymap(kopflosXkb(t, "fr")); err == nil {
		t.Error("neue fremde Belegung ohne xkbcli angenommen")
	}
	if !stillConnected(b, 300*time.Millisecond) {
		t.Fatal("Verbindung beendet")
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
