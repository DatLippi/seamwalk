// Command names of seamwalk 0.6.0 and older. Installed systemd units, hypridle's lock_cmd, Waybar modules and key
// bindings still call them after an upgrade, so 0.7.x translates them and prints a note on stderr. 0.8.0 removes
// this file. The names are data here, never shown in help.

package main

import (
	"fmt"
	"io"
	"strings"
)

// renamedCommands maps an old command name to the current one.
var renamedCommands = map[string]string{
	"koppeln": "pair", "nachbarn": "neighbors", "anordnen": "arrange", "entkoppeln": "unpair", "finden": "find",
	"senden": "send", "diktat": "dictation", "kante": "edge", "sperren": "lock", "abweisen": "refuse",
	"dienst": "daemon", "einrichten": "setup", "pruefen": "check", "vorfuehren": "demo", "hilfe": "help",
}

// renamedFlags maps an old flag to the current one (all commands).
var renamedFlags = map[string]string{
	"--seite": "--side", "--ersetzen": "--replace", "--drueben": "--there", "--folgen": "--follow", "--an": "--to",
	"--nachbar": "--neighbor", "--minuten": "--minutes", "--kein-fenster": "--no-window", "--bleiben": "--stay",
	"--dienst": "--service", "--behalten": "--keep", "--hilfe": "--help",
}

// renamedValues maps old argument values, only for the commands that take them (never for send: file names).
var renamedValues = map[string]map[string]string{
	"dictation": {"umschalten": "toggle"},
	"edge": {"nahtlos": "seamless", "halten": "hold", "umschalten": "toggle", "gesperrt": "locked",
		"druecken": "press", "loslassen": "release", "wechseln": "switch", "standard": "default"},
	"arrange": {"links": "left", "rechts": "right", "oben": "top", "unten": "bottom"},
	"pair":    {"links": "left", "rechts": "right", "oben": "top", "unten": "bottom"},
}

// valueAt is the position among the plain arguments (1 = the first after the command) at which a command takes one of
// its renamedValues; 0 means at no position. A machine named like an old value ("links") stays as it is everywhere
// else.
var valueAt = map[string]int{"dictation": 1, "edge": 1, "arrange": 2}

// valueFlags are the flags whose value is one of the command's renamedValues.
var valueFlags = map[string]map[string]bool{"arrange": {"--there": true}, "pair": {"--side": true}}

// flagsWithValue are the current flags that take the next argument as their value (when it is not given with =).
var flagsWithValue = map[string]bool{"--side": true, "--there": true, "--to": true, "--neighbor": true, "--minutes": true, "--code": true}

// translateOld rewrites args that use old names. changed is false when nothing was old.
func translateOld(args []string) (out []string, changed bool) {
	if len(args) == 0 {
		return args, false
	}
	out = append([]string(nil), args...)
	if cur, ok := renamedCommands[out[0]]; ok {
		out[0], changed = cur, true
	}
	cmd := out[0]
	values := renamedValues[cmd]
	value := func(v string) (string, bool) {
		cur, ok := values[v]
		if !ok {
			return v, false
		}
		return cur, true
	}
	pos := 0
	for i := 1; i < len(out); i++ {
		a := out[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos++
			if pos == valueAt[cmd] {
				if v, ok := value(a); ok {
					out[i], changed = v, true
				}
			}
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		for _, n := range []string{name, "-" + name} { // -seite and --seite both reach the flag package
			if cur, ok := renamedFlags[n]; ok {
				name, changed = cur, true
				out[i] = cur
				if hasVal {
					out[i] += "=" + val
				}
				break
			}
		}
		long := name
		if !strings.HasPrefix(long, "--") {
			long = "-" + long
		}
		if valueFlags[cmd][long] {
			if hasVal {
				if v, ok := value(val); ok {
					out[i], changed = long+"="+v, true
					if !strings.HasPrefix(name, "--") {
						out[i] = name + "=" + v
					}
				}
			} else if i+1 < len(out) {
				if v, ok := value(out[i+1]); ok {
					out[i+1], changed = v, true
				}
			}
		}
		if !hasVal && flagsWithValue[long] {
			i++ // the next argument is this flag's value, not a plain argument
		}
	}
	return out, changed
}

// noteRenamed tells which current command the old call stands for.
func noteRenamed(w io.Writer, old, cur []string) {
	fmt.Fprintf(w, "seamwalk: %q is now %q – the old name stops working in 0.8.0\n",
		"seamwalk "+strings.Join(old, " "), "seamwalk "+strings.Join(cur, " "))
}
