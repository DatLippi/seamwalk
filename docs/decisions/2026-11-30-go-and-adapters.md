# Go, one binary, desktop adapters

- **Date:** 2026-11-30
- **What:** seamwalk is a Go program with one binary for all machines. Pasting text, clipboard, audio and lock run
  through adapters (wtype/ydotool/xdotool, wl-clipboard/xclip, pw-record/parec) that are detected at start. The
  dictation backend is an adapter too: whisper.cpp as the default, Superwhisper in addition.
- **Why:** A static binary can be put on any machine without a runtime; adapters keep the core free of desktop special
  cases.
- **Rejected:** Python – needs a matching environment on every machine. Rust like lan-mouse – no shared code base is
  needed, since seamwalk talks to lan-mouse only through the socket.

## Confirmed (Lippi, 2026-11-30)

After weighing Go against Rust, it stays Go: seamwalk is mostly network and flow, the system-level part comes from
lan-mouse (Rust, package). Go gives faster, cheaper agent rounds and readable code. seamwalk rewrites the roughly twenty
lan-mouse messages itself and secures them with a test against lan-mouse updates.

Way back: if the combination does not hold, seamwalk is rebuilt in Rust on the same lan-mouse base.

## License

lan-mouse is GPL-3.0. seamwalk only talks to it through the socket, does not pass lan-mouse on itself, and is under
GPL-3.0 itself – no additional obligations arise.
