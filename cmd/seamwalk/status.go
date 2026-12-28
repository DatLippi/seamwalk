// seamwalk status: map, who has the mouse, edge, mic; plus the output for Waybar.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/ui"
)

func cmdStatus(ctx context.Context, args []string) error {
	fs := newFlags("status", "[--follow] [--json|--waybar]")
	follow := fs.Bool("follow", false, "a new line on every change")
	asJSON := fs.Bool("json", false, "JSON instead of text")
	waybar := fs.Bool("waybar", false, "output for a Waybar module (custom, return-type json)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	sock, err := config.ControlSocket()
	if err != nil {
		return err
	}
	print := func(st node.Status) {
		switch {
		case *waybar:
			b, _ := json.Marshal(Waybar(st))
			fmt.Println(string(b))
		case *asJSON:
			fmt.Println(string(node.MarshalStatus(st)))
		default:
			printStatus(st)
		}
	}
	if !*follow {
		var st node.Status
		if err := callDaemon(ctl.Request{Cmd: "status"}, 3*time.Second, &st); err != nil {
			if *waybar {
				b, _ := json.Marshal(waybarDown())
				fmt.Println(string(b))
				return nil
			}
			if !errors.Is(err, ctl.ErrNotRunning) {
				return err
			}
			if *asJSON {
				fmt.Println(`{"service":false}`)
				return nil
			}
			// Without the service: what is stored, as a map; all neighbors gray.
			e, lerr := load()
			if lerr != nil {
				return lerr
			}
			fmt.Println()
			fmt.Print(ui.Map(e.cfg.Name, false, mapNeighbors(e.store.List(), map[string]bool{})))
			fmt.Println()
			ui.Warn(os.Stdout, "service not running – no mouse, no clipboard. Start it: systemctl --user enable --now seamwalk")
			if len(e.store.List()) == 0 {
				ui.Info(os.Stdout, "no machine paired yet: seamwalk pair")
			}
			fmt.Println()
			return nil
		}
		// The service keeps its state in memory; if the file broke since, the next start fails.
		if _, lerr := load(); lerr != nil {
			switch {
			case *waybar:
				b, _ := json.Marshal(WaybarOut{Text: "error", Alt: "error", Class: "error", Tooltip: "seamwalk: " + lerr.Error() + " – the service still runs with the old state, the next start fails"})
				fmt.Println(string(b))
				return nil
			case *asJSON:
				fmt.Fprintln(os.Stderr, "seamwalk status: "+lerr.Error()+" – the service still runs with the old state, the next start fails")
			default:
				defer ui.Warn(os.Stdout, "%v – the service still runs with the old state, the next start fails", lerr)
			}
		}
		print(st)
		return nil
	}
	// With --follow: if the service is not running (yet), try again every two seconds – Waybar often starts earlier.
	for {
		err := ctl.Stream(ctx, sock, ctl.Request{Cmd: "follow"}, 0, func(d json.RawMessage) bool {
			var st node.Status
			if json.Unmarshal(d, &st) == nil {
				print(st)
			}
			return true
		})
		if ctx.Err() != nil {
			return nil
		}
		if *waybar {
			b, _ := json.Marshal(waybarDown())
			fmt.Println(string(b))
		} else if err != nil {
			fmt.Fprintln(os.Stderr, ui.Dim("  "+err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func printStatus(st node.Status) {
	var ns []ui.Neighbor
	for _, n := range st.Neighbors {
		ns = append(ns, ui.Neighbor{Name: n.Name, Side: n.Side, There: n.There, Online: n.Online, Active: n.Name == st.Active, Away: n.Away})
	}
	fmt.Println()
	fmt.Print(ui.Map(st.Name, st.Active == st.Name, ns))
	fmt.Println()
	where := "here"
	if st.Active != st.Name {
		where = ui.Accent(st.Active)
	}
	edge := st.Edge
	if st.Edge != config.EdgeSeamless {
		if st.EdgeOpen {
			edge += ", open right now"
		} else {
			edge += ", locked"
		}
	}
	fmt.Printf("  Mouse       %s\n", where)
	if st.NoMouse != "" {
		fmt.Printf("  Mouse       cannot cross here right now: %s\n", noMouseHint(st))
	}
	for _, n := range st.Neighbors {
		if n.Online && n.NoMouse != "" {
			fmt.Printf("  Mouse       cannot cross to %s right now: %s\n", n.Name, n.NoMouse)
		}
	}
	fmt.Printf("  Edge        %s\n", edge)
	for _, n := range st.Neighbors {
		if n.Edge == "" {
			continue
		}
		word := peerEdgeWord(n.Edge) + map[bool]string{true: ", open right now", false: ", closed"}[n.Open]
		switch {
		case n.Open && n.Edge == config.EdgeLocked:
			word = peerEdgeWord(n.Edge) + " – open right now as the way back: this machine is controlled from there"
		case n.Edge == config.EdgeSeamless, n.Edge == config.EdgeLocked:
			word = peerEdgeWord(n.Edge) // locked is always closed; "locked, closed" said it twice
		}
		fmt.Printf("  Edge        to %s: %s\n", n.Name, word)
	}
	fmt.Printf("  Mic         %s\n", micWord(st.Mic))
	fmt.Printf("  Dictation   %s\n", st.Dictation)
	fmt.Printf("  Clipboard   %d sent, %d received\n", st.ClipSent, st.ClipRecv)
	fmt.Println()
}

// noMouseHint is why the mouse cannot cross here, with the command where the user has to allow it.
func noMouseHint(st node.Status) string {
	if st.Consent == string(input.ConsentNeeded) {
		return st.NoMouse + " – allow it with: " + askCommand
	}
	return st.NoMouse
}

// WaybarOut is one line for a Waybar module with "return-type": "json".
type WaybarOut struct {
	Text    string `json:"text"`
	Alt     string `json:"alt"`
	Tooltip string `json:"tooltip"`
	Class   string `json:"class"`
}

// Waybar turns the status into a line for the bar. alt (for format-icons): here, there, locked, dictation, off, error.
func Waybar(st node.Status) WaybarOut {
	out := WaybarOut{Text: st.Active, Alt: "here", Class: "here"}
	if st.Active != st.Name {
		out.Alt, out.Class = "there", "there"
	}
	if st.Edge != config.EdgeSeamless && !st.EdgeOpen {
		out.Alt, out.Class = "locked", out.Class+" locked"
	}
	if st.Dictation != node.DictReady {
		out.Alt, out.Class = "dictation", out.Class+" dictation"
		out.Text = st.Active + " · " + st.Dictation
	}
	var on []string
	for _, n := range st.Neighbors {
		mark := "off"
		if n.Online {
			mark = "online"
		}
		side := n.Side
		if n.Away {
			side = "away"
		}
		on = append(on, fmt.Sprintf("%s (%s, %s)", n.Name, side, mark))
	}
	sort.Strings(on)
	mouse := st.Active
	if st.NoMouse != "" {
		mouse += " (cannot cross: " + noMouseHint(st) + ")"
	}
	neighbors := "none"
	if len(on) > 0 {
		neighbors = strings.Join(on, ", ")
	}
	out.Tooltip = fmt.Sprintf("Mouse: %s\nEdge: %s\nMic: %s\nDictation: %s\nNeighbors: %s",
		mouse, st.Edge, micWord(st.Mic), st.Dictation, neighbors)
	return out
}

// waybarDown: the service cannot be reached. If the settings are broken, the bar says so instead of "not running".
func waybarDown() WaybarOut {
	if _, err := load(); err != nil {
		return WaybarOut{Text: "error", Alt: "error", Class: "error", Tooltip: "seamwalk: " + err.Error()}
	}
	return WaybarOff()
}

// WaybarOff is the line when the service is not running.
func WaybarOff() WaybarOut {
	return WaybarOut{Text: "off", Alt: "off", Class: "off", Tooltip: "seamwalk service not running"}
}
