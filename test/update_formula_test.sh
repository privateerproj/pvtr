#!/usr/bin/env bash
#
# update_formula_test.sh: Tests for update-formula.sh validation and replacement
#

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UPDATE_SCRIPT="$SCRIPT_DIR/../.github/scripts/update-formula.sh"

TEST_TMP="$(mktemp -d)"
trap 'rm -rf "$TEST_TMP"' EXIT

# Sample valid formula fixture (based on pvtr.rb)
cat << 'EOF' > "$TEST_TMP/valid_pvtr.rb"
# typed: false
# frozen_string_literal: true

class Pvtr < Formula
  desc "Pluggable compliance testing framework"
  homepage "https://github.com/privateerproj/pvtr"
  license "Apache-2.0"

  if OS.mac?
    url "https://github.com/privateerproj/pvtr/releases/download/v0.24.2/pvtr_Darwin_all.tar.gz"
    sha256 "1111111111111111111111111111111111111111111111111111111111111111"
  elsif OS.linux? && Hardware::CPU.intel?
    url "https://github.com/privateerproj/pvtr/releases/download/v0.24.2/pvtr_Linux_x86_64.tar.gz"
    sha256 "2222222222222222222222222222222222222222222222222222222222222222"
  elsif OS.linux? && Hardware::CPU.arm?
    url "https://github.com/privateerproj/pvtr/releases/download/v0.24.2/pvtr_Linux_arm64.tar.gz"
    sha256 "3333333333333333333333333333333333333333333333333333333333333333"
  end

  link_overwrite "bin/privateer"

  def install
    bin.install "pvtr"
    bin.install_symlink "pvtr" => "privateer"
  end

  test do
    system "#{bin}/pvtr", "version"
  end
end
EOF

DARWIN_SHA="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
AMD64_SHA="bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
ARM64_SHA="cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
NEW_TAG="v0.24.4"

echo "Test 1: Valid formula updates successfully"
cp "$TEST_TMP/valid_pvtr.rb" "$TEST_TMP/test1.rb"
bash "$UPDATE_SCRIPT" "$TEST_TMP/test1.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA"
grep -q "sha256 \"${DARWIN_SHA}\"" < <(grep -A1 "releases/download/${NEW_TAG}/pvtr_Darwin_all.tar.gz" "$TEST_TMP/test1.rb")
grep -q "sha256 \"${AMD64_SHA}\"" < <(grep -A1 "releases/download/${NEW_TAG}/pvtr_Linux_x86_64.tar.gz" "$TEST_TMP/test1.rb")
grep -q "sha256 \"${ARM64_SHA}\"" < <(grep -A1 "releases/download/${NEW_TAG}/pvtr_Linux_arm64.tar.gz" "$TEST_TMP/test1.rb")
echo "  -> PASSED"

echo "Test 2: Legacy privateer_ prefix is updated to pvtr_"
sed 's/pvtr_/privateer_/g' "$TEST_TMP/valid_pvtr.rb" > "$TEST_TMP/test2.rb"
bash "$UPDATE_SCRIPT" "$TEST_TMP/test2.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA"
grep -q "releases/download/${NEW_TAG}/pvtr_Darwin_all.tar.gz" "$TEST_TMP/test2.rb"
grep -q "releases/download/${NEW_TAG}/pvtr_Linux_x86_64.tar.gz" "$TEST_TMP/test2.rb"
grep -q "releases/download/${NEW_TAG}/pvtr_Linux_arm64.tar.gz" "$TEST_TMP/test2.rb"
echo "  -> PASSED"

echo "Test 3: Missing checksum entry fails safely"
sed '/Hardware::CPU.arm?/,+2d' "$TEST_TMP/valid_pvtr.rb" > "$TEST_TMP/test3.rb"
if bash "$UPDATE_SCRIPT" "$TEST_TMP/test3.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA" 2>/dev/null; then
    echo "  -> FAILED (expected non-zero exit for missing checksum)" >&2
    exit 1
