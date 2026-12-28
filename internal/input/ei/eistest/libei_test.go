package eistest

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input/ei/frame"
)

// The fake is only worth something if it speaks the real protocol: the client of libei (ei-debug-events, package libei)
// must understand it. Skipped where libei is not installed.
func TestRealLibeiUnderstandsTheFake(t *testing.T) {
	bin, err := exec.LookPath("ei-debug-events")
	if err != nil {
		t.Skip("ei-debug-events (libei) is not installed")
	}
	for _, role := range []string{"--receiver", "--sender"} {
		t.Run(role, func(t *testing.T) {
			s, c, err := Pair(Options{Regions: []Region{{0, 0, 1280, 800}, {1280, 0, 1024, 768}}})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			f, err := c.File()
			if err != nil {
				t.Fatal(err)
			}
			c.Close()
			var out bytes.Buffer
			cmd := exec.Command(bin, "--socketfd=3", role)
			cmd.ExtraFiles, cmd.Stdout, cmd.Stderr = []*os.File{f}, &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			f.Close()
			if !s.Wait(func(v View) bool { return v.Devices == 3 }) {
				cmd.Process.Kill()
				cmd.Wait()
				t.Fatalf("no devices bound: %+v\n%s", s.View(), out.String())
			}
			want := []string{"test pointer", "test keyboard", "test absolute", "w: 1280, h: 800", "x: 1280, y: 0, w: 1024"}
			if role == "--receiver" {
				s.Start("pointer", 5)
				s.Event("pointer", "ei_pointer", 1, Two(-3, 8))
				s.Event("pointer", "ei_button", 1, Code(272, 1))
				s.Event("pointer", "ei_scroll", 2, func(w *frame.Writer) { w.Int(0).Int(-120) })
				s.Start("keyboard", 5)
				s.Event("keyboard", "ei_keyboard", 2, Code(30, 1))
				s.Mods(1, 0, 0, 0)
				s.Stop("pointer")
				want = append(want, "START_EMULATING", "POINTER_MOTION", "BUTTON", "SCROLL_DISCRETE", "KEYBOARD_KEY", "MODIFIERS", "STOP_EMULATING")
			}
			s.Pause("pointer")
			s.Remove("absolute")
			s.Ping()
			if !s.Wait(func(v View) bool { return v.Pongs == 1 }) {
				t.Error("ping not answered")
			}
			time.Sleep(100 * time.Millisecond) // lets it print
			s.Disconnect(0, "")
			end := time.AfterFunc(5*time.Second, func() { cmd.Process.Kill() })
			cmd.Wait()
			end.Stop()
			text := strings.ToUpper(out.String())
			for _, w := range append(want, "PAUSED", "REMOVED", "DISCONNECT") {
				if !strings.Contains(text, strings.ToUpper(w)) {
					t.Errorf("%q missing", w)
				}
			}
			for _, w := range []string{"BUG", "ERROR", "INVALID", "UNEXPECTED"} {
				if strings.Contains(text, w) {
					t.Errorf("libei complains (%s)", w)
				}
			}
			if v := s.View(); len(v.Wrong) > 0 {
				t.Errorf("the fake complains about libei: %v", v.Wrong)
			}
			if t.Failed() {
				t.Log(out.String())
			}
		})
	}
}
