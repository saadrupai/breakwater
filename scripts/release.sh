#!/usr/bin/env bash
# Builds Breakwater release archives for every platform plus SHA256SUMS into dist/release/<version>/.
# Usage: scripts/release.sh 0.2.0 [pricing-url]
set -euo pipefail
version="${1:?usage: scripts/release.sh VERSION [PRICING_URL]}"
pricing="${2:-}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="$root/dist/release/$version"
rm -rf "$out" && mkdir -p "$out"
ldflags="-s -w -X main.version=$version"
if [ -n "$pricing" ]; then
  ldflags="$ldflags -X github.com/saadrupai/breakwater/internal/license.PricingURL=$pricing"
fi
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"; arch="${target#*/}"
  name="breakwater_${version}_${os}_${arch}"
  stage="$(mktemp -d)"
  exe="breakwater"; [ "$os" = windows ] && exe="breakwater.exe"
  (cd "$root" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$ldflags" -o "$stage/$exe" ./cmd/breakwater)
  if [ "$os" = windows ]; then
    (cd "$stage" && python3 -I -c "import zipfile,sys; z=zipfile.ZipFile(sys.argv[1],'w',zipfile.ZIP_DEFLATED); z.write('$exe'); z.close()" "$out/$name.zip")
  else
    tar -C "$stage" -czf "$out/$name.tar.gz" "$exe"
  fi
  rm -rf "$stage"
done
(cd "$out" && sha256sum breakwater_* > SHA256SUMS)
echo "built $(ls "$out" | grep -c breakwater_) archives in dist/release/$version"
