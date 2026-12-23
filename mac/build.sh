#!/bin/bash
# Builds "Burrow Olympus.app" into dist/. Needs Apple's Command Line Tools (xcode-select --install) and Go (go.dev).
#   ./mac/build.sh              for this Mac
#   ./mac/build.sh universal    for Apple silicon and Intel
set -euo pipefail
cd "$(dirname "$0")"
version="$(cat ../VERSION)"
out="../dist"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
app="$work/Burrow Olympus.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$work/icon.iconset"

archs=("$(uname -m)")
[[ "${1:-}" == universal ]] && archs=(arm64 x86_64)
parts=()
tools=()
for arch in "${archs[@]}"; do
  goarch="${arch/x86_64/amd64}"
  (cd ../agent && CGO_ENABLED=0 GOOS=darwin GOARCH="$goarch" go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$work/tool-$arch" .)
  tools+=("$work/tool-$arch")
  swiftc -O -swift-version 5 -parse-as-library -target "$arch-apple-macosx14.0" Core.swift App.swift -o "$work/burrow-$arch"
  parts+=("$work/burrow-$arch")
done
lipo -create "${parts[@]}" -output "$app/Contents/MacOS/Burrow"
lipo -create "${tools[@]}" -output "$app/Contents/Resources/burrow"
codesign --force --sign - "$app/Contents/Resources/burrow"

swiftc Icon.swift -o "$work/icon"
"$work/icon" "$work/icon.iconset"
iconutil -c icns -o "$app/Contents/Resources/Burrow.icns" "$work/icon.iconset"

cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>Burrow</string>
<key>CFBundleName</key><string>Burrow Olympus</string>
<key>CFBundleDisplayName</key><string>Burrow Olympus</string>
<key>CFBundleIdentifier</key><string>io.github.burrow-olympus</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>Burrow.icns</string>
<key>CFBundleShortVersionString</key><string>$version</string>
<key>CFBundleVersion</key><string>$version</string>
<key>CFBundleDevelopmentRegion</key><string>en</string>
<key>CFBundleLocalizations</key><array><string>en</string><string>he</string></array>
<key>LSMinimumSystemVersion</key><string>14.0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
plutil -lint -s "$app/Contents/Info.plist"
codesign --force --sign - "$app"
codesign --verify --strict "$app"

mkdir -p "$out"
if [[ -e "$out/Burrow Olympus.app" ]]; then rm -rf "$out/Burrow Olympus.app"; fi
mv "$app" "$out/"
echo "dist/Burrow Olympus.app"
