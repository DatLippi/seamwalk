// seamwalk status: Karte, wer die Maus hat, Kante, Mikro; dazu die Ausgabe für Waybar.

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
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/ui"
)

func cmdStatus(ctx context.Context, args []string) error {
	fs := newFlags("status", "[--folgen] [--json|--waybar]")
	follow := fs.Bool("folgen", false, "bei jeder Änderung eine neue Zeile")
	asJSON := fs.Bool("json", false, "JSON statt Text")
	waybar := fs.Bool("waybar", false, "Ausgabe für ein Waybar-Modul (custom, return-type json)")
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
				fmt.Println(`{"dienst":false}`)
				return nil
			}
			// Ohne Dienst: was gespeichert ist, als Karte; alle Nachbarn grau.
			e, lerr := load()
			if lerr != nil {
				return lerr
			}
			fmt.Println()
			fmt.Print(ui.Map(e.cfg.Name, false, mapNeighbours(e.store.List(), map[string]bool{})))
			fmt.Println()
			ui.Warn(os.Stdout, "Dienst läuft nicht – keine Maus, keine Zwischenablage. Starten: systemctl --user enable --now seamwalk")
			if len(e.store.List()) == 0 {
				ui.Info(os.Stdout, "noch kein Rechner gekoppelt: seamwalk koppeln")
			}
			fmt.Println()
			return nil
		}
		// Der Dienst hat seinen Stand im Speicher; ist die Datei inzwischen kaputt, scheitert der nächste Start.
		if _, lerr := load(); lerr != nil {
			switch {
			case *waybar:
				b, _ := json.Marshal(WaybarOut{Text: "fehler", Alt: "fehler", Class: "fehler", Tooltip: "seamwalk: " + lerr.Error() + " – der Dienst läuft noch mit altem Stand, der nächste Start scheitert"})
				fmt.Println(string(b))
				return nil
			case *asJSON:
				fmt.Fprintln(os.Stderr, "seamwalk status: "+lerr.Error()+" – der Dienst läuft noch mit altem Stand, der nächste Start scheitert")
			default:
				defer ui.Warn(os.Stdout, "%v – der Dienst läuft noch mit altem Stand, der nächste Start scheitert", lerr)
			}
		}
		print(st)
		return nil
	}
	// Bei --folgen: läuft der Dienst (noch) nicht, alle zwei Sekunden neu versuchen – Waybar startet oft früher.
	for {
		err := ctl.Stream(ctx, sock, ctl.Request{Cmd: "folgen"}, 0, func(d json.RawMessage) bool {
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
	var ns []ui.Neighbour
	for _, n := range st.Neighbours {
		ns = append(ns, ui.Neighbour{Name: n.Name, Side: n.Side, There: n.There, Online: n.Online, Active: n.Name == st.Active, Away: n.Away})
	}
	fmt.Println()
	fmt.Print(ui.Map(st.Name, st.Active == st.Name, ns))
	fmt.Println()
	where := "hier"
	if st.Active != st.Name {
		where = ui.Accent(st.Active)
	}
	edge := st.Edge
	if st.Edge != config.EdgeSeamless {
		if st.EdgeOpen {
			edge += ", gerade offen"
		} else {
			edge += ", gesperrt"
		}
	}
	fmt.Printf("  Maus       %s\n", where)
	fmt.Printf("  Kante      %s\n", edge)
	for _, n := range st.Neighbours {
		if n.Edge == "" {
			continue
		}
		word := peerEdgeWord(n.Edge) + map[bool]string{true: ", gerade offen", false: ", zu"}[n.Open]
		switch {
		case n.Open && n.Edge == config.EdgeLocked:
			word = peerEdgeWord(n.Edge) + " – gerade offen als Rückweg: von dort wird dieser Rechner gesteuert"
		case n.Edge == config.EdgeSeamless, n.Edge == config.EdgeLocked:
			word = peerEdgeWord(n.Edge) // gesperrt ist immer zu; „gesperrt, zu“ sagte es doppelt
		}
		fmt.Printf("  Übergang   zu %s: %s\n", n.Name, word)
	}
	fmt.Printf("  Mikro      %s\n", micWord(st.Mic))
	fmt.Printf("  Diktat     %s\n", st.Dictation)
	fmt.Printf("  Ablage     %d gesendet, %d empfangen\n", st.ClipSent, st.ClipRecv)
	fmt.Println()
}

// WaybarOut ist eine Zeile für ein Waybar-Modul mit "return-type": "json".
type WaybarOut struct {
	Text    string `json:"text"`
	Alt     string `json:"alt"`
	Tooltip string `json:"tooltip"`
	Class   string `json:"class"`
}

// Waybar übersetzt den Status für die Leiste. alt (für format-icons): hier, dort, gesperrt, diktat, aus.
func Waybar(st node.Status) WaybarOut {
	out := WaybarOut{Text: st.Active, Alt: "hier", Class: "hier"}
	if st.Active != st.Name {
		out.Alt, out.Class = "dort", "dort"
	}
	if st.Edge != config.EdgeSeamless && !st.EdgeOpen {
		out.Alt, out.Class = "gesperrt", out.Class+" gesperrt"
	}
	if st.Dictation != "bereit" {
		out.Alt, out.Class = "diktat", out.Class+" diktat"
		out.Text = st.Active + " · " + st.Dictation
	}
	var on []string
	for _, n := range st.Neighbours {
		mark := "aus"
		if n.Online {
			mark = "erreichbar"
		}
		side := n.Side
		if n.Away {
			side = "abseits"
		}
		on = append(on, fmt.Sprintf("%s (%s, %s)", n.Name, side, mark))
	}
	sort.Strings(on)
	neighbours := "keine"
	if len(on) > 0 {
		neighbours = strings.Join(on, ", ")
	}
	out.Tooltip = fmt.Sprintf("Maus: %s\nKante: %s\nMikro: %s\nDiktat: %s\nNachbarn: %s",
		st.Active, st.Edge, micWord(st.Mic), st.Dictation, neighbours)
	return out
}

// waybarDown: Dienst nicht erreichbar. Ist die Einstellung kaputt, sagt die Leiste das statt „läuft nicht“.
func waybarDown() WaybarOut {
	if _, err := load(); err != nil {
		return WaybarOut{Text: "fehler", Alt: "fehler", Class: "fehler", Tooltip: "seamwalk: " + err.Error()}
	}
	return WaybarOff()
}

// WaybarOff ist die Zeile, wenn der Dienst nicht läuft.
func WaybarOff() WaybarOut {
	return WaybarOut{Text: "aus", Alt: "aus", Class: "aus", Tooltip: "seamwalk-Dienst läuft nicht"}
}
