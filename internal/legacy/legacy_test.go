package legacy_test

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/legacy"
	"github.com/datlippi/seamwalk/internal/trust"
)

// copyFixture copies testdata/v0.6.0 (written by the 0.6.0 binary, names and addresses anonymized) into a new folder.
func copyFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join("testdata", "v0.6.0")
	ents, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestMigrateKeepsEverySetting loads a 0.6.0 folder after Migrate and checks each value against what it meant in
// 0.6.0 (worked out by hand from testdata/v0.6.0).
func TestMigrateKeepsEverySetting(t *testing.T) {
	dir := copyFixture(t)
	if !legacy.Pending(dir) {
		t.Fatal("Pending = false on a 0.6.0 folder")
	}
	done, err := legacy.Migrate(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"config.json", "karte.json → map.json", legacy.LocksRemoved, "peers.json"}
	if !reflect.DeepEqual(done, want) {
		t.Fatalf("Migrate = %q, want %q", done, want)
	}
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantCfg := config.Config{
		Name: "machine-a", Port: 45101, PairPort: 45102, Net: config.NetLAN, Seat: true, Edge: config.EdgeHold,
		ClipMaxBytes: 20971520, ClipSync: true, Announce: false, SharedLock: true, Desktop: "fake",
		Downloads: "/home/user/Downloads/seamwalk", ReleaseKey: 70, ReleaseEsc: false, ArrangeLocked: true,
		Dictation: config.Dictation{Server: "", Backend: "fake", Mic: config.MicSeat, Lend: config.LendAll, Lang: "de",
			Model: "/home/user/models/ggml-base.bin"},
	}
	if !reflect.DeepEqual(c, wantCfg) {
		t.Fatalf("config after migration:\n got %+v\nwant %+v", c, wantCfg)
	}
	st, err := trust.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	peers := st.List()
	if len(peers) != 3 {
		t.Fatalf("%d peers, want 3", len(peers))
	}
	b, _ := st.Get("machine-b")
	if b.Fingerprint == "" || b.Addr != "192.0.2.11" || b.Port != 45111 || b.Side != trust.Left || b.Edge != config.EdgeToggle || b.SideSet != 1797838017904 {
		t.Fatalf("machine-b after migration: %+v", b)
	}
	c2, _ := st.Get("machine-c")
	if c2.Side != trust.Bottom || c2.Edge != "" || c2.Addr != "192.0.2.12" {
		t.Fatalf("machine-c after migration: %+v", c2)
	}
	d, _ := st.Get("machine-d")
	if d.Side != trust.Top || !d.Seat || !d.SideByMap || d.Edge != config.EdgeLocked || d.SideThere != trust.Right || !d.Away || d.Port != 4243 {
		t.Fatalf("machine-d after migration: %+v", d)
	}
	hints, err := os.ReadFile(filepath.Join(dir, "map.json"))
	if err != nil || !strings.Contains(string(hints), "machine-x") {
		t.Fatalf("map.json = %q, %v", hints, err)
	}
	for _, f := range []string{"config.json", "peers.json"} {
		if _, err := os.Stat(filepath.Join(dir, f+legacy.BackupSuffix)); err != nil {
			t.Fatalf("no backup of %s: %v", f, err)
		}
	}
}

// TestMigrateLeavesNoOldName: after Migrate, no old key or value is left in config.json or peers.json, and a second
// run changes nothing (idempotent).
func TestMigrateLeavesNoOldName(t *testing.T) {
	dir := copyFixture(t)
	if _, err := legacy.Migrate(dir); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, f := range []string{"config.json", "peers.json", "map.json"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		before[f] = b
		for _, old := range []string{"kante", "seite", "platz", "netz", "diktat", "mikro", "sprache", "fingerabdruck", "adresse",
			"abseits", "drueben", "notbremse", "zwischenablage", "kopplungs", "anordnung", "sperre", "halten", "umschalten",
			"gesperrt", "links", "rechts", "oben", "unten", "alle\""} {
			if strings.Contains(string(b), old) {
				t.Errorf("%s still holds %q:\n%s", f, old, b)
			}
		}
	}
	if legacy.Pending(dir) {
		t.Fatal("Pending = true after Migrate")
	}
	done, err := legacy.Migrate(dir)
	if err != nil || len(done) != 0 {
		t.Fatalf("second Migrate = %q, %v; want nothing", done, err)
	}
	for f, b := range before {
		a, _ := os.ReadFile(filepath.Join(dir, f))
		if string(a) != string(b) {
			t.Fatalf("second Migrate changed %s", f)
		}
	}
}