fi
echo "  -> PASSED"

echo "Test 4: Unexpected extra checksum fails safely"
sed '/sha256/ { p; }' "$TEST_TMP/valid_pvtr.rb" > "$TEST_TMP/test4.rb"
if bash "$UPDATE_SCRIPT" "$TEST_TMP/test4.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA" 2>/dev/null; then
    echo "  -> FAILED (expected non-zero exit for extra checksums)" >&2
    exit 1
fi
echo "  -> PASSED"

echo "Test 5: Invalid SHA256 format fails safely"
cp "$TEST_TMP/valid_pvtr.rb" "$TEST_TMP/test5.rb"
if bash "$UPDATE_SCRIPT" "$TEST_TMP/test5.rb" "$NEW_TAG" "invalid_short_hash" "$AMD64_SHA" "$ARM64_SHA" 2>/dev/null; then
    echo "  -> FAILED (expected non-zero exit for malformed SHA)" >&2
    exit 1
fi
echo "  -> PASSED"

echo "Test 6: Checksums follow platform conditions, not block order"
# Swap the intel and arm blocks. A positional replacement would put the
# amd64 checksum in the arm block.
awk '
/elsif OS\.linux\? && Hardware::CPU\.intel\?/ { intel = $0; getline intel_url; getline intel_sha; next }
/elsif OS\.linux\? && Hardware::CPU\.arm\?/ { print; getline; print; getline; print; print intel; print intel_url; print intel_sha; next }
{ print }
' "$TEST_TMP/valid_pvtr.rb" > "$TEST_TMP/test6.rb"
arm_line=$(grep -n 'CPU\.arm?' "$TEST_TMP/test6.rb" | cut -d: -f1)
intel_line=$(grep -n 'CPU\.intel?' "$TEST_TMP/test6.rb" | cut -d: -f1)
if [[ -z "$arm_line" || -z "$intel_line" ]] || (( arm_line > intel_line )); then
    echo "  -> FAILED (fixture did not swap the intel and arm blocks)" >&2
    exit 1
fi
bash "$UPDATE_SCRIPT" "$TEST_TMP/test6.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA"
grep -q "sha256 \"${DARWIN_SHA}\"" < <(grep -A1 "releases/download/${NEW_TAG}/pvtr_Darwin_all.tar.gz" "$TEST_TMP/test6.rb")
grep -q "sha256 \"${AMD64_SHA}\"" < <(grep -A1 "releases/download/${NEW_TAG}/pvtr_Linux_x86_64.tar.gz" "$TEST_TMP/test6.rb")
grep -q "sha256 \"${ARM64_SHA}\"" < <(grep -A1 "releases/download/${NEW_TAG}/pvtr_Linux_arm64.tar.gz" "$TEST_TMP/test6.rb")
echo "  -> PASSED"

echo "Test 7: Condition that disagrees with its archive URL fails safely"
# The intel condition guards the arm64 archive and vice versa, so each
# checksum would land next to the wrong archive.
sed -e 's/pvtr_Linux_x86_64/__SWAP__/' -e 's/pvtr_Linux_arm64/pvtr_Linux_x86_64/' -e 's/__SWAP__/pvtr_Linux_arm64/' \
    "$TEST_TMP/valid_pvtr.rb" > "$TEST_TMP/test7.rb"
cp "$TEST_TMP/test7.rb" "$TEST_TMP/test7.orig.rb"
if bash "$UPDATE_SCRIPT" "$TEST_TMP/test7.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA" 2>"$TEST_TMP/test7.err"; then
    echo "  -> FAILED (expected non-zero exit for mismatched condition and URL)" >&2
    exit 1
fi
if ! grep -q "is not paired" "$TEST_TMP/test7.err"; then
    echo "  -> FAILED (failed for a reason other than the pairing check)" >&2
    exit 1
