# First real run (2026-12-08)

Two real machines on the home network (machine A and machine B, both Hyprland), services from `a9e5685` as systemd user units.

**Set up:** ufw on both machines: `4243,4244/tcp` from the home network only; old `~/.config/seamwalk` on machine B put aside; pairing by code (first `--side left`: machine B left of machine A; at the user's request swapped afterwards: machine A left of machine B, so all the probes below ran that way); `seamwalk check` green except whisper.cpp (not installed).

**Measured (Hyprland, 2 real machines):**
- (First layout, B left of A:) pointer placed on the left edge of machine A → on machine B it appears after about 0.1 s on the right edge at the same height (50 %) and stays there; on machine A it stays held at the edge.
- A real mouse movement by the user during the visit led to an immediate jump back (guard strip on the receiver): expected behavior.
- Restarting the service during a visit gave the pointer back at once.

**Confirmed by hand (user, 2026-12-08, layout machine-a left of machine-b):** going across, coming back, emergency brake (Pause), typing (with umlauts and Shift), scrolling, clicking and dragging, clipboard in both directions.

**Checked by the agent:** files in both directions (`send`, 25 and 8 bytes, 24 and 32 ms); edge modes hold (open while pressed, closed when released) and toggle (switch opens and closes), back to seamless. A visit ends a held key on purpose; a test that ran exactly then showed "closed".

**Not checked:** typing and scrolling with other keyboard layouts (AltGr), restarting the receiver during a visit, several monitors, lock screen, dictation.

## Follow-up with the state after judge round 2 (2026-12-08, agent, both machines, one monitor per machine)

New binary (HEAD after `2a63213`, with the emergency-brake switch) on both machines, services restarted.
- Pointer placed in the edge strip of A → `pointer to machine-b (right, 50 %)`; on B it appears at the left edge
  of the single monitor (logical size 2400 × 1350 at scale 1.6, layout origin negative): strip and entry
  agree with the xdg-output position.
- **Esc three times** (played in on A through `wtype`, arrives as a key press at the strip): `visit to machine-b ended:
  emergency brake (three Esc)`; `status` shows "here" again. The first two Esc still go across.
- SUPER+Return during the visit: no terminal opened on A or on B. The probe is **not conclusive**: the user's real
  mouse ended the visit in between (guard strip). Whether the inhibitor reliably suppresses the shortcuts for the strip
  remains a manual probe (O291).
- Not checked: Wi-Fi dropouts, multi-monitor setup (O294).
