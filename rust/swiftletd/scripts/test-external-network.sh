#!/usr/bin/env bash
# Tests the launcher entrypoint's external-network branch in a rootless network
# namespace (unshare -rn): with "externalNetwork": true it starts no dnsmasq and
# execs swiftletd even though no primary bridge has an IP; without the flag the
# same pod still fails with "No IP on br0". Needs unprivileged user namespaces.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

cat > "$work/swiftletd" <<'STUB'
#!/bin/sh
echo SWIFTLETD-STARTED
STUB
chmod +x "$work/swiftletd"
sed "s#/usr/local/bin/swiftletd#$work/swiftletd#g" "$here/launcher-entrypoint.sh" > "$work/entrypoint.sh"

# case NAME WANT-EXIT EXTERNAL: runs the entrypoint against a NAD-only intent.
case_() {
	local name=$1 want=$2 external=$3
	local dir="$work/$name"
	mkdir -p "$dir/run"
	cat > "$dir/intent.json" <<INTENT
{"guestId":"ns/g","network":true,"externalNetwork":$external,
 "nics":[{"name":"provisioning","type":"bridge","tapDevice":"tap0","bridge":"br0","mac":"52:54:00:00:10:01","multusInterface":"net1"}]}
INTENT
	set +e
	KUBESWIFT_INTENT_PATH="$dir/intent.json" KUBESWIFT_RUN_DIR="$dir/run" \
		unshare -rn sh -c 'ip link add br0 type bridge && ip link set br0 up && sh "$0"' "$work/entrypoint.sh" \
		> "$dir/out" 2>&1
	local got=$?
	set -e
	if [ "$got" != "$want" ]; then
		echo "FAIL $name: exit $got, want $want"; cat "$dir/out"; exit 1
	fi
	echo "ok   $name (exit $got)"
}

case_ external 0 true
grep -q SWIFTLETD-STARTED "$work/external/out" || { echo "FAIL external: swiftletd not started"; cat "$work/external/out"; exit 1; }
if ls "$work/external/run/ns-g/"*.start >/dev/null 2>&1; then
	echo "FAIL external: a dnsmasq was started"; exit 1
fi

case_ managed 1 false
grep -q "No IP on br0" "$work/managed/out" || { echo "FAIL managed: want 'No IP on br0'"; cat "$work/managed/out"; exit 1; }
echo PASS
