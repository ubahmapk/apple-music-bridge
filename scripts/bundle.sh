#!/bin/sh
# Build "dist/Apple Music Bridge.app" for this Mac's architecture. Ad-hoc signed:
# macOS may ask for permission to control Music again after each rebuild.
set -eu
cd "$(dirname "$0")/.."
version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
app="dist/Apple Music Bridge.app"

rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
CGO_ENABLED=1 go build -trimpath -ldflags "-X main.version=$version" \
	-o "$app/Contents/MacOS/apple-music-bridge" ./cmd/apple-music-bridge

cat >"$app/Contents/Info.plist" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>Apple Music Bridge</string>
	<key>CFBundleIdentifier</key><string>io.github.ubahmapk.apple-music-bridge</string>
	<key>CFBundleExecutable</key><string>apple-music-bridge</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>0.1.0</string>
	<key>CFBundleVersion</key><string>1</string>
	<key>LSUIElement</key><true/>
	<key>NSAppleEventsUsageDescription</key><string>Apple Music Bridge controls playback in the Music app.</string>
</dict>
</plist>
EOF

codesign --force --sign - "$app"
echo "built $app ($version)"
