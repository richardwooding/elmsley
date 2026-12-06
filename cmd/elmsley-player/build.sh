#!/bin/sh
# Builds the player archive for one platform into $OUT (default dist/players):
#   cmd/elmsley-player/build.sh darwin-universal   (on macOS; needs Xcode command line tools)
#   cmd/elmsley-player/build.sh linux-amd64        (on Linux; needs gcc, libgtk-4-dev, libwebkitgtk-6.0-dev)
#   cmd/elmsley-player/build.sh windows-amd64      (anywhere; pure Go)
# The archive is elmsley-player_<platform>.zip, or elmsley-player_<version>_<platform>.zip
# when VERSION is set. `elmsley export --players $OUT` uses them.
set -eu
platform=${1:?platform, e.g. darwin-universal}
version=${VERSION:-dev}
out=${OUT:-dist/players}
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"
out=$(cd "$out" && pwd)
name=elmsley-player_${platform}.zip
[ "$version" = dev ] || name=elmsley-player_${version}_${platform}.zip
flags="-trimpath -tags player,production"
cd "$root"
case "$platform" in
darwin-universal)
	export MACOSX_DEPLOYMENT_TARGET=11.0 CGO_ENABLED=1
	GOARCH=arm64 CGO_CFLAGS="-mmacosx-version-min=11.0 -arch arm64" CGO_LDFLAGS="-mmacosx-version-min=11.0 -arch arm64" \
		go build $flags -o "$work/arm64" ./cmd/elmsley-player
	GOARCH=amd64 CGO_CFLAGS="-mmacosx-version-min=11.0 -arch x86_64" CGO_LDFLAGS="-mmacosx-version-min=11.0 -arch x86_64" \
		go build $flags -o "$work/amd64" ./cmd/elmsley-player
	app="$work/Elmsley Player.app"
	mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
	lipo -create -output "$app/Contents/MacOS/elmsley-player" "$work/arm64" "$work/amd64"
	# Sign the executable alone (ad hoc), never the bundle, so adding a stack
	# to Resources breaks no seal.
	codesign --force --sign - "$app/Contents/MacOS/elmsley-player"
	sed "s/VERSION/$version/g" "$here/darwin/Info.plist" >"$app/Contents/Info.plist"
	cp "$here/darwin/icon.icns" "$app/Contents/Resources/icon.icns"
	(cd "$work" && ditto -c -k --keepParent "Elmsley Player.app" "$out/$name")
	;;
linux-*)
	CGO_ENABLED=1 GOOS=linux GOARCH=${platform#linux-} go build $flags -o "$work/elmsley-player" ./cmd/elmsley-player
	(cd "$work" && zip -q -X "$out/$name" elmsley-player)
	;;
windows-*)
	CGO_ENABLED=0 GOOS=windows GOARCH=${platform#windows-} go build $flags -ldflags "-H windowsgui" -o "$work/elmsley-player.exe" ./cmd/elmsley-player
	(cd "$work" && zip -q -X "$out/$name" elmsley-player.exe)
	;;
*)
	echo "unknown platform $platform" >&2
	exit 2
	;;
esac
echo "$out/$name"
