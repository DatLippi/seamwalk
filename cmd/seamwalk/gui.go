package main

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/ui"
)

// ---- Befehl gui ----

// guiInfo steht in gui.json im Laufzeit-Ordner: Wer die Oberfläche öffnet, findet so die laufende und öffnet nur ein
// weiteres Fenster, statt einen zweiten Server zu starten. Die Datei kann nach SIGKILL oder Absturz liegen bleiben;
// fetchTicket glaubt der Adresse deshalb erst, wenn der Server dort den Schlüssel beweist.
type guiInfo struct {
	Addr  string `json:"adresse"`
	Token string `json:"schluessel"`
	PID   int    `json:"pid"`
}

func guiInfoPath() (string, error) {
	d, err := config.RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "gui.json"), nil
}

func readGUIInfo() (guiInfo, bool) {
	path, err := guiInfoPath()
	if err != nil {
		return guiInfo{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return guiInfo{}, false
	}
	var gi guiInfo
	if json.Unmarshal(b, &gi) != nil || gi.Addr == "" || gi.Token == "" {
		return guiInfo{}, false
	}
	// Läuft der Server noch? Ein Absturz hinterlässt die Datei.
	c, err := net.DialTimeout("tcp", gi.Addr, 400*time.Millisecond)
	if err != nil {
		return guiInfo{}, false
	}
	c.Close()
	return gi, true
}

// fetchTicket holt bei der laufenden Oberfläche ein Einmal-Ticket. Der Dauer-Schlüssel aus gui.json verlässt den
// Prozess nicht: Die Anfrage trägt nur eine frische Nonce und den Beleg HMAC(Schlüssel, Nonce), und das Ticket gilt erst,
// wenn die Antwort den Beweis des Servers über dieselbe Nonce trägt. Ein fremdes Programm auf dem Port einer
// abgestürzten Oberfläche fällt so durch, bevor sein Fenster aufgeht.
func fetchTicket(gi guiInfo) (string, error) {
	nonce, err := gui.NewNonce()
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+gi.Addr+"/api/ticket", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set(gui.NonceHeader, nonce)
	req.Header.Set(gui.ProofHeader, gui.TicketProof(gi.Token, nonce))
	res, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return "", fmt.Errorf("laufende Oberfläche antwortet nicht: %w", err)
	}
	defer res.Body.Close()
	var out struct {
		Ticket string `json:"ticket"`
		Proof  string `json:"beweis"`
		Err    string `json:"fehler"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&out); err != nil || res.StatusCode != http.StatusOK || out.Ticket == "" {
		return "", fmt.Errorf("laufende Oberfläche gibt kein Ticket (%d %s)", res.StatusCode, ui.Clean(out.Err))
	}
	if !hmac.Equal([]byte(out.Proof), []byte(gui.ServerProof(gi.Token, nonce))) {
		return "", fmt.Errorf("unter %s antwortet nicht die eigene Oberfläche (Beweis fehlt oder falsch)", gi.Addr)
	}
	return out.Ticket, nil
}

func cmdGUI(ctx context.Context, args []string) error {
	fs := newFlags("gui", "[--kein-fenster] [--bleiben]")
	noWindow := fs.Bool("kein-fenster", false, "nur die Adresse nennen, kein Fenster öffnen")
	stay := fs.Bool("bleiben", false, "weiterlaufen, auch wenn das Fenster zu ist")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if gi, ok := readGUIInfo(); ok {
		t, err := fetchTicket(gi)
		if err == nil {
			url := gui.URL(gi.Addr, t)
			if *noWindow {
				fmt.Println(url)
				return nil
			}
			return openWindow(url)
		}
		// Liegengebliebene gui.json oder fremdes Programm auf dem alten Port: eigene Oberfläche starten, sie
		// überschreibt die Datei.
		fmt.Fprintln(os.Stderr, "seamwalk gui: "+err.Error()+" – starte eine neue Oberfläche")
	}
	return runGUI(ctx, *noWindow, *stay, nil)
}

// runGUI startet den Server und öffnet das Fenster. Ohne stay endet er, sobald das Fenster eine Weile zu ist.
// onReady (Tray) bekommt die Funktion zum Öffnen eines Fensters.
func runGUI(ctx context.Context, noWindow, stay bool, onReady func(open func() error)) error {
	be := &guiBackend{}
	if _, err := load(); err != nil { // kaputte config.json: gleich sagen, nicht erst in der Seite
		fmt.Fprintln(os.Stderr, "seamwalk gui: "+err.Error()+" – die Oberfläche zeigt das Problem")
	}
	token, err := gui.NewToken()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	addr := ln.Addr().String()
	cache, _ := os.UserCacheDir()
	srv := gui.New(be, token, addr, filepath.Join(cache, "seamwalk", "hochgeladen"))
	os.RemoveAll(filepath.Join(cache, "seamwalk", "hochgeladen")) // Reste eines abgestürzten Laufs
	// Zeitgrenzen für Kopf und untätige Verbindungen setzt gui.
	hs := srv.HTTPServer()

	if path, err := guiInfoPath(); err == nil {
		os.MkdirAll(filepath.Dir(path), 0o700)
		defer os.Remove(filepath.Join(filepath.Dir(path), "fenster.html"))
		b, _ := json.Marshal(guiInfo{Addr: addr, Token: token, PID: os.Getpid()})
		os.WriteFile(path, b, 0o600)
		defer removeIfUnchanged(path, b)
	}
	// Jedes Fenster bekommt ein eigenes Einmal-Ticket; der Dauer-Schlüssel bleibt in gui.json.
	newURL := func() (string, error) {
		t, err := srv.Ticket()
		if err != nil {
			return "", err
		}
		return gui.URL(addr, t), nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		hs.Shutdown(sctx)
	}()
	open := func() error {
		url, err := newURL()
		if err != nil {
			return err
		}
		return openWindow(url)
	}
	if onReady != nil {
		onReady(open)
	}
	if noWindow {
		if onReady == nil {
			if url, err := newURL(); err == nil {
				fmt.Println(url)
			}
		}
	} else if err := open(); err != nil {
		fmt.Println("  Fenster ließ sich nicht öffnen (" + err.Error() + ") – Adresse (gilt einmal, zwei Minuten):")
		if url, err := newURL(); err == nil {
			fmt.Println("  " + url)
		}
	}
	if !stay && onReady == nil {
		go func() { // Fenster zu → Server beenden
			start := time.Now()
			for ctx.Err() == nil {
				time.Sleep(time.Second)
				if srv.Clients() == 0 && time.Since(srv.LastSeen()) > 20*time.Second && time.Since(start) > 20*time.Second {
					cancel()
					return
				}
			}
		}()
	}
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// removeIfUnchanged löscht gui.json beim Beenden nur, wenn sie noch die eigene ist: Hat inzwischen eine neuere Oberfläche
// sie überschrieben (weil diese hier nicht antwortete), bleibt deren Datei stehen.
func removeIfUnchanged(path string, mine []byte) {
	if b, err := os.ReadFile(path); err == nil && string(b) == string(mine) {
		os.Remove(path)
	}
}

// browsers sind die Browser mit App-Fenster (ohne Leiste), in der Reihenfolge, in der wir sie versuchen.
var browsers = []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser", "brave-browser", "brave", "microsoft-edge-stable", "vivaldi"}

// launcherFile schreibt eine Startseite (0600) in den eigenen Laufzeitordner (0700), die zur Oberfläche weiterleitet.
// Der Browser bekommt nur ihren Pfad: Die Adresse mit dem Zugangsschlüssel stünde sonst in seiner Befehlszeile, und
// die kann jedes Konto auf dem Rechner in /proc/<pid>/cmdline lesen.
func launcherFile(url string) (string, error) {
	d, err := config.RuntimeDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(d, "fenster.html")
	u := html.EscapeString(url)
	page := "<!doctype html><meta charset=utf-8><meta name=referrer content=no-referrer><title>seamwalk</title>" +
		"<meta http-equiv=refresh content=\"0;url=" + u + "\"><a href=\"" + u + "\">seamwalk öffnen</a>\n"
	tmp, err := os.CreateTemp(d, "fenster-*.html")
	if err != nil {
		return "", err
	}
	if _, err := tmp.WriteString(page); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	tmp.Close() // CreateTemp legt die Datei mit 0600 an
	if err := os.Rename(tmp.Name(), p); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return p, nil
}

// openWindow öffnet die Seite als eigenes Fenster (Chromium-Familie, `--app`), sonst im Standardbrowser. Der Browser
// bekommt nur den Pfad der Startseite aus launcherFile, nie den Zugangsschlüssel.
func openWindow(url string) error {
	page, err := launcherFile(url)
	if err != nil {
		return fmt.Errorf("Startseite: %w", err)
	}
	url = "file://" + page
	start := func(name string, args ...string) error {
		c := exec.Command(name, args...)
		c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := c.Start(); err != nil {
			return err
		}
		go c.Wait()
		return nil
	}
	if b := os.Getenv("SEAMWALK_BROWSER"); b != "" {
		return start(b, url)
	}
	for _, b := range browsers {
		if p, err := exec.LookPath(b); err == nil {
			return start(p, "--app="+url, "--window-size=1120,780", "--class=seamwalk")
		}
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		return start(p, url)
	}
	return errors.New("kein Browser gefunden (Chrome, Chromium, Brave oder xdg-open)")
}