// TestMigrateCurrentFolderUntouched: a folder written by this version is not Pending and Migrate writes nothing.
func TestMigrateCurrentFolderUntouched(t *testing.T) {
	dir := t.TempDir()
	if err := config.Save(dir, config.Default("machine-a")); err != nil {
		t.Fatal(err)
	}
	st, err := trust.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Add(trust.Peer{Name: "machine-b", Fingerprint: strings.Repeat("ab:", 31) + "ab", Addr: "192.0.2.2", Port: 4243, Side: trust.Right, Edge: config.EdgeHold}); err != nil {
		t.Fatal(err)
	}
	if legacy.Pending(dir) {
		t.Fatal("Pending = true on a current folder")
	}
	done, err := legacy.Migrate(dir)
	if err != nil || len(done) != 0 {
		t.Fatalf("Migrate = %q, %v", done, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json"+legacy.BackupSuffix)); err == nil {
		t.Fatal("backup written for a current folder")
	}
}

// TestMigrateKeepsUnreadableFile: a broken config.json stays as it is and the error names it.
func TestMigrateKeepsUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"kante": `), 0o600)
	_, err := legacy.Migrate(dir)
	if err == nil || !strings.Contains(err.Error(), "config.json") {
		t.Fatalf("err = %v, want one naming config.json", err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if string(b) != `{"kante": ` {
		t.Fatalf("broken file changed to %q", b)
	}
}

// TestMigrateKeepsPermissions: peers.json stays 0600.
func TestMigrateKeepsPermissions(t *testing.T) {
	dir := copyFixture(t)
	if _, err := legacy.Migrate(dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"peers.json", "peers.json" + legacy.BackupSuffix} {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v, mode %v", f, err, st.Mode())
		}
	}
}

// TestOldServiceRunning sees a listener on the old socket name and nothing on a stale file.
func TestOldServiceRunning(t *testing.T) {
	dir, err := os.MkdirTemp("", "swk") // short path: unix socket paths are limited to 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if legacy.OldServiceRunning(dir) {
		t.Fatal("running without a socket")
	}
	ln, err := net.Listen("unix", filepath.Join(dir, legacy.OldSocket))
	if err != nil {
		t.Fatal(err)
	}
	if !legacy.OldServiceRunning(dir) {
		t.Fatal("listener not seen")
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	if legacy.OldServiceRunning(dir) {
		t.Fatal("stale socket file seen as running")
	}
}

var _ = json.Valid

// TestMigrateEveryOldValue: each old value of edge, side, mic and lend_mic maps to its current value.
func TestMigrateEveryOldValue(t *testing.T) {
	for _, c := range []struct{ old, key, want string }{
		{`{"kante":"nahtlos"}`, "edge", "seamless"}, {`{"kante":"halten"}`, "edge", "hold"},
		{`{"kante":"umschalten"}`, "edge", "toggle"},
		{`{"diktat":{"mikro":"ziel"}}`, "mic", "target"}, {`{"diktat":{"mikro":"platz"}}`, "mic", "seat"},
		{`{"diktat":{"mikro":"machine-b"}}`, "mic", "machine-b"},
		{`{"diktat":{"mikro_verleihen":"platz"}}`, "lend_mic", "seat"}, {`{"diktat":{"mikro_verleihen":"alle"}}`, "lend_mic", "all"},
		{`{"diktat":{"mikro_verleihen":"aus"}}`, "lend_mic", "off"},
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "config.json"), []byte(c.old), 0o600)
		if _, err := legacy.Migrate(dir); err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
		json.Unmarshal(b, &m)
		got := m[c.key]
		if d, ok := m["dictation"].(map[string]any); ok {
			got = d[c.key]
		}
		if got != c.want {
			t.Errorf("%s: %s = %v, want %s", c.old, c.key, got, c.want)
		}
	}
	for old, want := range map[string]string{"links": "left", "rechts": "right", "oben": "top", "unten": "bottom"} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "peers.json"), []byte(`[{"name":"b","seite":"`+old+`","seite_drueben":"`+old+`","kante":"gesperrt"}]`), 0o600)
		if _, err := legacy.Migrate(dir); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "peers.json"))
		if !strings.Contains(string(b), `"side": "`+want+`"`) || !strings.Contains(string(b), `"side_there": "`+want+`"`) || !strings.Contains(string(b), `"edge": "locked"`) {
			t.Errorf("%s: %s", old, b)
		}
	}
}

// TestMigrateCurrentKeyWins: a file that already holds a current key keeps its value; the old key is dropped.
func TestMigrateCurrentKeyWins(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"edge":"hold","kante":"umschalten"}`), 0o600)
	if _, err := legacy.Migrate(dir); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(b), `"edge": "hold"`) || strings.Contains(string(b), "kante") {
		t.Fatalf("config.json = %s", b)
	}
}

