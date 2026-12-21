# Limits at the desktop: clipboard, typing, notifications, recorder

As of: 2026-12-21 · Occasion: security review 2026-12-20, low findings and notes S13, S14, S17, S18, S26, S35, S44.

## Decision

### Clipboard

- **Only text and images.** Only a type for which `desktop.Transferable` holds is transferred: a valid MIME type that
  starts with `text/` or `image/`, except `text/uri-list`. The sender chooses only such types (`PreferMime`), the receiver
  refuses all others (`handleClip`: "type … is not accepted (only text and images)"). Before, only the sender filtered; a
  neighbor could send a file list (`x-special/gnome-copied-files`) that would have moved folders there when pasted in the
  file manager. The same rule on both sides also prevents a sender from sending a type that the receiver refuses (the
  sender would otherwise consider it unreachable).
- **Reading with a size and time limit.** `Clipboard.Read` gets the limit `clipboard_max_bytes` and reads through
  `readTool`: at the first byte above the limit the tool ends, Read reports `ErrTooBig`, and the service shows "too big" as
  before. Every query has a deadline of 10 s; a program that holds the selection and does not answer no longer stops
  sharing until a restart. Under X11 the watcher reads every 700 ms also only up to the limit; a copy that is too big
  counts once as a change, so that the message comes.
- **Secret copy in a race too.** With `wl-paste` and `xclip`, types and data come from separate calls; the tools offer no
  single step for both. `readChecked` therefore asks for the type list before and after the data. If either is secret
  (`x-kde-passwordManagerHint`) or they differ, the copy is discarded (`ErrSecret`, `ErrChanged`). The watcher reports the
  new content anyway. A remainder stays: if the content changes twice during reading and at the end a copy with the same
  type list as at the start is there again, it goes unnoticed. That would take two copies within milliseconds.

### Typing

- **Every transcript is cleaned, not only the remote one.** `typedText` (formerly `remoteText`) runs in
  `finishDictation` for every transcript. The own backend can also hear a foreign recording (mic machine, fallback), and
  what whisper then outputs is partly decided by the neighbor.
- **ydotool gets only ASCII.** ydotool 1.0.x looks up bytes from 0x80 on as signed in its key table; umlauts vanished
  silently or would become wrong keys. The adapter for KDE and GNOME refuses such text with `ErrNotTypable`, and the
  dictation puts it into the clipboard instead, with a note and a notification ("… the text is in the clipboard, paste it
  with Ctrl+V"). The result carries `clipboard` (`DictationResult.Clipboard`); `seamwalk dictation`, interface and tray
  then say "put into the clipboard" instead of "pasted". wtype and xdotool type Unicode and stay as they are.

### Notifications

- **Text literally.** The notification services read the text of a notification as markup (body-markup: bold, links).
  `desktop.NotifyArgs` escapes `<`, `>`, `&` in it. The title is plain text according to the specification and stays
  unescaped, otherwise GNOME, say, would show "&amp;"; it consists of fixed words and machine names (a–z, 0–9, dash).
- The tray now also shows its notifications through `NotifyArgs` (before, without `--` and without cleaning).
- `ui.Clean` additionally removes all invisible format characters (Unicode Cf: zero-width characters, soft hyphen,
  byte-order mark, tag characters) and turns the line and paragraph separators U+2028/2029 into spaces. The joiners U+200C
  and U+200D stay: emoji sequences and Persian or Indic scripts need them.

### Recorder

- `pw-record`/`parecord` get SIGTERM when seamwalk dies (`Pdeathsig`). Under the systemd unit systemd already cleaned up the
  control group; started by hand, the microphone stayed open after a crash. Pdeathsig is tied to the thread that starts
  the process; Go ends threads only when a goroutine with `runtime.LockOSThread` ends, and such a goroutine does not
  start a recorder.

## Rejected

- **Typing non-ASCII for ydotool one by one through key codes:** ydotool knows only US key codes; whether a key yields an accented letter
  depends on the machine's keymap. That would be a keyboard adapter of its own for KDE and GNOME.
- **Only refusing non-ASCII text for ydotool:** On German KDE and GNOME machines almost every dictation would have brought
  only an error. Through the clipboard the text arrives, with one more key press.
- **Escaping the title of a notification too:** Services that show the title as plain text would then show entities.
- **Removing all Cf characters:** Without U+200D, emoji sequences fall apart; without U+200C, words in Persian script
  change.

## Consequences

- The sender now sends only text and images; a copy that offers only other types (such as `application/…`) stays local.
- With ydotool, a dictation with umlauts lands in the clipboard. If the shared clipboard is on, it goes from there to the
  neighbors like any copy.
- An older seamwalk that sends another type gets a refusal and considers the neighbor unreachable until the next ping.
- Checks: ledger rows `clipboard-read`, `type-ascii`, `recorder-ends` (new), `remote-typing` and `foreign-text` (extended).
