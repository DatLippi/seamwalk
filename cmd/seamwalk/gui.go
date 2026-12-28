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

// ---- Command gui ----

// guiInfo is in gui.json in the runtime folder: whoever opens the interface so finds the running one and opens just
// another window instead of starting a second server. The file can stay behind after SIGKILL or a crash; so
// fetchTicket believes the address only once the server there proves the key.
type guiInfo struct {
	Addr  string `json:"address"`
	Token string `json:"key"`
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
	// Is the server still running? A crash leaves the file behind.
	c, err := net.DialTimeout("tcp", gi.Addr, 400*time.Millisecond)
	if err != nil {
		return guiInfo{}, false
	}
	c.Close()
	return gi, true
}

// fetchTicket gets a one-time ticket from the running interface. The permanent key from gui.json never leaves the
// process: the request carries only a fresh nonce and the proof HMAC(key, nonce), and the ticket counts only when the
// answer carries the server's proof over the same nonce. A foreign program on the port of a crashed interface so
// fails before its window opens.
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
		return "", fmt.Errorf("running interface does not answer: %w", err)
	}
	defer res.Body.Close()
	var out struct {
		Ticket string `json:"ticket"`
		Proof  string `json:"proof"`
		Err    string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&out); err != nil || res.StatusCode != http.StatusOK || out.Ticket == "" {
		return "", fmt.Errorf("running interface gives no ticket (%d %s)", res.StatusCode, ui.Clean(out.Err))
	}
	if !hmac.Equal([]byte(out.Proof), []byte(gui.ServerProof(gi.Token, nonce))) {
		return "", fmt.Errorf("the answer at %s is not from our own interface (proof missing or wrong)", gi.Addr)
	}
	return out.Ticket, nil
}

func cmdGUI(ctx context.Context, args []string) error {
	fs := newFlags("gui", "[--no-window] [--stay]")
	noWindow := fs.Bool("no-window", false, "only print the address, open no window")
	stay := fs.Bool("stay", false, "keep running even when the window is closed")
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
		// gui.json left behind or a foreign program on the old port: start our own interface, it overwrites the
		// file.
		fmt.Fprintln(os.Stderr, "seamwalk gui: "+err.Error()+" – starting a new interface")
	}
	return runGUI(ctx, *noWindow, *stay, nil)
}

// runGUI starts the server and opens the window. Without stay it ends once the window has been closed for a while.
// onReady (tray) gets the function for opening a window.
func runGUI(ctx context.Context, noWindow, stay bool, onReady func(open func() error)) error {
	be := &guiBackend{}
	if _, err := load(); err != nil { // broken config.json: say so at once, not only on the page
		fmt.Fprintln(os.Stderr, "seamwalk gui: "+err.Error()+" – the interface shows the problem")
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
	srv := gui.New(be, token, addr, filepath.Join(cache, "seamwalk", "uploads"))
	os.RemoveAll(filepath.Join(cache, "seamwalk", "uploads")) // leftovers of a crashed run
	// gui sets the time limits for the header and idle connections.
	hs := srv.HTTPServer()

	if path, err := guiInfoPath(); err == nil {
		os.MkdirAll(filepath.Dir(path), 0o700)
		defer os.Remove(filepath.Join(filepath.Dir(path), "window.html"))
		b, _ := json.Marshal(guiInfo{Addr: addr, Token: token, PID: os.Getpid()})
		os.WriteFile(path, b, 0o600)
		defer removeIfUnchanged(path, b)
	}
	// Every window gets its own one-time ticket; the permanent key stays in gui.json.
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
		fmt.Println("  could not open a window (" + err.Error() + ") – address (works once, for two minutes):")
		if url, err := newURL(); err == nil {
			fmt.Println("  " + url)
		}
	}
	if !stay && onReady == nil {
		go func() { // window closed → stop the server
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

// removeIfUnchanged deletes gui.json on exit only while it is still our own: if a newer interface has overwritten it
// in the meantime (because this one did not answer), its file stays.
func removeIfUnchanged(path string, mine []byte) {
	if b, err := os.ReadFile(path); err == nil && string(b) == string(mine) {
		os.Remove(path)
	}
}

// browsers are the browsers with an app window (no toolbar), in the order we try them.
var browsers = []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser", "brave-browser", "brave", "microsoft-edge-stable", "vivaldi"}

// launcherFile writes a start page (0600) into the own runtime folder (0700) that forwards to the interface. The
// browser gets only its path: otherwise the address with the access key would be on its command line, and every
// account on the machine can read that in /proc/<pid>/cmdline.
func launcherFile(url string) (string, error) {
	d, err := config.RuntimeDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(d, "window.html")
	u := html.EscapeString(url)
	page := "<!doctype html><meta charset=utf-8><meta name=referrer content=no-referrer><title>seamwalk</title>" +
		"<meta http-equiv=refresh content=\"0;url=" + u + "\"><a href=\"" + u + "\">Open seamwalk</a>\n"
	tmp, err := os.CreateTemp(d, "window-*.html")
	if err != nil {
		return "", err
	}
	if _, err := tmp.WriteString(page); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	tmp.Close() // CreateTemp creates the file with 0600
	if err := os.Rename(tmp.Name(), p); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return p, nil
}

// openWindow opens the page as a window of its own (Chromium family, `--app`), otherwise in the default browser. The
// browser gets only the path of the start page from launcherFile, never the access key.
func openWindow(url string) error {
	page, err := launcherFile(url)
	if err != nil {
		return fmt.Errorf("start page: %w", err)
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
	return errors.New("no browser found (Chrome, Chromium, Brave or xdg-open)")
}
