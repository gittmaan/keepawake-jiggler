# keepawake-jiggler

A single-binary process that keeps a macOS or Windows machine awake without
administrator/root rights, and optionally nudges the pointer a little at a
chosen interval — a faithful rebuild of Vorssaint's Keep Awake "Move pointer
slightly" feature, with the pointer nudge extended so it can be aimed at one
application or window instead of the whole screen.

Read [`docs/vorssaint-reverse-engineering.md`](docs/vorssaint-reverse-engineering.md)
for the evidence behind the mechanism.

## Why it needs no root

The sleep prevention is done with the operating system's own mechanism, which
ordinary processes are allowed to use:

| | macOS | Windows |
|---|---|---|
| API | `IOPMAssertionCreateWithName` | `SetThreadExecutionState` |
| Asserts | `PreventUserIdleSystemSleep` (+ `PreventUserIdleDisplaySleep` with `-display-sleep`) | `ES_CONTINUOUS \| ES_SYSTEM_REQUIRED` (+ `ES_DISPLAY_REQUIRED`) |
| Needs privileges | none | none |

Nothing here touches `sudo`, `pmset`, or an installer, and the assertions are
released when the process exits.

## Pointer nudge

Reproduces Vorssaint's `KeepAwakeManager.jiggleMousePointer` exactly:
read the pointer position, find the display containing it, inset that
display's bounds by 2 points, clamp the position into the safe area, then
step one point along X if that stays inside the safe area, otherwise one
point along Y. The event is a `kCGEventMouseMoved` from a
`kCGEventSourceStateHIDSystemState` source posted to `kCGHIDEventTap`, which
is what makes the system treat it as genuine user activity.

### Aiming it at one application

`-target-pid` or `-target-app` delivers the same event to that process only
(`CGEventPostToPid` on macOS, `PostMessageW(WM_MOUSEMOVE)` on Windows) and
confines the posted coordinates to that window's bounds when they are known.

**What that does and does not achieve.** Measured on macOS:

| | global nudge | nudge aimed at one app |
|---|---|---|
| Target app sees the pointer move | yes | yes |
| Other apps see it | yes | no |
| Physical pointer moves | yes, 1 point | no |
| Resets the system idle timer | yes | **no** |

So aiming the nudge at one app keeps *that app* from thinking the user went
idle, but it does **not** keep the machine awake by itself — the idle timer
is fed by system-level activity, which a per-process post never touches.
That is why the power assertion is always taken, regardless of the nudge.
Use `-jiggle` without a target when the nudge itself has to be the
keep-awake signal; use a target when you want only one app to stay awake
while the assertion does the real work.

On macOS, per-process delivery goes to the **process**: the receiving app
routes a mouse-moved event to whichever window is under the posted
coordinates, so a window target works by choosing coordinates inside it.
Window titles are only reported by macOS to processes with Screen Recording
permission; without it, match on the application name or PID instead.

### Keeping a Citrix / VDI session alive (`-hid-focus`)

A per-process nudge never reaches the remote Windows session: Citrix Viewer
only forwards input that comes from the real event stream while it is the
frontmost app. `-hid-focus` therefore does this on every interval:

1. waits for a 1.5 s pause in your own typing (skips the round if there is
   none within 10 s, and does nothing if Citrix is already in front and you
   are actively using it),
2. brings the target app forward and moves the pointer inside its largest window,
3. taps one harmless key (`-key`, default `ctrl`),
4. puts the pointer and the previously active app back.

Keys: `ctrl` (default), `shift`, `f16`–`f19`. `f13`–`f15` are refused on
purpose: F14/F15 are the Mac brightness keys, F13 is Print Screen and F14 is
Scroll Lock in Windows.

This briefly takes focus about once per interval, so it cannot be silent. The
target is looked up again on every round, so restarting Citrix Viewer is fine.

## Menu bar app (macOS)

`-menubar` runs the same thing as a menu bar item with no Dock icon. The menu
shows the current status and offers:

- **Apps** — every app that currently has a window, on this Space or another.
  Tick **any number** of them; each is kept alive on every round. Apps you ticked
  earlier stay listed when they are not running, so you can untick them, and
  *Clear Selection* unticks everything. The list refreshes each time you open the
  menu. With nothing ticked it still keeps the Mac itself awake with a global
  nudge.
- **Interval** — 30 s, 1, 2, 5 or 10 minutes, or **Custom…** for anything from
  5 seconds to 24 hours. Type seconds (`45`) or a duration (`90s`, `3m`, `1h30m`).
- **Key**, **Pause/Resume**, **Nudge Now**, **Accessibility Settings…**, **Show Log**,
  **Hide Icon** and **Quit**. A grey icon means paused.

Chosen apps are kept alive with real input (see `-hid-focus` above), one after the
other each round, so a longer app list means a longer focus-juggling burst. A chosen
app that is not running is skipped, and picked up as soon as it appears.

Your choices are remembered in
`~/Library/Application Support/keepawake-jiggler/settings.json`; flags given on the
command line win over what was remembered.

**Invisible mode.** Choose *Hide Icon*, or start with `-hidden`. The icon
disappears and the nudging carries on. Launch the app again (Spotlight, Finder,
or `open -a keepawake-jiggler`) to bring the icon back. Quitting from the menu,
or `pkill keepawake-jiggler`, stops it; hiding the icon does not.

**Install with start-at-login:**

```
scripts/macos-app.sh install            # then pick your apps in the menu
scripts/macos-app.sh install -hidden    # start with no icon at all
scripts/macos-app.sh uninstall
```

Choose apps and the interval from the menu rather than baking them into the
login item: a flag like `-target-app` or `-interval` given at install time is
"typed on every launch", so it overrides your menu choices at each login.