fi
if ! cmp -s "$TEST_TMP/test7.rb" "$TEST_TMP/test7.orig.rb"; then
    echo "  -> FAILED (formula was modified despite validation failure)" >&2
    exit 1
fi
echo "  -> PASSED"

echo "Test 8: Unrecognized platform condition fails safely"
sed 's/if OS\.mac?/on_macos do/' "$TEST_TMP/valid_pvtr.rb" > "$TEST_TMP/test8.rb"
cp "$TEST_TMP/test8.rb" "$TEST_TMP/test8.orig.rb"
if bash "$UPDATE_SCRIPT" "$TEST_TMP/test8.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA" 2>/dev/null; then
    echo "  -> FAILED (expected non-zero exit for unrecognized condition)" >&2
    exit 1
fi
if ! cmp -s "$TEST_TMP/test8.rb" "$TEST_TMP/test8.orig.rb"; then
    echo "  -> FAILED (formula was modified despite validation failure)" >&2
    exit 1
fi
echo "  -> PASSED"

echo "Test 9: Rerunning on an updated formula leaves it unchanged"
cp "$TEST_TMP/test1.rb" "$TEST_TMP/test9.rb"
bash "$UPDATE_SCRIPT" "$TEST_TMP/test9.rb" "$NEW_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA"
if ! cmp -s "$TEST_TMP/test1.rb" "$TEST_TMP/test9.rb"; then
    echo "  -> FAILED (second run changed the formula)" >&2
    exit 1
fi
echo "  -> PASSED"

echo "Test 10: Pre-release v-prefixed tag updates successfully"
PRE_TAG="v0.25.0-rc.1"
cp "$TEST_TMP/valid_pvtr.rb" "$TEST_TMP/test10.rb"
bash "$UPDATE_SCRIPT" "$TEST_TMP/test10.rb" "$PRE_TAG" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA"
grep -qF "sha256 \"${DARWIN_SHA}\"" < <(grep -A1 -F "releases/download/${PRE_TAG}/pvtr_Darwin_all.tar.gz" "$TEST_TMP/test10.rb")
grep -qF "sha256 \"${AMD64_SHA}\"" < <(grep -A1 -F "releases/download/${PRE_TAG}/pvtr_Linux_x86_64.tar.gz" "$TEST_TMP/test10.rb")
grep -qF "sha256 \"${ARM64_SHA}\"" < <(grep -A1 -F "releases/download/${PRE_TAG}/pvtr_Linux_arm64.tar.gz" "$TEST_TMP/test10.rb")
echo "  -> PASSED"

echo "Test 11: Malformed or non-v release tags fail without modifying formula"
cp "$TEST_TMP/valid_pvtr.rb" "$TEST_TMP/test11.rb"
cp "$TEST_TMP/valid_pvtr.rb" "$TEST_TMP/test11.orig.rb"
for bad_tag in "0.24.4" "v0.24" "v0.24.4&test" "v0.24.4/extra" "v0.24.4 rc1" "v0.24.4-"; do
    if bash "$UPDATE_SCRIPT" "$TEST_TMP/test11.rb" "$bad_tag" "$DARWIN_SHA" "$AMD64_SHA" "$ARM64_SHA" 2>"$TEST_TMP/test11.err"; then
        echo "  -> FAILED (expected non-zero exit for invalid tag: $bad_tag)" >&2
        exit 1
    fi
    if ! grep -q "Invalid release tag format" "$TEST_TMP/test11.err"; then
        echo "  -> FAILED (unexpected error for invalid tag '$bad_tag': $(cat "$TEST_TMP/test11.err"))" >&2
        exit 1
    fi
    if ! cmp -s "$TEST_TMP/test11.rb" "$TEST_TMP/test11.orig.rb"; then
        echo "  -> FAILED (formula was modified on invalid tag: $bad_tag)" >&2
        exit 1
    fi
done
echo "  -> PASSED"

echo "All formula updater tests passed successfully!"