// TestMigrateKeepsCurrentMapFile: when map.json exists, karte.json does not replace it.
func TestMigrateKeepsCurrentMapFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "map.json"), []byte(`{"new":{"x":1,"y":0}}`), 0o600)
	os.WriteFile(filepath.Join(dir, "karte.json"), []byte(`{"old":{"x":2,"y":0}}`), 0o600)
	legacy.Migrate(dir)
	b, _ := os.ReadFile(filepath.Join(dir, "map.json"))
	if !strings.Contains(string(b), "new") {
		t.Fatalf("map.json replaced: %s", b)
	}
}

// TestPendingSeesOldKeysAlone: a folder whose only old part is a key in config.json or peers.json is pending.
func TestPendingSeesOldKeysAlone(t *testing.T) {
	for file, body := range map[string]string{"config.json": `{"kante":"hold"}`, "peers.json": `[{"name":"b","seite":"left"}]`} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600)
		if !legacy.Pending(dir) {
			t.Errorf("Pending = false with only an old key in %s", file)
		}
	}
}

// TestMigrateFollowsSymlink: a config.json or peers.json that is a symlink (dotfiles kept elsewhere) is rewritten at
// its target, the backup lies next to the target, and the link stays a link.
func TestMigrateFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	store := t.TempDir()
	files := map[string]string{
		"config.json": `{"kante":"halten"}`,             // german-ok: 0.6 settings
		"peers.json":  `[{"name":"b","seite":"links"}]`, // german-ok: 0.6 settings
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(store, name), []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(store, name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := legacy.Migrate(dir); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		st, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s is no longer a symlink: %v %v", name, err, st.Mode())
		}
		bak, err := os.ReadFile(filepath.Join(store, name+legacy.BackupSuffix))
		if err != nil || string(bak) != body {
			t.Fatalf("%s: backup next to the target = %q, %v", name, bak, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, name+legacy.BackupSuffix)); err == nil {
			t.Errorf("%s: backup written next to the link", name)
		}
		if _, err := os.Lstat(filepath.Join(store, name+".new")); err == nil {
			t.Errorf("%s: temporary file left", name)
		}
		tgt, err := os.Stat(filepath.Join(store, name))
		if err != nil || tgt.Mode().Perm() != 0o640 {
			t.Errorf("%s: target mode %v, %v", name, tgt.Mode(), err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(b), `"edge": "hold"`) {
		t.Fatalf("config.json = %s", b)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "peers.json"))
	if !strings.Contains(string(b), `"side": "left"`) {
		t.Fatalf("peers.json = %s", b)
	}
	if legacy.Pending(dir) {
		t.Fatal("still pending after migrating through the links")
	}
}

// After an update the service, the tray and a command run Migrate on the same folder at once; none may fail and
// exactly one reports the rewrite.
func TestMigrateConcurrently(t *testing.T) {
	for round := 0; round < 20; round++ {
		dir := copyFixture(t)
		const n = 8
		var wg sync.WaitGroup
		var mu sync.Mutex
		reported := 0
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				done, err := legacy.Migrate(dir)
				if err != nil {
					t.Errorf("round %d: %v", round, err)
				}
				mu.Lock()
				if len(done) > 0 {
					reported++
				}
				mu.Unlock()
			}()
		}
		wg.Wait()
		if reported != 1 {
			t.Fatalf("round %d: %d of %d runs reported a rewrite, want 1", round, reported, n)
		}
		if legacy.Pending(dir) {
			t.Fatalf("round %d: still pending after the runs", round)
		}
	}
}

// A karte.json left next to an existing map.json is kept for the owner, but it leaves nothing pending.
func TestPendingIgnoresOldMapNextToCurrent(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"karte.json", "map.json"} { // german-ok: old 0.6 file name
		if err := os.WriteFile(filepath.Join(dir, f), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if legacy.Pending(dir) {
		t.Fatal("pending with a current map.json next to the old one")
	}
}
