// Package ui is how seamwalk looks in the terminal: big digits for the pairing code, the map of the layout and
// short lines with a marker. Colors only when the output is a terminal and NO_COLOR is not set.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
)

// Color turns colors on or off.
var Color = isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == ""

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func paint(code, s string) string {
	if !Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// Shades: amber for emphasis, green for success, red for errors, dimmed for side notes.
func Accent(s string) string { return paint("38;5;214;1", s) }
func Good(s string) string   { return paint("38;5;114", s) }
func Bad(s string) string    { return paint("38;5;203;1", s) }
func Dim(s string) string    { return paint("38;5;245", s) }
func Bold(s string) string   { return paint("1", s) }

// Lines with a marker.
func OK(w io.Writer, format string, a ...any) {
	fmt.Fprintln(w, Good("  ✓ ")+fmt.Sprintf(format, a...))
}
func Fail(w io.Writer, format string, a ...any) {
	fmt.Fprintln(w, Bad("  ✗ ")+fmt.Sprintf(format, a...))
}
func Info(w io.Writer, format string, a ...any) {
	fmt.Fprintln(w, Dim("  · ")+fmt.Sprintf(format, a...))
}
func Warn(w io.Writer, format string, a ...any) {
	fmt.Fprintln(w, Accent("  ! ")+fmt.Sprintf(format, a...))
}

// Fix is the fix for the line above it, on a line of its own ("    → run …").
func Fix(w io.Writer, format string, a ...any) {
	fmt.Fprintln(w, Dim("    → ")+fmt.Sprintf(format, a...))
}

// Digits, five lines high.
var digits = [10][5]string{
	{"█████", "█   █", "█   █", "█   █", "█████"},
	{"  █  ", " ██  ", "  █  ", "  █  ", " ███ "},
	{"█████", "    █", "█████", "█    ", "█████"},
	{"█████", "    █", " ████", "    █", "█████"},
	{"█   █", "█   █", "█████", "    █", "    █"},
	{"█████", "█    ", "█████", "    █", "█████"},
	{"█████", "█    ", "█████", "█   █", "█████"},
	{"█████", "    █", "   █ ", "  █  ", "  █  "},
	{"█████", "█   █", "█████", "█   █", "█████"},
	{"█████", "█   █", "█████", "    █", "█████"},
}

// BigCode sets a code in big digits, with a gap after three digits.
func BigCode(code string) string {
	var rows [5]strings.Builder
	for i, r := range code {
		if r < '0' || r > '9' {
			continue
		}
		for row := 0; row < 5; row++ {
			if i > 0 {
				rows[row].WriteString("  ")
				if i == len(code)/2 {
					rows[row].WriteString("   ")
				}
			}
			rows[row].WriteString(digits[r-'0'][row])
		}
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString("    " + Accent(r.String()) + "\n")
	}
	return b.String()
}

// Neighbor is a machine on the map.
type Neighbor struct {
	Name   string
	Side   string // left, right, top, bottom
	There  string // across a corner: the edge there; empty = opposite
	Online bool
	Active bool
	Away   bool // paired, transition closed: not at a side, but below the layout
}

// Map draws the layout: this machine in the middle, neighbors at their sides. Several neighbors on the same side
// stand next to each other or on top of each other.
func Map(self string, selfActive bool, ns []Neighbor) string {
	by := map[string][]Neighbor{}
	var away []string
	for _, n := range ns {
		if n.Away {
			away = append(away, n.Name)
			continue
		}
		by[n.Side] = append(by[n.Side], n)
	}
	box := func(name, there string, active, online, me bool) [3]string {
		label := name
		if there != "" {
			label += " ↪ " + there // across a corner: arrives at this edge there
		}
		if me {
			label = "▸ " + name + " ◂"
		} else if !online && !active {
			label += " · off"
		}
		w := len([]rune(label)) + 4
		top := "┌" + strings.Repeat("─", w-2) + "┐"
		mid := "│ " + label + " │"
		bot := "└" + strings.Repeat("─", w-2) + "┘"
		switch {
		case active:
			return [3]string{Accent(top), Accent(mid), Accent(bot)}
		case !online && !me:
			return [3]string{Dim(top), Dim(mid), Dim(bot)}
		}
		return [3]string{top, mid, bot}
	}
	width := func(s string) int { return len([]rune(stripANSI(s))) }
	join := func(boxes [][3]string, sep string) [3]string {
		var out [3]string
		for i, b := range boxes {
			for r := 0; r < 3; r++ {
				if i > 0 {
					out[r] += sep
				}
				out[r] += b[r]
			}
		}
		return out
	}
	group := func(side string) [3]string {
		var bs [][3]string
		for _, n := range by[side] {
			bs = append(bs, box(n.Name, n.There, n.Active, n.Online, false))
		}
		return join(bs, " ")
	}
	left, right := group("left"), group("right")
	center := box(self, "", selfActive, true, true)
	arrowL, arrowR := "", ""
	if len(by["left"]) > 0 {
		arrowL = Dim(" ◀▶ ")
	}
	if len(by["right"]) > 0 {
		arrowR = Dim(" ◀▶ ")
	}
	leftW := width(left[0]) + width(arrowL)
	var b strings.Builder
	pad := func(n int) string { return strings.Repeat(" ", max(n, 0)) }
	centerCol := leftW + width(center[0])/2
	vertical := func(side string, arrowBelow bool) {
		g := group(side)
		if width(g[0]) == 0 {
			return
		}
		off := centerCol - width(g[0])/2
		if !arrowBelow {
			for r := 0; r < 3; r++ {
				b.WriteString("  " + pad(off) + g[r] + "\n")
			}
			b.WriteString("  " + pad(centerCol) + Dim("▲▼") + "\n")
			return
		}
		b.WriteString("  " + pad(centerCol) + Dim("▲▼") + "\n")
		for r := 0; r < 3; r++ {
			b.WriteString("  " + pad(off) + g[r] + "\n")
		}
	}
	vertical("top", false)
	for r := 0; r < 3; r++ {
		al, ar := pad(width(arrowL)), pad(width(arrowR))
		if r == 1 {
			al, ar = arrowL, arrowR
		}
		lb := left[r]
		if lb == "" {
			lb = pad(width(left[0]))
		}
		b.WriteString("  " + lb + al + center[r] + ar + right[r] + "\n")
	}
	vertical("bottom", true)
	if len(away) > 0 {
		b.WriteString("  " + Dim("away (paired, edge closed): "+strings.Join(away, ", ")) + "\n")
	}
	return b.String()
}

func stripANSI(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '\x1b':
			in = true
		case in && r == 'm':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Plain removes color codes (for tests and files).
func Plain(s string) string { return stripANSI(s) }

// Clean makes foreign text (names from the network, a neighbor's error texts, file names, transcripts) safe for the
// terminal and notifications: control characters (C0, DEL, C1 – among them ESC and CSI) and invisible format
// characters (Unicode Cf: writing direction, zero widths, soft hyphen) are dropped, line breaks, tabs and the Unicode
// line and paragraph separators become spaces, invalid UTF-8 becomes "�". Accented letters and other Unicode stay,
// as do the joiners U+200C and U+200D (emoji sequences, Persian and Indic scripts).
func Clean(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r' || r == 0x2028 || r == 0x2029:
			return ' '
		case r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f:
			return -1
		case unicode.Is(unicode.Cf, r) && r != 0x200c && r != 0x200d:
			return -1
		}
		return r
	}, s)
}
