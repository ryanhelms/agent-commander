#!/usr/bin/env bash
# Validate the contract on outgoing feature branch revisions.
set -euo pipefail

remote=$1
root=$(git rev-parse --show-toplevel)
cd "$root"
snapshot=
scratch=
cleanup() {
  if [ -n "$snapshot" ]; then git worktree remove --force "$snapshot"; fi
  if [ -n "$scratch" ]; then rmdir "$scratch"; fi
}
trap cleanup EXIT

contract_paths=(
  plugin-api internal/mcpbridge internal/service internal/hosted
  multiplayer/internal/device multiplayer/hostkit
  Sources/AgentCommander/PluginContract.generated.swift
  Sources/AgentCommander/ContractCatalog.generated.swift
  design/PLUGIN-PLATFORM.md design/system/tokens.json
  go.mod go.sum Makefile packaging/pre-push-contracts.sh
)
checked=
while read -r _local_ref local_sha remote_ref remote_sha; do
  case "$remote_ref" in refs/heads/*) ;; *) continue ;; esac
  if [[ "$local_sha" =~ ^0+$ ]]; then continue; fi
  if [ "$local_sha" = "$checked" ]; then continue; fi

  if git cat-file -e "$remote_sha^{commit}" 2>/dev/null; then
    base=$remote_sha
  elif ! base=$(git merge-base "refs/remotes/$remote/develop" "$local_sha" 2>/dev/null); then
    # An unseen destination could contain anything. Check the outgoing tree.
    base=$(git hash-object -t tree /dev/null)
  fi

  if git diff --quiet --no-ext-diff "$base" "$local_sha" -- "${contract_paths[@]}"; then
    continue
  else
    diff_status=$?
    if [ "$diff_status" -ne 1 ]; then exit "$diff_status"; fi
  fi

  echo "Checking plugin contracts before pushing $remote_ref"
  source=$root
  if [ "$local_sha" != "$(git rev-parse HEAD)" ] || [ -n "$(git status --porcelain)" ]; then
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/commander-contracts.XXXXXXXX")
    source=$scratch/checkout
    git worktree add --quiet --detach "$source" "$local_sha"
    snapshot=$source
  fi

  make -C "$source" test-contracts
  cleanup
  snapshot=
  scratch=
  checked=$local_sha
done
