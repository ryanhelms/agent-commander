#!/bin/bash
set -euo pipefail

# This creates only a disposable app/XPC bundle. It does not install or
# register a launchd helper, use a signing identity, or touch Keychain.
fixture_dir="$(cd "$(dirname "$0")" && pwd -P)"
shared_dir="$(cd "$fixture_dir/../../cmd/commander-broker" && pwd -P)"
scratch="$(mktemp -d /private/tmp/ac-broker-fixture.XXXXXXXX)"
trap 'rm -rf -- "$scratch"' EXIT
app="$scratch/Fixture.app"
service="$app/Contents/XPCServices/Broker.xpc"
service_name="local.agentcommander.fixture.${scratch##*.}"
mkdir -p "$app/Contents/MacOS" "$service/Contents/MacOS" "$scratch/home" "$scratch/tmp" "$scratch/modules"
export HOME="$scratch/home" TMPDIR="$scratch/tmp" CLANG_MODULE_CACHE_PATH="$scratch/modules"

swiftc "$shared_dir/Completion.swift" "$fixture_dir/CompletionTests.swift" -o "$scratch/completion-tests"
"$scratch/completion-tests"
swiftc "$shared_dir/Completion.swift" "$shared_dir/Protocol.swift" "$fixture_dir/Client.swift" -o "$app/Contents/MacOS/Client"
codesign --force --sign - --identifier local.agentcommander.fixture.client "$app/Contents/MacOS/Client"
client_hash="$(codesign -dvvvv "$app/Contents/MacOS/Client" 2>&1 | sed -n 's/^CDHash=//p')"
test "${#client_hash}" -eq 40

swiftc "$shared_dir/Protocol.swift" "$fixture_dir/Broker.swift" -o "$service/Contents/MacOS/Broker"
cat > "$service/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$service_name</string>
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
<key>CFBundleIdentifier</key><string>local.agentcommander.fixture.app</string>
<key>CFBundleExecutable</key><string>Client</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>FixtureServiceName</key><string>$service_name</string>
</dict></plist>
EOF

nonce=0123456789abcdef0123456789abcdef
expect() {
    local label="$1" expected_code="$2" expected_outcome="$3" actual output
    shift 3
    actual=0
    output="$("$@" 2>&1)" || actual=$?
    if [[ "$actual" != "$expected_code" || "$output" != *"OUTCOME=$expected_outcome"* ]]; then
        printf '%s: unexpected exit %s: %s\n' "$label" "$actual" "$output" >&2
        exit 1
    fi
    printf '%s: %s\n' "$label" "$expected_outcome"
}
client="$app/Contents/MacOS/Client"
expect valid 0 accepted "$client" "$broker_hash" 1 "$nonce"
expect unsupported-version 2 rejected "$client" "$broker_hash" 2 "$nonce"
expect malformed-challenge 2 rejected "$client" "$broker_hash" 1 malformed
expect stalled 5 timedOut "$client" "$broker_hash" 99 "$nonce"
# Invalidation and the 4102 error can race; accept either observed fail-closed
# terminal state, but never a crash, unrelated exit or successful handshake.
wrong_output="$("$client" 0000000000000000000000000000000000000000 1 "$nonce" 2>&1)" && wrong_code=0 || wrong_code=$?
if [[ "$wrong_code" == 3 && "$wrong_output" == *"OUTCOME=peerMismatch"* ]]; then
    echo 'wrong-broker: peerMismatch'
elif [[ "$wrong_code" == 4 && "$wrong_output" == *"OUTCOME=unavailable"* ]]; then
    echo 'wrong-broker: unavailable'
else
    printf 'wrong-broker: unexpected exit %s: %s\n' "$wrong_code" "$wrong_output" >&2
    exit 1
fi
cp "$app/Contents/MacOS/Client" "$scratch/client-original"
codesign --force --sign - --identifier local.agentcommander.fixture.wrong-client "$app/Contents/MacOS/Client"
expect wrong-client 4 unavailable "$client" "$broker_hash" 1 "$nonce"
cp "$scratch/client-original" "$app/Contents/MacOS/Client"
expect restored-client 0 accepted "$client" "$broker_hash" 1 "$nonce"
echo 'fixture peer and handshake checks passed'