This builds `dist/keepawake-jiggler.app` (an agent app, `LSUIElement`),
copies it to `~/Applications`, and adds a login item
(`~/Library/LaunchAgents/com.keepawake.jiggler.plist`). The app asks for
Accessibility on first start; if it still shows "Needs Accessibility
permission", switch it on in System Settings → Privacy & Security →
Accessibility.

macOS ties the Accessibility grant to the app's code signature. The default
ad-hoc signature changes with every build, so you may be asked again after a
rebuild. To avoid that, create a self-signed code-signing certificate in
Keychain Access and build with `SIGN_IDENTITY="Your Certificate Name"`.

### Checking that it really works

1. **Accessibility first.** If the menu's top line says *⚠ Needs Accessibility
   permission*, nothing else works: macOS drops every nudge and will not let the
   app bring other apps forward. Use *Accessibility Settings…* in the menu, switch
   keepawake-jiggler on, then quit and reopen it. If it stays on the warning after
   a rebuild, run `tccutil reset Accessibility com.keepawake.jiggler`, reopen the
   app and grant it again.
2. **Nudge Now** runs one round immediately instead of waiting for the interval.
   Otherwise nothing happens until a full interval has passed after starting the
   app, changing an app or changing the interval; the status line says so
   ("Running · 2 apps · first nudge in 1 minute").
3. **Read the status line.** It is honest about what happened:
   `Nudged 12:03:11 (2 apps)`, `Skipped Citrix Viewer (…)`, `Waiting for Slack`,
   or `Failed: …`. *Skipped* means the app deliberately did nothing because you
   were using the keyboard or mouse: it will not take focus while you are typing,
   it waits for a 1.5 s pause for up to 10 s, and it does nothing if the app is
   already in front and you used it in the last 30 s. Stop touching the Mac for a
   few seconds after *Nudge Now* to see it act.
4. **Show Log** opens `~/Library/Logs/keepawake-jiggler.log`, which records every
   round and every step of a nudge, for example:

   ```
   12:03:10.120 round: 1 chosen target(s)
   12:03:10.121 Citrix Viewer: found pid 4121, window 2560x1440
   12:03:10.122 Citrix Viewer (pid 4121): start; frontmost app is pid 612, last keyboard/mouse input 8.2s ago
   12:03:10.124 Citrix Viewer (pid 4121): bringing it forward
   12:03:10.532 Citrix Viewer (pid 4121): window 2560x1440 at 0,0; moving the pointer to 1280,720
   12:03:11.020 Citrix Viewer (pid 4121): tapped ctrl
   12:03:11.171 Citrix Viewer (pid 4121): done; restored focus to pid 612, pointer put back
   ```

   The log starts with whether Accessibility was granted, and moves aside to
   `.log.1` at 1 MB. From a terminal, `tail -f ~/Library/Logs/keepawake-jiggler.log`
   follows it live, and `-verbose` prints the same lines to stderr when you run the
   binary by hand.

## Usage

```
keepawake-jiggler [flags]
```

| flag | meaning |
|---|---|
| `-jiggle` | nudge the pointer at each interval |
| `-interval 1m` | how often to nudge (default 1m, like Vorssaint's default) |
| `-target-pid 1234` | aim the nudge at this process |
| `-target-app Code` | aim the nudge at this app: an exact app name first, else a substring of the app name or window title (the largest window wins). Repeat the flag or use commas for several apps |
| `-hid-focus` | macOS: bring each target forward and send real pointer + key input, then restore focus (needs a target; always on in `-menubar`) |
| `-key ctrl` | key tapped by `-hid-focus`: `ctrl`, `shift`, `f16`–`f19` |
| `-watch-target` | hold the assertion only while the target application is in the foreground |
| `-display-sleep` | also keep the display awake, not just the system |
| `-menubar` | macOS: run as a menu bar item (also the default when opened from the `.app`) |
| `-hidden` | with `-menubar`: start with the icon hidden |
| `-verbose` | print a diagnostic line for every nudge step to stderr (the menu bar app always writes them to its log file) |
| `-list-targets` | list aimable windows, then exit |

The process runs until interrupted; Ctrl-C releases the assertions.

## Accessibility on macOS

Posting synthetic pointer events requires the app to be trusted for
Accessibility. macOS silently drops the events otherwise. The tool checks and
warns at startup (the menu bar app shows it in its menu); grant it under System
Settings → Privacy & Security → Accessibility. This is a per-app permission
grant, not root. The power assertion itself needs no permission at all.

## Building

```
go build -o keepawake-jiggler ./cmd/keepawake-jiggler          # host (macOS)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -o keepawake-jiggler.exe ./cmd/keepawake-jiggler   # Windows
scripts/macos-app.sh build                                     # macOS menu bar .app
```

The macOS side uses CoreGraphics, IOKit and Cocoa through cgo; the Windows side
is pure Go against `user32`/`kernel32`, so it cross-compiles with no Windows
toolchain present. `-menubar` is macOS-only.

## Tests

```
go test ./...
```

`internal/core` tests the nudge geometry (edge cases: pointer at the display
edge, one-point-wide display, clamp from outside, window-bounded nudge) and
display selection. `internal/platform` has live macOS tests: the power
assertion appearing in and disappearing from `pmset -g assertions`, a global
nudge producing a HID-level mouse-moved event (counted, so it is immune to a
person moving the mouse), and a targeted nudge leaving the system pointer
alone.

`cmd/keepawake-jiggler` tests the menu logic against a fake menu bar, that
restarting a session never lets two hold the power assertion at once, that the
target is re-resolved on every nudge, saved-settings precedence, and the
second-launch-shows-the-icon mechanism. They run on any OS; the Cocoa layer
itself (`menubar_darwin.*`) can only be exercised on a Mac.
