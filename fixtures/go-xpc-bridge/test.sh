#!/bin/bash
set -euo pipefail
fixture="$(cd "$(dirname "$0")" && pwd -P)"
root="$(cd "$fixture/../.." && pwd -P)"
scratch="$(mktemp -d /private/tmp/ac-go-xpc.XXXXXXXX)"
trap 'rm -rf -- "$scratch"' EXIT
app="$scratch/Fixture.app"
service="$app/Contents/XPCServices/Broker.xpc"
name="local.agentcommander.fixture.${scratch##*.}"
mkdir -p "$app/Contents/MacOS" "$service/Contents/MacOS" "$scratch/home" "$scratch/tmp" "$scratch/modules"
export HOME="$scratch/home" TMPDIR="$scratch/tmp" CLANG_MODULE_CACHE_PATH="$scratch/modules" GOPROXY=off GOSUMDB=off

cd "$root"
go build -o "$app/Contents/MacOS/Client" ./fixtures/go-xpc-bridge/client
codesign --force --sign - --identifier local.agentcommander.fixture.goclient "$app/Contents/MacOS/Client"
client_hash="$(codesign -dvvvv "$app/Contents/MacOS/Client" 2>&1 | sed -n 's/^CDHash=//p')"
test "${#client_hash}" -eq 40
swiftc cmd/commander-broker/Protocol.swift fixtures/macos-broker-xpc/Broker.swift -o "$service/Contents/MacOS/Broker"
cat > "$service/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$name</string>
<key>CFBundleExecutable</key><string>Broker</string>
<key>CFBundlePackageType</key><string>XPC!</string>
<key>FixtureClientCDHash</key><string>$client_hash</string>
<key>XPCService</key><dict><key>ServiceType</key><string>Application</string></dict>
</dict></plist>
EOF
codesign --force --sign - --identifier local.agentcommander.fixture.broker "$service"
broker_hash="$(codesign -dvvvv "$service" 2>&1 | sed -n 's/^CDHash=//p')"
test "${#broker_hash}" -eq 40
cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>local.agentcommander.fixture.goapp</string>
<key>CFBundleExecutable</key><string>Client</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>
EOF
client="$app/Contents/MacOS/Client"
expect() {
    local label="$1" wanted="$2" expected="$3" output status=0
    shift 3
    output="$("$@" 2>&1)" || status=$?
    if [[ "$status" != "$wanted" || "$output" != "$expected" ]]; then printf '%s: unexpected %s: %s\n' "$label" "$status" "$output" >&2; exit 1; fi
    printf '%s: %s\n' "$label" "$output"
}
expect allowed 0 'diagnostic complete' "$client" "$name" "$broker_hash" 1 5000
expect wrong-broker 1 'diagnostic unavailable' "$client" "$name" 0000000000000000000000000000000000000000 1 5000
expect invalid-version 1 'diagnostic unavailable' "$client" "$name" "$broker_hash" 2 5000
expect cancellation 3 'diagnostic deadline' "$client" "$name" "$broker_hash" 99 200
cp "$client" "$scratch/client-original"
codesign --force --sign - --identifier local.agentcommander.fixture.wrong-client "$client"
expect wrong-client 1 'diagnostic unavailable' "$client" "$name" "$broker_hash" 1 5000
cp "$scratch/client-original" "$client"
expect restored 0 'diagnostic complete' "$client" "$name" "$broker_hash" 1 5000

go build -o "$scratch/product" ./fixtures/go-xpc-bridge/product
codesign --force --sign - --identifier local.agentcommander.service "$scratch/product"
expect adhoc-product-refused 1 'diagnostic unavailable' "$scratch/product"
echo 'Go-to-XPC fixture checks passed'
