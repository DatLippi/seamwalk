// Befehl seamwalk: Maus, Tastatur, Zwischenablage, Dateien und Diktat zwischen Linux-Rechnern teilen.
//
// Alle Befehle sind deutsch; `seamwalk hilfe` listet sie. Der Dienst (`seamwalk dienst`) läuft als
// systemd-User-Unit; die übrigen Befehle sprechen ihn über den Steuer-Socket an oder arbeiten direkt mit den
// Dateien in ~/.config/seamwalk.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

// Version des Programms.
const Version = "0.6.0" // x-release-please-version

type command struct {
	name, args, help string
	run              func(ctx context.Context, args []string) error
}

var commands []command

func init() {
	commands = []command{
		{"pair", "[ADRESSE] [--seite|--ersetzen]", "ohne Adresse: Code zeigen und warten · mit Adresse: Code dort eingeben", cmdPair},
		{"neighbors", "", "gekoppelte Rechner, erreichbar ja/nein, Antwortzeit", cmdNeighbours},
		{"arrange", "[NAME SEITE] [--drueben]", "Karte zeigen · NAME steht links/rechts/oben/unten von hier · --drueben SEITE: über Eck, dort an dieser Kante", cmdArrange},
		{"unpair", "NAME", "Rechner vergessen", cmdUnpair},
		{"find", "", "seamwalk-Rechner im Netz suchen (mDNS bzw. Tailscale)", cmdFind},
		{"status", "[--folgen] [--json|--waybar]", "wer hat die Maus, Kante, Mikro, Diktat", cmdStatus},
		{"send", "DATEI… [--an NAME]", "Dateien dorthin schicken, wo die Maus ist oder zuletzt war (~/Downloads/seamwalk)", cmdSend},
		{"dictation", "toggle", "Aufnahme starten bzw. beenden und Text hier einfügen", cmdDictation},
		{"edge", "MODUS|TASTE [--nachbar NAME]", "nahtlos, halten, umschalten · Taste: druecken, loslassen, wechseln · ein Übergang: auch gesperrt", cmdEdge},
		{"lock", "", "die gekoppelten Rechner mitsperren (für hypridle: lock_cmd)", cmdLock},
		{"refuse", "[NAME] [--minuten N]", "Besuch beenden und den Nachbarn eine Weile nicht hereinlassen (ohne NAME: wer gerade steuert)", cmdRefuse},
		{"gui", "[--kein-fenster] [--bleiben]", "grafische Oberfläche: Anordnung, Koppeln, Dateien, Einstellungen, Prüfung", cmdGUI},
		{"tray", "", "Symbol im Systemabschnitt der Leiste: Maus-Stand, Menü, Klick öffnet die Oberfläche", cmdTray},
		{"daemon", "", "den Dienst im Vordergrund starten (sonst per systemd)", cmdDaemon},
		{"setup", "[--dienst]", "Firewall-Vorschlag, systemd-Unit, Tastenbindungen", cmdSetup},
		{"check", "", "alles durchsehen: Eingabe, Desktop, Diktat, Nachbarn, Grenzen", cmdCheck},
		{"demo", "", "zwei Rechner auf diesem Gerät nachstellen und alles einmal durchspielen", cmdDemo},
	}
}

// signalContext endet bei Strg+C, SIGTERM und SIGHUP (Terminal geschlossen). Jeder Befehl räumt dann über seine
// defer-Aufrufe auf; ohne SIGHUP bliebe z. B. gui.json einer Oberfläche aus einem geschlossenen Terminal liegen.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

func main() {
	ctx, stop := signalContext()
	defer stop()
	args := os.Args[1:]
	if cur, changed := translateOld(args); changed {
		noteRenamed(os.Stderr, args, cur)
		args = cur
	}
	if len(args) == 0 {
		usage(os.Stdout)
		return
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage(os.Stdout)
		return
	case "version", "--version":
		fmt.Println("seamwalk", Version)
		return
	}
	for _, c := range commands {
		if c.name == args[0] {
			if err := c.run(ctx, args[1:]); err != nil {
				if errors.Is(err, errHelp) {
					return
				}
				if errors.Is(err, errQuiet) {
					os.Exit(1)
				}
				fmt.Fprintln(os.Stderr, ui.Bad("seamwalk "+c.name+": ")+err.Error())
				os.Exit(1)
			}
			return
		}
	}
	fmt.Fprintf(os.Stderr, "%s unbekannter Befehl %q", ui.Bad("seamwalk:"), args[0])
	if s := suggest(args[0]); s != "" {
		fmt.Fprintf(os.Stderr, " – meintest du %s?", ui.Accent("seamwalk "+s))
	}
	fmt.Fprintln(os.Stderr, "\n"+ui.Dim("  alle Befehle: seamwalk hilfe"))
	os.Exit(2)
}

