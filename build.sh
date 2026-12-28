#!/bin/bash
# Build the release archive of OpenTTDAdmin from source.
#
#   ./build.sh [--client DIR]
#
# The package is not signed. Use tools/release.sh to make a signed release.
#
# --client DIR  directory with openttd.html, openttd.js, openttd.wasm and openttd.data
#               built for the browser (see client/README.md). Without it the
#               client files of the previous build or of the newest package in release/ are reused.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")"
version=$(<VERSION)
name="OpenTTDAdmin-$version"
[ "${1:-}" != --help ] || { sed -n '2,11p' "$0"; exit 0; }
if [ "${1:-}" = --client ]; then
    mkdir -p client/dist
    for f in js wasm data; do gzip -9 -n -c "$2/openttd.$f" > "client/dist/openttd.$f.gz"; done
    cp "$2/openttd.html" client/dist/index.html
fi
# The compiled OpenTTD programs are not kept in the repository, the newest package has them.
last=$(ls release/OpenTTDAdmin-*.tar.gz 2>/dev/null | sort -V | tail -n1 || true)
if [ -n "$last" ]; then
    [ -d client/dist ] || { mkdir -p client/dist; tar -xzf "$last" -C client/dist --strip-components=3 --wildcards 'OpenTTDAdmin-*/web/game'; }
    [ -d renderer/dist ] || { mkdir -p renderer/dist; tar -xzf "$last" -C renderer/dist --strip-components=2 --exclude='*/source/*' --wildcards 'OpenTTDAdmin-*/renderer'; }
fi
for f in index.html openttd.js.gz openttd.wasm.gz openttd.data.gz; do
    [ -f "client/dist/$f" ] || { echo "client/dist/$f is missing, build the browser client first" >&2; exit 1; }
done
for f in openttd baseset/opengfx.obg baseset/openttd.grf lang/english.lng; do
    [ -f "renderer/dist/$f" ] || { echo "renderer/dist/$f is missing, build the map renderer first (see renderer/README.md)" >&2; exit 1; }
done
bash -n install
[ "$(sed -n 's/^client_version=//p' install)" = "$(sed -n 's/.*clientVersion *= "\(.*\)".*/\1/p' src/clientbuild.go)" ] || { echo "install and src/clientbuild.go name different client versions" >&2; exit 1; }
( cd src && go vet . && go test . )
rm -rf ./dist/stage
stage="dist/stage/$name"
mkdir -p "$stage"/{bin,web}
( cd src && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v2 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "../$stage/bin/openttdadmin" . )
cp -r src/web/static/. "$stage/web/"
cp -r client/dist "$stage/web/game"
cp -r renderer/dist "$stage/renderer"
cp -r gamescript "$stage/gamescript"
cp -r deploy install README.md CHANGELOG.md LICENSE.md THIRD-PARTY.md LICENSES VERSION "$stage/"
mkdir -p "$stage/source"
tar -C . --exclude=client/dist --exclude=renderer/dist --exclude=dist --exclude=build -cf - VERSION README.md CHANGELOG.md LICENSE.md THIRD-PARTY.md LICENSES build.sh install deploy client renderer gamescript tools src | tar -C "$stage/source" -xf -
find "$stage" -type d -exec chmod 755 {} +
find "$stage" -type f -exec chmod 644 {} +
chmod 755 "$stage/renderer/openttd" "$stage/install" "$stage/bin/openttdadmin" "$stage/source/install" "$stage/source/build.sh" "$stage/source/tools/release.sh"
( cd "$stage" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS && chmod 644 SHA256SUMS )
if [ -n "${OPENTTDADMIN_RELEASE_KEY:-}" ]; then
    openssl pkeyutl -sign -rawin -inkey "$OPENTTDADMIN_RELEASE_KEY" -in "$stage/SHA256SUMS" -out "$stage/SHA256SUMS.sig"
fi
tar -C dist/stage --owner=0 --group=0 --sort=name -czf "dist/$name.tar.gz" "$name"
( cd dist && sha256sum "$name.tar.gz" )
