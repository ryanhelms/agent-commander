#!/bin/bash
set -euo pipefail

component="$(cd "$(dirname "$0")" && pwd -P)"
scratch="$(mktemp -d /private/tmp/ac-product-broker.XXXXXXXX)"
trap 'rm -rf -- "$scratch"' EXIT
mkdir -p "$scratch/home" "$scratch/tmp" "$scratch/modules"
export HOME="$scratch/home" TMPDIR="$scratch/tmp" CLANG_MODULE_CACHE_PATH="$scratch/modules"

swiftc "$component/Identity.swift" "$component/IdentityTests.swift" -framework Security -o "$scratch/identity-tests"
"$scratch/identity-tests"
swiftc "$component/Identity.swift" "$component/Completion.swift" "$component/Protocol.swift" "$component/BrokerMain.swift" -framework Security -o "$scratch/broker"

# No launchd service is registered. Ad-hoc product roles must fail before any
# listener/connection is opened; the timeout helper bounds accidental regressions.
for mode in serve probe; do
    case "$mode" in serve) role=local.agentcommander.broker;; probe) role=local.agentcommander.broker-client;; esac
    codesign --force --sign - --identifier "$role" "$scratch/broker"
    status=0
    output="$(python3 -c 'import subprocess, sys; p = subprocess.run(sys.argv[1:], capture_output=True, text=True, timeout=5); sys.stdout.write(p.stdout + p.stderr); sys.exit(p.returncode if p.returncode >= 0 else 125)' "$scratch/broker" "$mode" 2>&1)" || status=$?
    if [[ "$status" != 1 || "$output" != 'diagnostic unavailable' ]]; then
        printf '%s: unexpected exit %s: %s\n' "$mode" "$status" "$output" >&2
        exit 1
    fi
    printf 'ad-hoc %s: unavailable\n' "$mode"
done
echo 'product diagnostic checks passed'
