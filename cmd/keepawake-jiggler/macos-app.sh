#!/usr/bin/env bash
# Builds, installs and removes the keepawake-jiggler menu bar app on macOS.
#
#   scripts/macos-app.sh build                 build dist/keepawake-jiggler.app
#   scripts/macos-app.sh install [app flags]   build, copy to ~/Applications and
#                                              start it at every login
#   scripts/macos-app.sh uninstall             stop it and remove everything
#   scripts/macos-app.sh print-plist [flags]   show the login item, change nothing
#
# Pick the apps to keep alive and the interval from the app's menu. Flags after
# "install" are given to the app at every login and override what it remembered,
# so only use them for things like -hidden:
#   scripts/macos-app.sh install -hidden
#
# Environment:
#   SIGN_IDENTITY  codesign identity (default "-", an ad-hoc signature)
#   INSTALL_DIR    where the app is copied (default ~/Applications)
set -euo pipefail

APP_NAME="keepawake-jiggler"
BUNDLE_ID="com.keepawake.jiggler"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
APP="$ROOT/dist/$APP_NAME.app"
INSTALL_DIR="${INSTALL_DIR:-$HOME/Applications}"
INSTALLED="$INSTALL_DIR/$APP_NAME.app"
PLIST="$HOME/Library/LaunchAgents/$BUNDLE_ID.plist"
SIGN_IDENTITY="${SIGN_IDENTITY:--}"

die() { echo "error: $*" >&2; exit 1; }

need_macos() { [[ "$(uname -s)" == "Darwin" ]] || die "this command only works on macOS"; }

xml_escape() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' <<<"$1"; }

info_plist() {
  cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>$APP_NAME</string>
  <key>CFBundleDisplayName</key><string>$APP_NAME</string>
  <key>CFBundleIdentifier</key><string>$BUNDLE_ID</string>
  <key>CFBundleExecutable</key><string>$APP_NAME</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>LSUIElement</key><true/>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
EOF
}

# The login item opens the app through LaunchServices (not the bare binary), so
# macOS treats it as the app bundle when it asks for Accessibility access.
launch_agent_plist() {
  echo '<?xml version="1.0" encoding="UTF-8"?>'
  echo '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">'
  echo '<plist version="1.0">'
  echo '<dict>'
  echo "  <key>Label</key><string>$BUNDLE_ID</string>"
  echo '  <key>ProgramArguments</key>'
  echo '  <array>'
  echo '    <string>/usr/bin/open</string>'
  echo '    <string>-g</string>'
  echo '    <string>-a</string>'
  echo "    <string>$(xml_escape "$INSTALLED")</string>"
  echo '    <string>--args</string>'
  echo '    <string>-menubar</string>'
  local arg
  for arg in "$@"; do
    echo "    <string>$(xml_escape "$arg")</string>"
  done
  echo '  </array>'
  echo '  <key>RunAtLoad</key><true/>'
  echo '  <key>LimitLoadToSessionType</key><string>Aqua</string>'
  echo '</dict>'
  echo '</plist>'
}

build() {
  need_macos
  command -v go >/dev/null || die "Go is required (https://go.dev/dl/)"
  rm -rf "$APP"
  mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
  (cd "$ROOT" && CGO_ENABLED=1 go build -o "$APP/Contents/MacOS/$APP_NAME" ./cmd/keepawake-jiggler)
  info_plist >"$APP/Contents/Info.plist"
  codesign --force --deep --sign "$SIGN_IDENTITY" "$APP"
  echo "built $APP"
}

install_app() {
  need_macos
  build

  # Quit a running copy first: flags only apply to a fresh launch.
  launchctl bootout "gui/$(id -u)/$BUNDLE_ID" 2>/dev/null || true
  pkill -x "$APP_NAME" 2>/dev/null || true

  mkdir -p "$INSTALL_DIR" "$(dirname "$PLIST")"
  rm -rf "$INSTALLED"
  ditto "$APP" "$INSTALLED"
  launch_agent_plist "$@" >"$PLIST"
  plutil -lint "$PLIST" >/dev/null

  launchctl bootstrap "gui/$(id -u)" "$PLIST"
  cat <<EOF
installed $INSTALLED and started it (it also starts at every login).

If the menu bar icon shows "Needs Accessibility permission", open
System Settings > Privacy & Security > Accessibility, switch on $APP_NAME,
and it will pick the permission up on its own.

Launch the app again (Spotlight, or: open -a $APP_NAME) to bring back a hidden icon.
EOF
}

uninstall_app() {
  need_macos
  launchctl bootout "gui/$(id -u)/$BUNDLE_ID" 2>/dev/null || true
  pkill -x "$APP_NAME" 2>/dev/null || true
  rm -f "$PLIST"
  rm -rf "$INSTALLED"
  rm -f "$HOME/.keepawake-jiggler.sock"
  echo "removed $INSTALLED and its login item"
  echo "Settings are kept in ~/Library/Application Support/$APP_NAME; delete that folder too if you want."
  echo "Remove the Accessibility entry yourself in System Settings > Privacy & Security."
}

cmd="${1:-}"
[[ $# -gt 0 ]] && shift
case "$cmd" in
  build) build ;;
  install) install_app "$@" ;;
  uninstall) uninstall_app ;;
  print-plist) launch_agent_plist "$@" ;;
  *) sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'; [[ -z "$cmd" ]] || exit 1 ;;
esac
