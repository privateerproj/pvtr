#!/usr/bin/env bash
#
# integration_token_test.sh: integration_test.sh traces its commands with
# set -x, and must never print GITHUB_TOKEN while doing so. Contributors run it
# with their own token (export GITHUB_TOKEN=$(gh auth token)), and the output
# outside GitHub Actions is not masked.
#
# It runs the script with a fake token and a stand-in pvtr that fails every
# command, so it stops at the plugin install and needs no network.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INTEGRATION_SCRIPT="$SCRIPT_DIR/integration_test.sh"

TEST_TMP="$(mktemp -d)"
trap 'rm -rf "$TEST_TMP"' EXIT

fake_pvtr="$TEST_TMP/pvtr"
printf '#!/bin/sh\nexit 1\n' > "$fake_pvtr"
chmod +x "$fake_pvtr"

token="ghp_integration_token_test_$$_do_not_print"
output="$TEST_TMP/output.txt"

set +e
GITHUB_TOKEN="$token" PVTR_BIN="$fake_pvtr" sh "$INTEGRATION_SCRIPT" > "$output" 2>&1
status=$?
set -e

if [[ "$status" -eq 0 ]]; then
    echo "FAIL: integration_test.sh passed with a pvtr that fails every command" >&2
    exit 1
fi
if ! grep -q '^+ ' "$output"; then
    echo "FAIL: integration_test.sh printed no traced commands, so this test checks nothing" >&2
    exit 1
fi
if grep -nF "$token" "$output" >&2; then
    echo "FAIL: integration_test.sh printed GITHUB_TOKEN (lines above)" >&2
    exit 1
fi

echo "integration_test.sh keeps GITHUB_TOKEN out of its trace"
