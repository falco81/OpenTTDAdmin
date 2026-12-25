#!/bin/bash
# Build and sign the release of the version in the file VERSION.
#
#   OPENTTDADMIN_RELEASE_KEY=/path/outside/the/repository/release.key tools/release.sh
#
# Writes into release/:
#   OpenTTDAdmin-VERSION.tar.gz      the package, SHA256SUMS inside is signed as well
#   OpenTTDAdmin-VERSION.tar.gz.sig  its Ed25519 signature
#   releases.json                    the signed list of all releases with their changes
#
# A published version is never replaced, raise VERSION and describe it in CHANGELOG.md instead.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")/.."
die() { echo "Error: $*" >&2; exit 1; }
[ "${1:-}" != --help ] || { sed -n '2,12p' "$0"; exit 0; }

key=$(readlink -f "${OPENTTDADMIN_RELEASE_KEY:?set it to the path of the private release key}")
[ -f "$key" ] || die "$key was not found"
[[ $key != "$PWD"/* ]] || die "the private key must be outside the repository"
cmp -s <(openssl pkey -in "$key" -pubout) src/release.pub || die "the key does not belong to src/release.pub"
export OPENTTDADMIN_RELEASE_KEY=$key

version=$(<VERSION)
name=OpenTTDAdmin-$version
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "VERSION must have the form 1.2.3"
[ ! -e "release/$name.tar.gz" ] || die "$version is already released"
grep -q "^## $version (" CHANGELOG.md || die "CHANGELOG.md does not describe $version"

./build.sh

# The key must not be anywhere in the package or in the repository, neither as text nor in binary form.
python3 - "$key" "dist/stage/$name" . <<'PY'
import base64, os, sys
text = "".join(l.strip() for l in open(sys.argv[1]) if not l.startswith("-----"))
seed = base64.b64decode(text)[-32:]
forms = [text.encode(), seed, seed.hex().encode(), base64.b64encode(seed).rstrip(b"=")]
for top in sys.argv[2:]:
    for folder, _, files in os.walk(top):
        for f in files:
            p = os.path.join(folder, f)
            if os.path.isfile(p):
                data = open(p, "rb").read()
                if any(x in data for x in forms):
                    sys.exit(f"Error: {p} contains the private release key")
PY

mkdir -p release
cp "dist/$name.tar.gz" "release/$name.tar.gz"
openssl pkeyutl -sign -rawin -inkey "$key" -in "release/$name.tar.gz" -out "release/$name.tar.gz.sig"

list=$(mktemp)
trap 'rm -f "$list" "$list.sig"' EXIT
python3 - "$list" <<'PY'
import datetime, glob, hashlib, json, os, re, sys
log = open("CHANGELOG.md", encoding="utf-8").read()
releases = []
for p in glob.glob("release/OpenTTDAdmin-*.tar.gz"):
    v = p[len("release/OpenTTDAdmin-"):-len(".tar.gz")]
    m = re.search(rf"^## {re.escape(v)} \((\S+)\)\n(.*?)(?=^## |\Z)", log, re.M | re.S)
    if not m:
        sys.exit(f"Error: CHANGELOG.md does not describe {v}")
    data = open(p, "rb").read()
    releases.append({"version": v, "date": m[1], "size": len(data), "sha256": hashlib.sha256(data).hexdigest(), "notes": m[2].strip()})
releases.sort(key=lambda r: [int(x) for x in r["version"].split(".")], reverse=True)
open(sys.argv[1], "w", encoding="utf-8").write(json.dumps({"releases": releases}, ensure_ascii=False, indent=1))
PY
openssl pkeyutl -sign -rawin -inkey "$key" -in "$list" -out "$list.sig"
python3 - "$list" <<'PY'
import base64, json, sys
signed = open(sys.argv[1], encoding="utf-8").read()
signature = base64.b64encode(open(sys.argv[1] + ".sig", "rb").read()).decode()
open("release/releases.json", "w", encoding="utf-8").write(json.dumps({"signed": signed, "signature": signature}, indent=1) + "\n")
PY

for p in release/OpenTTDAdmin-*.tar.gz; do
    openssl pkeyutl -verify -rawin -pubin -inkey src/release.pub -in "$p" -sigfile "$p.sig" >/dev/null || die "$p has no valid signature"
done
echo "Release $version is ready in release/. Commit and push it to publish it."
