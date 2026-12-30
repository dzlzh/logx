#!/usr/bin/env bash
# Run once per Go toolchain on an Apple Silicon Mac with Xcode Command Line Tools.
set -euo pipefail

die() { echo "$*" >&2; exit 1; }

[[ $# == 1 && ${1-} =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$ ]] ||
  die "Usage: bash scripts/check-macos-arm64.sh <published-version-tag>"
tag=$1
cd "$(dirname "$0")/.."
commit=$(git rev-parse --verify "refs/tags/$tag^{commit}")
[[ $(uname -s) == Darwin && $(uname -m) == arm64 ]] || die "Run on native Apple Silicon macOS."

export GOENV=off GOTOOLCHAIN=local GOWORK=off
unset GOOS GOARCH GOFLAGS CGO_ENABLED LOGX_TEST_ZONE LOGX_SOAK_DURATION
version=$(go env GOVERSION)
macos=$(sw_vers -productVersion)
[[ $(go env GOHOSTOS) == darwin && $(go env GOHOSTARCH) == arm64 ]] ||
  die "Select a native darwin/arm64 Go toolchain."
[[ $(go env CGO_ENABLED) == 1 ]] || die "The default build must have cgo enabled."
xcrun --find otool >/dev/null
echo "Checking $tag $commit on macOS $macos, $version darwin/arm64"
ulimit -c 0

tmp=$(mktemp -d "${TMPDIR:-/tmp}/logx-arm64.XXXXXXXX")
tmp=$(cd "$tmp" && pwd -P)
trap 'chmod -R u+w "$tmp" && rm -rf -- "$tmp"' EXIT
mkdir "$tmp/logx" "$tmp/consumer"
git archive "$commit" | tar -xf - -C "$tmp/logx"

# The example module in the tree uses replace. The separate consumer must use
# the published module, starting with an empty module cache.
export GOMODCACHE="$tmp/modules" GOPROXY=https://proxy.golang.org
export GOSUMDB=sum.golang.org GONOPROXY=none GONOSUMDB=none
module=github.com/dzlzh/logx
cd "$tmp/consumer"
go mod init example.com/logx-check
go get "$module@$tag"
go mod verify
installed=$(go list -mod=readonly -m -f '{{if not .Replace}}{{.Version}}{{end}}' "$module")
[[ $installed == "$tag" ]] || die "Expected $module@$tag without a replacement."
for readme in README.md README.zh-CN.md; do
  awk '/^```go$/ { code=1; next } code && /^```$/ { exit } code' \
    "$tmp/logx/$readme" > "$readme.go"
done
cmp README.md.go README.zh-CN.md.go
grep -q '"github.com/dzlzh/logx"' README.md.go
printf 'package main\nimport _ "net"\nfunc main() {}\n' > net.go

failed=0
for dir in "$tmp/logx" "$tmp/logx/examples/orders"; do
  cd "$dir"
  if ! go vet -mod=readonly ./...; then failed=1; fi
  go list -mod=readonly -f '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}}{{end}}' ./... > "$tmp/list"
  [[ -s $tmp/list ]] || die "No test packages in $dir"
  cat "$tmp/list" >> "$tmp/packages"
done

# Inspect and launch each test binary separately. A loader error in one package
# must never hide a test failure in another.
probe() {
  local name=$1 binary="$tmp/$1" uuid=absent status=0 result=PASS
  local loader_error='^dyld\[[0-9]+\]: missing LC_UUID load command( in .+)?$'
  local build=(build)
  if [[ $name == *.test ]]; then build=(test -c); fi
  if ! go "${build[@]}" -mod=readonly -o "$binary" "$2"; then
    echo "FAIL $version $mode $name build"
    failed=1
    return
  fi
  if ! xcrun otool -l "$binary" > "$tmp/headers"; then
    echo "FAIL $version $mode $name otool"
    failed=1
    return
  fi
  if grep -qw LC_UUID "$tmp/headers"; then uuid=present; fi
  "$binary" > "$tmp/stdout" 2> "$tmp/stderr" || status=$?
  if [[ $status != 0 ]]; then
    result=FAIL
    if [[ $version == go1.21.13 && $mode == default && $uuid == absent && $status == 134 ]] &&
      [[ ! -s $tmp/stdout ]] &&
      grep -Eq "$loader_error" "$tmp/stderr" &&
      ! grep -Evq "$loader_error" "$tmp/stderr"; then
      result=KNOWN_LC_UUID
    fi
  elif [[ $name == quickstart ]]; then
    if [[ -s $tmp/stderr ]] || ! grep -q '"msg":"order created"' "$tmp/stdout" ||
      ! grep -q '"request_id":"req-1"' "$tmp/stdout"; then result=FAIL; fi
  elif [[ $name == *.test ]] && ! grep -qx PASS "$tmp/stdout"; then
    result=FAIL
  fi
  echo "$result $version $mode $name LC_UUID=$uuid exit=$status"
  if [[ $result != PASS ]]; then cat "$tmp/stdout" "$tmp/stderr"; fi
  if [[ $result == FAIL ]]; then failed=1; fi
}

modes=(default)
if [[ $version == go1.21.* ]]; then modes+=(external nocgo); fi
for mode in "${modes[@]}"; do
  unset GOFLAGS CGO_ENABLED
  case $mode in
    external) export GOFLAGS=-ldflags=-linkmode=external ;;
    nocgo) export CGO_ENABLED=0 ;;
  esac
  echo "Mode $mode CGO_ENABLED=$(go env CGO_ENABLED)"
  while IFS= read -r dir; do
    cd "$dir"
    probe "${dir##*/}.test" .
  done < "$tmp/packages"
  cd "$tmp/consumer"
  probe net net.go
  probe quickstart README.md.go
done
exit "$failed"
