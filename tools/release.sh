#!/bin/sh
# Publishes what is built in dist/ as a GitHub release: the Android package,
# the Raspberry Pi, Linux desktop and Windows programs with their signatures,
# and MultiPlayer.json, which the Android app reads to offer an update
# (internal/update: Base is the latest release's downloads). It builds
# nothing; build first:
#
#   tools/build-android.sh && tools/build-pi.sh && tools/build-linux.sh && tools/build-exe.sh
#   git tag -a v1.0.0 -m "MultiPlayer 1.0.0" && git push origin main v1.0.0
#   tools/release.sh v1.0.0 [NOTES.md]
#
# The tag must be on GitHub already: otherwise gh would make one itself, on
# whatever the default branch holds then, which need not be what was built.
# NOTES is a Markdown file for the release page; without it GitHub lists the
# commits since the last release.
#
# The Mac app is not built here: publishing the release starts
# .github/workflows/macos.yml on GitHub, which adds MultiPlayer-mac.zip to
# it some 15 minutes later.
#
# Needs the GitHub CLI (gh), logged in. The release is made as a draft with
# all files and published only once they are all there, so the app never
# sees a release without its MultiPlayer.json or package.
set -eu
cd "$(dirname "$0")/.."

tag=${1:-}
notes=${2:-}
[ -n "$tag" ] || { echo "usage: tools/release.sh TAG [NOTES.md]   (for example v1.0.0)" >&2; exit 2; }
command -v gh >/dev/null 2>&1 || { echo "gh is missing (nix-shell -p gh)" >&2; exit 1; }
git ls-remote --exit-code --tags origin "refs/tags/$tag" >/dev/null ||
	{ echo "tag $tag is not on GitHub - push it first (git push origin $tag)" >&2; exit 1; }
if [ -n "$notes" ]; then
	[ -f "$notes" ] || { echo "$notes is missing" >&2; exit 1; }
	set -- --notes-file "$notes"
else
	set -- --generate-notes
fi

apk=dist/MultiPlayer.apk
programs="dist/multiplayer-linux-arm64 dist/multiplayer-linux-amd64 dist/MultiPlayer.exe"
for f in "$apk" $programs; do
	[ -f "$f" ] || { echo "$f is missing - build it first" >&2; exit 1; }
done
# A signature older than its program belongs to an earlier build, and the
# players would refuse the program.
for f in $programs; do
	if [ ! -f "$f.sig" ] || [ "$f.sig" -ot "$f" ]; then
		echo "$f.sig is missing or older than $f - was it built with the signing key?" >&2
		exit 1
	fi
done

# The build number the app compares is the one inside the package
# (versionCode); FyneApp.toml already holds the next one after a package.
# aapt comes from the Android shell.
badging=$(nix-shell android.nix --run \
	'$(ls -d $ANDROID_HOME/build-tools/* | tail -1)/aapt dump badging '"$apk" 2>/dev/null | grep '^package:')
build=$(echo "$badging" | sed -n "s/.*versionCode='\([0-9]*\)'.*/\1/p")
version=$(echo "$badging" | sed -n "s/.*versionName='\([^']*\)'.*/\1/p")
[ -n "$build" ] || { echo "no build number in $apk" >&2; exit 1; }
echo "== Android version $version, build $build"
printf '{"version":"%s","build":%s,"apk":"MultiPlayer.apk"}\n' "$version" "$build" >dist/MultiPlayer.json

sigs=
for f in $programs; do sigs="$sigs $f.sig"; done
# shellcheck disable=SC2086 # the lists are file names without spaces
gh release create "$tag" --verify-tag --draft --title "MultiPlayer $tag" "$@" \
	"$apk" dist/MultiPlayer.json $programs $sigs
gh release edit "$tag" --draft=false --latest
echo "== published $tag"