// errQuiet: Fehler wurde schon ausgegeben.
var errQuiet = errors.New("")

// errHelp: die Hilfe eines Befehls wurde gezeigt; Ende ohne Fehler.
var errHelp = errors.New("hilfe")

func usage(w io.Writer) {
	fmt.Fprintln(w, ui.Bold("seamwalk")+" – Maus, Tastatur, Zwischenablage, Dateien und Diktat über mehrere Linux-Rechner")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  Zum Start: auf Rechner A "+ui.Accent("seamwalk koppeln")+", auf Rechner B "+ui.Accent("seamwalk koppeln A")+" und den Code eintippen.")
	fmt.Fprintln(w, "  Ausprobieren ohne zweiten Rechner: "+ui.Accent("seamwalk vorfuehren"))
	fmt.Fprintln(w)
	for _, c := range commands {
		left := c.name
		if c.args != "" {
			left += " " + c.args
		}
		fmt.Fprintf(w, "  %-38s %s\n", left, ui.Dim(c.help))
	}
	fmt.Fprintln(w)
	cfgPath := "~/.config/seamwalk/config.json"
	if d, err := config.Dir(); err == nil {
		cfgPath = filepath.Join(d, "config.json")
		if h, err := os.UserHomeDir(); err == nil && strings.HasPrefix(cfgPath, h+"/") {
			cfgPath = "~" + cfgPath[len(h):]
		}
	}
	fmt.Fprintln(w, ui.Dim("  Einstellungen: "+cfgPath+" · Hilfe zu einem Befehl: seamwalk BEFEHL --hilfe"))
}

func suggest(s string) string {
	best, bestD := "", 3
	for _, c := range commands {
		if d := distance(s, c.name); d < bestD {
			best, bestD = c.name, d
		}
	}
	return best
}

func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// env ist, was fast jeder Befehl braucht.
type env struct {
	dir   string
	cfg   config.Config
	id    *identity.Identity
	store *trust.Store
	// gui sagt, dass die Oberfläche koppelt: Hinweise nennen dann Schalter statt Terminal-Befehle.
	gui bool
}

func load() (*env, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, err
	}
	id, err := identity.LoadOrCreate(dir, cfg.Name)
	if err != nil {
		return nil, err
	}
	store, err := trust.Open(dir)
	if err != nil {
		return nil, err
	}
	return &env{dir: dir, cfg: cfg, id: id, store: store}, nil
}

// newFlags baut einen FlagSet mit deutscher Hilfe; Flags dürfen vor und nach den Argumenten stehen.
func newFlags(name, usageLine string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // Fehlermeldungen übersetzt und druckt parse selbst, sonst kämen sie englisch und doppelt
	fs.Usage = func() {
		fmt.Fprintf(os.Stdout, "Aufruf: seamwalk %s %s\n", name, usageLine)
		fs.VisitAll(func(f *flag.Flag) {
			if f.Name == "hilfe" {
				return
			}
			left := "--" + f.Name
			if _, isBool := f.Value.(interface{ IsBoolFlag() bool }); !isBool {
				left += " WERT"
			}
			fmt.Fprintf(os.Stdout, "  %-18s %s\n", left, f.Usage)
		})
	}
	fs.Bool("hilfe", false, "diese Hilfe")
	return fs
}

// parse erlaubt Flags auch nach Positionsargumenten.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, errHelp // --help wie --hilfe: Hilfe gezeigt, kein Fehler
			}
			return nil, flagError(err) // die Aufrufhilfe hat das flag-Paket schon gedruckt
		}
		if fs.Lookup("hilfe").Value.String() == "true" {
			fs.Usage()
			return nil, errHelp
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

func joinNames(ps []trust.Peer) string {
	var n []string
	for _, p := range ps {
		n = append(n, p.Name)
	}
	return strings.Join(n, ", ")
}

// flagError übersetzt die englischen Meldungen des flag-Pakets.
func flagError(err error) error {
	msg := err.Error()
	if rest, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return fmt.Errorf("--%s braucht einen Wert", rest)
	}
	if rest, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return fmt.Errorf("unbekannte Option --%s", rest)
	}
	return err
}
