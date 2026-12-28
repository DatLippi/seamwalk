// Command seamwalk shares mouse, keyboard, clipboard, files and dictation between Linux machines.
//
// `seamwalk help` lists the commands. The service (`seamwalk daemon`) runs as a systemd user unit; the other commands
// talk to it over the control socket or work directly with the files in ~/.config/seamwalk.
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

// Version of the program.
const Version = "0.7.0" // x-release-please-version

type command struct {
	name, args, help string
	run              func(ctx context.Context, args []string) error
}

var commands []command

func init() {
	commands = []command{
		{"pair", "[ADDRESS] [--side SIDE] [--replace]", "show a code and wait, or join ADDRESS with its code", cmdPair},
		{"neighbors", "", "paired machines, online or not, response time", cmdNeighbors},
		{"arrange", "[NAME SIDE] [--there SIDE]", "show the map, or put NAME left/right/top/bottom of here", cmdArrange},
		{"unpair", "NAME", "forget a machine", cmdUnpair},
		{"find", "", "look for seamwalk machines (mDNS or Tailscale)", cmdFind},
		{"status", "[--follow] [--json|--waybar]", "who has the mouse, edge, mic, dictation", cmdStatus},
		{"send", "FILE... [--to NAME]", "send files to where the mouse is or last was", cmdSend},
		{"dictation", "toggle", "start or stop a recording and paste the text here", cmdDictation},
		{"edge", "MODE|KEY [--neighbor NAME]", "edge mode seamless, hold or toggle; edge key press, release or switch", cmdEdge},
		{"lock", "", "lock the paired machines too (for hypridle: lock_cmd)", cmdLock},
		{"refuse", "[NAME] [--minutes N]", "end a visit and keep that neighbor out for a while", cmdRefuse},
		{"gui", "[--no-window] [--stay]", "interface for layout, pairing, files, settings, check", cmdGUI},
		{"tray", "", "icon in the system tray; a click opens the interface", cmdTray},
		{"daemon", "", "run the service in the foreground (systemd normally does)", cmdDaemon},
		{"setup", "[--service|--mouse]", "firewall proposal, systemd units, key bindings; permission for the mouse on KDE and GNOME", cmdSetup},
		{"check", "", "look over input, desktop, dictation, neighbors, limits", cmdCheck},
		{"demo", "", "try everything with two machines played on this computer", cmdDemo},
	}
}

// signalContext ends on Ctrl+C, SIGTERM and SIGHUP (terminal closed). Every command then cleans up through its
// deferred calls; without SIGHUP, the gui.json of an interface started from a closed terminal would stay behind.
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
	if err := upgradeSettings(os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, ui.Bad("seamwalk: ")+err.Error())
		os.Exit(1)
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
	fmt.Fprintf(os.Stderr, "%s unknown command %q", ui.Bad("seamwalk:"), args[0])
	if s := suggest(args[0]); s != "" {
		fmt.Fprintf(os.Stderr, " – did you mean %s?", ui.Accent("seamwalk "+s))
	}
	fmt.Fprintln(os.Stderr, "\n"+ui.Dim("  all commands: seamwalk help"))
	os.Exit(2)
}

// errQuiet: the error was already printed.
var errQuiet = errors.New("")

// errHelp: the help of a command was shown; end without an error.
var errHelp = errors.New("help")

// helpColumn is the width of the left column of the help.
const helpColumn = 42

// examples close the help: the first steps and the calls people look for most.
var examples = []struct{ call, what string }{
	{"seamwalk pair", "on machine A: show a code and wait"},
	{"seamwalk pair 192.0.2.10", "on machine B: join A and type its code"},
	{"seamwalk arrange machine-b left", "machine-b is left of this machine"},
	{"seamwalk send photo.jpg --to machine-b", "send a file"},
	{"seamwalk demo", "try it out without a second machine"},
}

func usage(w io.Writer) {
	fmt.Fprintln(w, ui.Bold("seamwalk")+" – share mouse, keyboard, clipboard, files and dictation across Linux machines")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage: seamwalk COMMAND [ARGUMENTS]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	for _, c := range commands {
		left := c.name
		if c.args != "" {
			left += " " + c.args
		}
		fmt.Fprintf(w, "  %-*s %s\n", helpColumn, left, ui.Dim(c.help))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Examples:")
	for _, x := range examples {
		fmt.Fprintf(w, "  %s %s\n", pad(ui.Accent(x.call), helpColumn), ui.Dim(x.what))
	}
	fmt.Fprintln(w)
	cfgPath := "~/.config/seamwalk/config.json"
	if d, err := config.Dir(); err == nil {
		cfgPath = filepath.Join(d, "config.json")
		if h, err := os.UserHomeDir(); err == nil && strings.HasPrefix(cfgPath, h+"/") {
			cfgPath = "~" + cfgPath[len(h):]
		}
	}
	fmt.Fprintln(w, ui.Dim("Settings: "+cfgPath+" · help for one command: seamwalk COMMAND --help"))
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

// env is what almost every command needs.
type env struct {
	dir   string
	cfg   config.Config
	id    *identity.Identity
	store *trust.Store
	// gui says that the interface is pairing: hints then name switches instead of terminal commands.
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

// newFlags builds a FlagSet with seamwalk's help; flags may stand before and after the arguments.
// `seamwalk NAME --help` prints the usage line, the command's description from the command table, any further lines
// of usageLine, and the flags.
func newFlags(name, usageLine string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // parse prints the errors itself, otherwise they came in the flag package's words and twice
	fs.Usage = func() {
		first, more, _ := strings.Cut(usageLine, "\n")
		fmt.Fprintln(os.Stdout, strings.TrimSpace("Usage: seamwalk "+name+" "+first))
		if d := describe(name); d != "" {
			fmt.Fprintln(os.Stdout, "  "+d)
		}
		if more != "" {
			fmt.Fprintln(os.Stdout, more)
		}
		fs.VisitAll(func(f *flag.Flag) {
			if f.Name == "help" {
				return
			}
			left := "--" + f.Name
			if _, isBool := f.Value.(interface{ IsBoolFlag() bool }); !isBool {
				left += " VALUE"
			}
			fmt.Fprintf(os.Stdout, "  %-18s %s\n", left, f.Usage)
		})
	}
	fs.Bool("help", false, "show this help")
	return fs
}

// describe returns the help text of the command name as a sentence (capital first letter, full stop), or "".
func describe(name string) string {
	for _, c := range commands {
		if c.name == name && c.help != "" {
			return strings.ToUpper(c.help[:1]) + c.help[1:] + "."
		}
	}
	return ""
}

// parse also allows flags after positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, errHelp // -h: help shown, not an error
			}
			return nil, flagError(err) // the flag package already printed the usage
		}
		if fs.Lookup("help").Value.String() == "true" {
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

// flagError rewrites the flag package's messages in seamwalk's words (--name instead of -name).
func flagError(err error) error {
	msg := err.Error()
	if rest, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return fmt.Errorf("--%s needs a value", rest)
	}
	if rest, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return fmt.Errorf("unknown option --%s", rest)
	}
	return err
}
