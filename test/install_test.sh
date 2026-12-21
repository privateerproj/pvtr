#!/usr/bin/env bash

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
INSTALL_SCRIPT="$REPO_ROOT/install.sh"

make_mock_commands() {
    local mock_bin="$1"
    local real_tar
    real_tar="$(type -P tar 2>/dev/null || command -v tar 2>/dev/null || echo /usr/bin/tar)"

    cat <<'EOF' > "$mock_bin/id"
#!/bin/bash
if [[ "${1:-}" == "-u" && -n "${MOCK_ID_U:-}" ]]; then
    printf '%s\n' "$MOCK_ID_U"
    exit 0
fi
exec /usr/bin/id "$@"
EOF

    cat <<'EOF' > "$mock_bin/uname"
#!/bin/bash
case "$1" in
    -s) printf '%s\n' "${MOCK_UNAME_S:-Linux}" ;;
    -m) printf '%s\n' "${MOCK_UNAME_M:-x86_64}" ;;
    *) /usr/bin/uname "$@" ;;
esac
EOF

    # Serves the release archive only under MOCK_ARCHIVE_NAME, so a request for
    # any other name 404s the way GitHub would. Every requested URL is appended
    # to MOCK_URL_LOG so tests can assert which release was fetched.
    cat <<'EOF' > "$mock_bin/curl"
#!/bin/bash
set -euo pipefail

output_file=""
url=""
while (($#)); do
    case "$1" in
        -o) output_file="$2"; shift 2 ;;
        --retry | --retry-delay) shift 2 ;;
        -*) shift ;;
        *) url="$1"; shift ;;
    esac
done

[[ -n "$url" ]] || exit 1
printf '%s\n' "$url" >> "${MOCK_URL_LOG:-/dev/null}"

if [[ "$url" == *"checksums.txt" ]]; then
    [[ "${MOCK_FAIL_CHECKSUM_DOWNLOAD:-0}" == "1" ]] && exit 22
    [[ "$(basename "$url")" == "$MOCK_CHECKSUMS_NAME" ]] || exit 22
    printf '%s\n' "$MOCK_CHECKSUMS_CONTENT" > "$output_file"
    exit 0
fi

[[ "$(basename "$url")" == "$MOCK_ARCHIVE_NAME" ]] || exit 22
if [[ -n "${MOCK_ARCHIVE_FILE:-}" && -f "$MOCK_ARCHIVE_FILE" ]]; then
    cat "$MOCK_ARCHIVE_FILE" > "$output_file"
else
    printf 'mock archive' > "$output_file"
fi
EOF

    cat <<EOF > "$mock_bin/tar"
#!/bin/bash
set -euo pipefail

if [[ "\${MOCK_USE_REAL_TAR:-0}" == "1" ]]; then
    exec "$real_tar" "\$@"
fi

if [[ "\${MOCK_TAR_FAIL:-0}" == "1" ]]; then
    echo "tar: pvtr: Not found in archive" >&2
    exit 1
fi

target_dir=""
while ((\$#)); do
    case "\$1" in
        -C) target_dir="\$2"; shift 2 ;;
        *) shift ;;
    esac
done

mkdir -p "\$target_dir"
printf '#!/bin/sh\\nexit 0\\n' > "\$target_dir/pvtr"
EOF

    cat <<'EOF' > "$mock_bin/sha256sum"
#!/bin/bash
printf '%s  %s\n' "${MOCK_ACTUAL_CHECKSUM:-expected-checksum}" "$1"
EOF

    cat <<'EOF' > "$mock_bin/shasum"
#!/bin/bash
[[ "${1:-}" == "-a" && "${2:-}" == "256" ]] || exit 2
printf '%s  %s\n' "${MOCK_ACTUAL_CHECKSUM:-expected-checksum}" "$3"
EOF

    cat <<'EOF' > "$mock_bin/gh"
#!/bin/bash
printf '%s\n' "$*" >> "${MOCK_GH_LOG:-/dev/null}"
if [[ "$1" == "auth" && "$2" == "status" ]]; then
    exit "${MOCK_GH_AUTH_EXIT:-0}"
fi
if [[ "$1" == "api" && "$2" == *"/releases/latest" ]]; then
    printf '%s\n' "${MOCK_GH_LATEST_TAG:-v0.23.2}"
    exit 0
fi
if [[ "$1" == "api" && "$2" == *"/commits/"* ]]; then
    printf '%s\n' "${MOCK_GH_COMMIT_SHA-0123456789abcdef0123456789abcdef01234567}"
    exit 0
fi
exit "${MOCK_GH_EXIT:-0}"
EOF

    chmod +x "$mock_bin/id" "$mock_bin/uname" "$mock_bin/curl" "$mock_bin/tar" "$mock_bin/sha256sum" "$mock_bin/shasum" "$mock_bin/gh"
}

fail() {
    echo "FAIL: ${FUNCNAME[1]}: $1"
    [[ $# -gt 1 ]] && echo "$2"
    exit 1
}

assert_contains() {
    [[ "$1" == *"$2"* ]] || fail "expected output to contain: $2" "$1"
}

assert_not_contains() {
    [[ "$1" != *"$2"* ]] || fail "expected output NOT to contain: $2" "$1"
}

assert_equals() {
    [[ "$1" == "$2" ]] || fail "expected '$2', got '$1'"
}

# Evaluates a snippet with install.sh sourced, mocked commands, and an isolated
# HOME. Extra arguments are visible to the snippet as "$1", "$2", ... Stdin comes
# from SANDBOX_STDIN, which defaults to /dev/null so a stray prompt cannot hang.
# Sourcing must not trigger main; that guard is exercised by test_source_does_not_install.
run_in_sandbox() {
    local work_dir="$1" snippet="$2"
    shift 2

    local mock_bin="$work_dir/mock-bin"
    mkdir -p "$mock_bin" "$work_dir/home"
    make_mock_commands "$mock_bin"

    (
        export PATH="$mock_bin:$PATH"
        if [[ "${SANDBOX_UNSET_HOME:-0}" == "1" ]]; then
            unset HOME
        elif [[ -n "${SANDBOX_HOME:-}" ]]; then
            export HOME="$SANDBOX_HOME"
        else
            export HOME="$work_dir/home"
        fi
        export MOCK_UNAME_S MOCK_UNAME_M MOCK_ARCHIVE_NAME MOCK_CHECKSUMS_CONTENT
        export MOCK_CHECKSUMS_NAME MOCK_ACTUAL_CHECKSUM MOCK_FAIL_CHECKSUM_DOWNLOAD
        export MOCK_TAR_FAIL MOCK_USE_REAL_TAR MOCK_ARCHIVE_FILE MOCK_URL_LOG MOCK_GH_EXIT MOCK_GH_AUTH_EXIT MOCK_GH_LATEST_TAG MOCK_GH_COMMIT_SHA MOCK_GH_LOG MOCK_ID_U SHELL PVTR_VERSION
        # The developer's own settings must not decide where completions go.
        export XDG_DATA_HOME="${SANDBOX_XDG_DATA_HOME:-}" XDG_CONFIG_HOME="${SANDBOX_XDG_CONFIG_HOME:-}" ZDOTDIR=""
        bash -c 'source "$1"; snippet="$2"; shift 2; eval "$snippet"' \
            _ "$INSTALL_SCRIPT" "$snippet" "$@" < "${SANDBOX_STDIN:-/dev/null}"
    )
}

# Assigns the caller's `work_dir` and resets mock state. Must be called
# directly, not in a command substitution, so the assignments survive.
setup() {
    MOCK_UNAME_S=Linux
    MOCK_UNAME_M=x86_64
    MOCK_ARCHIVE_NAME=pvtr_Linux_x86_64.tar.gz
    MOCK_CHECKSUMS_NAME=checksums.txt
    MOCK_CHECKSUMS_CONTENT='expected-checksum  pvtr_Linux_x86_64.tar.gz'
    MOCK_ACTUAL_CHECKSUM=expected-checksum
    MOCK_FAIL_CHECKSUM_DOWNLOAD=0
    MOCK_TAR_FAIL=0
    MOCK_USE_REAL_TAR=0
    MOCK_ARCHIVE_FILE=""
    MOCK_GH_EXIT=0
    MOCK_GH_AUTH_EXIT=0
    MOCK_GH_LATEST_TAG=v0.23.2
    MOCK_GH_COMMIT_SHA=0123456789abcdef0123456789abcdef01234567
    SHELL=/bin/bash
    PVTR_VERSION=""
    SANDBOX_STDIN=/dev/null
    SANDBOX_XDG_DATA_HOME=""
    SANDBOX_XDG_CONFIG_HOME=""
    SANDBOX_UNSET_HOME=0
    SANDBOX_HOME=""
    MOCK_ID_U=""
    work_dir="$(mktemp -d)"
    MOCK_URL_LOG="$work_dir/urls.txt"
    MOCK_GH_LOG="$work_dir/gh.txt"
}

# --- attestation verification ------------------------------------------------

test_attestation_flag_verifies_and_installs() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'main -a -p "$1"' "$work_dir/bin")"
    assert_contains "$output" "Attestation verified."
    [[ -x "$work_dir/bin/pvtr" ]] || fail "expected binary to be installed"
    assert_contains "$(cat "$MOCK_GH_LOG")" "attestation verify"
    assert_contains "$(cat "$MOCK_GH_LOG")" "--repo privateerproj/pvtr"
    assert_contains "$(cat "$MOCK_GH_LOG")" "--signer-workflow github-community-projects/ospo-reusable-workflows/.github/workflows/release.yaml"
    assert_contains "$(cat "$MOCK_GH_LOG")" "--source-digest 0123456789abcdef0123456789abcdef01234567"
    assert_contains "$(cat "$MOCK_URL_LOG")" "/releases/download/v0.23.2/"
}

test_attestation_flag_fails_when_gh_verify_fails() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_GH_EXIT=1
    local output
    if output="$(run_in_sandbox "$work_dir" 'main -a -p "$1"' "$work_dir/bin" 2>&1)"; then
        fail "expected main -a to fail when gh attestation verify fails"
    fi
    assert_contains "$output" "Attestation verification failed"
    [[ ! -e "$work_dir/bin/pvtr" ]] || fail "binary should not be installed when attestation fails"
}

test_attestation_flag_requires_gh() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local restricted_bin="$work_dir/restricted-bin"
    mkdir -p "$restricted_bin"
    make_mock_commands "$restricted_bin"
    rm -f "$restricted_bin/gh"
    local tool
    for tool in bash awk mkdir mktemp cp chmod mv rm grep cat basename dirname uname; do
        ln -sf "$(command -v "$tool")" "$restricted_bin/$tool" 2>/dev/null || true
    done

    local output
    if output="$(PATH="$restricted_bin" HOME="$work_dir/home" \
        bash -c 'source "$1"; main -a -p "$2"' _ "$INSTALL_SCRIPT" "$work_dir/bin" 2>&1)"; then
        fail "expected main -a to fail when gh is missing"
    fi
    assert_contains "$output" "gh is required for attestation verification (-a)"
}

test_default_does_not_run_gh_attestation() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'main -p "$1"' "$work_dir/bin" > /dev/null
    [[ ! -s "$MOCK_GH_LOG" ]] || fail "gh should not be called without -a"
    [[ -x "$work_dir/bin/pvtr" ]] || fail "expected binary to be installed"
}

test_attestation_flag_requires_gh_auth() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_GH_AUTH_EXIT=1
    local output
    if output="$(run_in_sandbox "$work_dir" 'main -a -p "$1"' "$work_dir/bin" 2>&1)"; then
        fail "expected main -a to fail when gh is not authenticated"
    fi
    assert_contains "$output" "gh is not authenticated"
    [[ ! -s "$MOCK_URL_LOG" ]] || fail "should not download anything when gh is not authenticated"
}

test_attestation_flag_rejects_older_version() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    if output="$(run_in_sandbox "$work_dir" 'main -a -v v0.23.1 -p "$1"' "$work_dir/bin" 2>&1)"; then
        fail "expected main -a -v v0.23.1 to fail"
    fi
    assert_contains "$output" "only supported for v0.23.2 and later"
    [[ ! -s "$MOCK_URL_LOG" ]] || fail "should not download anything for unsupported version"
}

test_attestation_flag_fails_on_empty_source_digest() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_GH_COMMIT_SHA=""
    local output
    if output="$(run_in_sandbox "$work_dir" 'main -a -p "$1"' "$work_dir/bin" 2>&1)"; then
        fail "expected main -a to fail when source_digest is empty"
    fi
    assert_contains "$output" "Invalid or empty source digest"
    [[ ! -e "$work_dir/bin/pvtr" ]] || fail "binary should not be installed when source_digest is empty"
}

test_detects_linux_arm64_from_aarch64() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_UNAME_M=aarch64
    assert_equals "$(run_in_sandbox "$work_dir" 'detect_platform; echo "$PLATFORM"')" "Linux_arm64"
}

test_detects_universal_darwin_archive() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    # Darwin archives are universal, so an unrecognised arch must not matter.
    MOCK_UNAME_S=Darwin
    MOCK_UNAME_M=some_future_arch
    assert_equals "$(run_in_sandbox "$work_dir" 'detect_platform; echo "$PLATFORM"')" "Darwin_all"
}

test_rejects_unsupported_os() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_UNAME_S=MINGW64_NT-10.0
    local output
    output="$(run_in_sandbox "$work_dir" 'detect_platform' 2>&1)" \
        && fail "expected detect_platform to reject an unsupported OS"
    assert_contains "$output" "Unsupported OS"
}

test_rejects_unsupported_arch() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_UNAME_M=riscv64
    local output
    output="$(run_in_sandbox "$work_dir" 'detect_platform' 2>&1)" \
        && fail "expected detect_platform to reject an unsupported architecture"
    assert_contains "$output" "Unsupported architecture"
}

# detect_platform reports failure through `fail`, which exits. If it were called
# in a command substitution that exit would unwind only the subshell, and main
# would carry on and download with an empty platform.
test_unsupported_platform_aborts_main() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_UNAME_S=MINGW64_NT-10.0
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' "$work_dir/install" 2>&1)" \
        && fail "expected main to abort on an unsupported platform"
    assert_contains "$output" "Unsupported OS"
    assert_not_contains "$output" "Failed to download"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not attempt a download after platform detection fails"
}

# --- prerequisites -----------------------------------------------------------

# A function named `command` shadows the builtin, which lets these tests
# simulate a missing tool without rebuilding PATH.
test_requires_a_checksum_tool() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" \
        'command() { [[ "$2" == sha256sum || "$2" == shasum ]] && return 1; builtin command "$@"; }
         ensure_prerequisites' 2>&1)" \
        && fail "expected ensure_prerequisites to require a checksum tool"
    assert_contains "$output" "Neither sha256sum nor shasum is available"
}

test_requires_curl() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" \
        'command() { [[ "$2" == curl ]] && return 1; builtin command "$@"; }
         ensure_prerequisites' 2>&1)" \
        && fail "expected ensure_prerequisites to require curl"
    assert_contains "$output" "curl is required"
}

test_prerequisites_pass_on_a_normal_system() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'ensure_prerequisites' \
        || fail "expected ensure_prerequisites to pass on this machine"
}

test_falls_back_to_shasum_when_sha256sum_missing() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" \
        'command() { [[ "$2" == sha256sum ]] && return 1; builtin command "$@"; }
         shasum() { echo "SHASUM_USED:$*" >&2; command shasum "$@"; }
         main -p "$1" -y' "$work_dir/install" 2>&1)" \
        || fail "expected install to fall back to shasum -a 256" "$output"
    assert_contains "$output" "SHASUM_USED:-a 256"
    assert_contains "$output" "Checksum verified."
    [[ -f "$work_dir/install/pvtr" ]] || fail "expected pvtr to be installed via shasum fallback"
}

# Missing tools must be reported before anything is fetched.
test_missing_tool_aborts_before_download() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" \
        'command() { [[ "$2" == sha256sum || "$2" == shasum ]] && return 1; builtin command "$@"; }
         main -p "$1"' "$work_dir/install" 2>&1)" \
        && fail "expected main to abort when no checksum tool is available"
    assert_contains "$output" "Neither sha256sum nor shasum is available"
    assert_not_contains "$output" "Checksum mismatch"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download before checking prerequisites"
}

# --- download and verification ----------------------------------------------

test_installs_when_checksum_matches() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        || fail "expected install to succeed when checksum matches" "$output"
    [[ -f "$work_dir/install/pvtr" ]] || fail "expected pvtr to be installed"
    [[ -x "$work_dir/install/pvtr" ]] || fail "expected pvtr to be executable"
}

test_falls_back_to_legacy_archive_name() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_ARCHIVE_NAME=privateer_Linux_x86_64.tar.gz
    MOCK_CHECKSUMS_CONTENT='expected-checksum  privateer_Linux_x86_64.tar.gz'

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        || fail "expected fallback to legacy privateer_* archive name" "$output"
    assert_contains "$output" "privateer_Linux_x86_64.tar.gz"
}

# v0.21.0 and earlier named the checksums file privateer_<version>_checksums.txt.
test_falls_back_to_legacy_checksums_name() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_ARCHIVE_NAME=privateer_Linux_x86_64.tar.gz
    MOCK_CHECKSUMS_NAME=privateer_0.21.0_checksums.txt
    MOCK_CHECKSUMS_CONTENT='expected-checksum  privateer_Linux_x86_64.tar.gz'

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/download/v0.21.0 v0.21.0 2>&1)" \
        || fail "expected fallback to the legacy checksums file name" "$output"
    assert_contains "$output" "Verifying against privateer_0.21.0_checksums.txt"
    [[ -f "$work_dir/install/pvtr" ]] || fail "expected pvtr to be installed"
}

# The legacy name embeds a version number, so it is unknowable for "latest" and
# must not be probed there.
test_latest_does_not_probe_legacy_checksums_name() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest > /dev/null
    assert_not_contains "$(cat "$MOCK_URL_LOG")" "privateer_latest_checksums.txt"
}

test_fails_when_no_archive_found() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_ARCHIVE_NAME=pvtr_Linux_riscv64.tar.gz

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        && fail "expected install to fail when no archive matches"
    assert_contains "$output" "Failed to download a release archive"
}

test_fails_when_checksum_download_fails() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_FAIL_CHECKSUM_DOWNLOAD=1

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        && fail "expected install to fail when checksums download fails"
    assert_contains "$output" "Failed to download a checksums file"
    [[ ! -f "$work_dir/install/pvtr" ]] || fail "must not install an unverified binary"
}

test_fails_when_archive_missing_from_checksums() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_CHECKSUMS_CONTENT='expected-checksum  some_other_archive.tar.gz'

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        && fail "expected install to fail when the archive has no checksum entry"
    assert_contains "$output" "No entry for"
    [[ ! -f "$work_dir/install/pvtr" ]] || fail "must not install an unverified binary"
}

test_fails_when_checksum_mismatches() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_ACTUAL_CHECKSUM=different-checksum

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        && fail "expected install to fail when checksum mismatches"
    assert_contains "$output" "Checksum mismatch"
    [[ ! -f "$work_dir/install/pvtr" ]] || fail "must not install a tampered binary"
}

# The binary is staged and renamed into place, so a failure part-way through
# must not leave anything at the install path.
test_leaves_no_binary_when_extraction_fails() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_TAR_FAIL=1

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        && fail "expected install to fail when extraction fails"
    assert_contains "$output" "does not contain a pvtr binary"
    [[ ! -e "$work_dir/install/pvtr" ]] || fail "must not leave a partial binary behind"
}

make_test_archive() {
    local dir="$1" payload_output="${2:-hello from extracted fixture}"
    local stage_dir="$dir/archive-stage"
    mkdir -p "$stage_dir"
    cat <<EOF > "$stage_dir/pvtr"
#!/bin/sh
echo "$payload_output"
EOF
    chmod +x "$stage_dir/pvtr"
    tar -czf "$dir/fixture.tar.gz" -C "$stage_dir" pvtr
    rm -rf "$stage_dir"
}

test_extracts_real_archive_successfully() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_test_archive "$work_dir" "real archive binary payload"
    MOCK_ARCHIVE_FILE="$work_dir/fixture.tar.gz"
    MOCK_USE_REAL_TAR=1

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        || fail "expected install to succeed with real archive" "$output"

    local binary="$work_dir/install/pvtr"
    [[ -f "$binary" ]] || fail "expected installed pvtr to exist"
    [[ -x "$binary" ]] || fail "expected installed pvtr to be executable"
    assert_equals "$("$binary")" "real archive binary payload"
}

test_checksum_mismatch_preserves_existing_installed_binary() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/install"
    cat <<'EOF' > "$work_dir/install/pvtr"
#!/bin/sh
echo "original installed binary"
EOF
    chmod 755 "$work_dir/install/pvtr"

    make_test_archive "$work_dir" "tampered new binary"
    MOCK_ARCHIVE_FILE="$work_dir/fixture.tar.gz"
    MOCK_USE_REAL_TAR=1
    MOCK_ACTUAL_CHECKSUM=different-checksum

    local output
    output="$(run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest 2>&1)" \
        && fail "expected install to fail when checksum mismatches"

    assert_contains "$output" "Checksum mismatch"
    local binary="$work_dir/install/pvtr"
    [[ -f "$binary" ]] || fail "expected existing binary to remain"
    [[ -x "$binary" ]] || fail "expected existing binary to remain executable"
    assert_equals "$("$binary")" "original installed binary"
}

test_removes_staged_file_on_success() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'download_release "$1" "$2" "$3" "$4"' \
        "$work_dir/install" Linux_x86_64 https://example.test/latest/download latest > /dev/null
    local leftovers
    leftovers="$(find "$work_dir/install" -name '.pvtr.download.*' | wc -l | tr -d ' ')"
    assert_equals "$leftovers" "0"
}

# --- version selection -------------------------------------------------------

test_defaults_to_latest_release() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    assert_equals "$(run_in_sandbox "$work_dir" 'release_base_url latest')" \
        "https://github.com/privateerproj/pvtr/releases/latest/download"
}

test_pins_requested_version() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    assert_equals "$(run_in_sandbox "$work_dir" 'release_base_url v0.22.0')" \
        "https://github.com/privateerproj/pvtr/releases/download/v0.22.0"
}

test_normalizes_version_without_v_prefix() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    assert_equals "$(run_in_sandbox "$work_dir" 'release_base_url 0.22.0')" \
        "https://github.com/privateerproj/pvtr/releases/download/v0.22.0"
}

test_version_flag_reaches_the_download_url() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'main -p "$1" -v v0.22.0 -y' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$MOCK_URL_LOG")" "/releases/download/v0.22.0/pvtr_Linux_x86_64.tar.gz"
}

test_version_env_var_is_honoured() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    PVTR_VERSION=v0.21.0
    run_in_sandbox "$work_dir" 'main -p "$1" -y' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$MOCK_URL_LOG")" "/releases/download/v0.21.0/"
}

test_version_flag_beats_env_var() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    PVTR_VERSION=v0.21.0
    run_in_sandbox "$work_dir" 'main -p "$1" -v v0.22.0 -y' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$MOCK_URL_LOG")" "/releases/download/v0.22.0/"
    assert_not_contains "$(cat "$MOCK_URL_LOG")" "v0.21.0"
}

test_rejects_empty_version() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'release_base_url ""' 2>&1)" \
        && fail "expected release_base_url to reject an empty version"
    assert_contains "$output" "must not be empty"

    output="$(run_in_sandbox "$work_dir" 'main -p "$1" -v ""' "$work_dir/install" 2>&1)" \
        && fail "expected main to reject an empty -v flag"
    assert_contains "$output" "must not be empty"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download when -v is empty"

    output="$(run_in_sandbox "$work_dir" 'release_base_url() { fail "bad version"; }; main -p "$1" -v v0.22.0' "$work_dir/install" 2>&1)" \
        && fail "expected main to abort when release_base_url fails"
    assert_contains "$output" "bad version"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download when release_base_url fails"
}

# --- install directory -------------------------------------------------------

test_fails_before_downloading_when_dir_not_writable() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    if [[ "$EUID" -eq 0 ]]; then
        echo "SKIP: ${FUNCNAME[0]} (running as root)"
        return
    fi

    local readonly_dir="$work_dir/readonly"
    mkdir -p "$readonly_dir"
    chmod 555 "$readonly_dir"

    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' "$readonly_dir/bin" 2>&1)" \
        && fail "expected main to fail when the install dir is not writable"
    assert_contains "$output" "not writable"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download before checking writability"
    chmod 755 "$readonly_dir"
}

test_relative_install_dir_is_made_absolute() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(cd "$work_dir" && run_in_sandbox "$work_dir" 'main -p "$1" -y' relative-bin 2>&1)"
    assert_contains "$output" "Installed $work_dir/relative-bin/pvtr"
    assert_contains "$(cat "$work_dir/home/.bashrc")" "export PATH='$work_dir/relative-bin':\"\$PATH\""
}

# A './' left in the path would leak into the PATH line printed to the user.
test_install_dir_is_normalized() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    assert_equals "$(run_in_sandbox "$work_dir" 'abspath ./e2e/bin')" "$PWD/e2e/bin"
    assert_equals "$(run_in_sandbox "$work_dir" 'abspath /opt//pvtr/./bin/')" "/opt/pvtr/bin"
    assert_equals "$(run_in_sandbox "$work_dir" 'abspath /')" "/"
    assert_equals "$(run_in_sandbox "$work_dir" 'abspath /already/absolute')" "/already/absolute"
}

test_rejects_empty_install_dir() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'abspath ""' 2>&1)" \
        && fail "expected abspath to reject an empty path"
    assert_contains "$output" "must not be empty"

    output="$(run_in_sandbox "$work_dir" 'main -p ""' 2>&1)" \
        && fail "expected main to reject an empty -p flag"
    assert_contains "$output" "must not be empty"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download when -p is empty"
}

test_fails_before_downloading_when_target_is_a_file() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local file_path="$work_dir/notadir"
    : > "$file_path"

    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' "$file_path" 2>&1)" \
        && fail "expected main to fail when -p points to an existing file"
    assert_contains "$output" "not a directory"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download when target path is a file"
}

test_fails_before_downloading_when_parent_is_a_file() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local file_path="$work_dir/notadir"
    : > "$file_path"

    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' "$file_path/bin" 2>&1)" \
        && fail "expected main to fail when an ancestor of -p is a file"
    assert_contains "$output" "not a directory"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download when an ancestor path is a file"
}

# --- PATH handling -----------------------------------------------------------

test_path_is_not_modified_without_consent() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'update_path "$1" false' "$work_dir/install" 2>&1)"
    assert_contains "$output" "add $work_dir/install to your PATH"
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not edit shell config without consent"
}

test_path_is_modified_with_consent() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$work_dir/home/.bashrc")" "export PATH='$work_dir/install':\"\$PATH\""

    local output
    output="$(run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" 2>&1)"
    assert_contains "$output" "already references"
    assert_equals "$(grep -c "$work_dir/install" "$work_dir/home/.bashrc")" "1"
}

# The startup line holds the directory as data: $, backticks, command
# substitutions and quotes in the path must survive sourcing unchanged instead
# of expanding (or running) at shell startup.
test_path_line_escapes_shell_metacharacters() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local weird="$work_dir/inst(1) \$HOME \`echo b\` \$(echo c) 'q'"
    run_in_sandbox "$work_dir" 'update_path "$1" true' "$weird" > /dev/null

    local resolved
    resolved="$(HOME="$work_dir/home" bash -c 'source "$HOME/.bashrc"; printf %s "${PATH%%:*}"')"
    assert_equals "$resolved" "$weird"
}

# fish single quotes only treat \ and ' specially, so check the exact string
# rather than only a round trip through a bash-sourced config.
test_fish_quote_escapes_quote_and_backslash() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    assert_equals "$(run_in_sandbox "$work_dir" 'fish_quote "$1"' "a'b\\c")" "'a\\'b\\\\c'"
}

# The written line holds the escaped directory, so the raw-directory check
# alone would miss it and a second call would append a duplicate.
test_update_path_twice_appends_once_with_quoted_dir() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local weird="$work_dir/O'Brien/inst"
    run_in_sandbox "$work_dir" 'update_path "$1" true' "$weird" > /dev/null

    local output
    output="$(run_in_sandbox "$work_dir" 'update_path "$1" true' "$weird" 2>&1)"
    assert_contains "$output" "already references"
    assert_equals "$(grep -c '^export PATH=' "$work_dir/home/.bashrc")" "1"
}

test_fish_update_path_twice_appends_once_with_backslash_dir() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/usr/local/bin/fish
    local weird="$work_dir/back\\slash"
    run_in_sandbox "$work_dir" 'update_path "$1" true' "$weird" > /dev/null

    local output
    output="$(run_in_sandbox "$work_dir" 'update_path "$1" true' "$weird" 2>&1)"
    assert_contains "$output" "already references"
    assert_equals "$(grep -c '^fish_add_path' "$work_dir/home/.config/fish/config.fish")" "1"
}

test_prompt_accepts_yes() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf 'y\n' > "$work_dir/reply"
    SANDBOX_STDIN="$work_dir/reply"

    run_in_sandbox "$work_dir" 'is_interactive() { return 0; }; update_path "$1" false' \
        "$work_dir/install" > /dev/null 2>&1
    assert_contains "$(cat "$work_dir/home/.bashrc")" "export PATH='$work_dir/install':\"\$PATH\""
}

test_prompt_declines_on_no() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf 'n\n' > "$work_dir/reply"
    SANDBOX_STDIN="$work_dir/reply"

    local output
    output="$(run_in_sandbox "$work_dir" 'is_interactive() { return 0; }; update_path "$1" false' \
        "$work_dir/install" 2>&1)"
    assert_contains "$output" "add $work_dir/install to your PATH"
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not edit shell config when user replies n"
}

test_prompt_declines_on_empty_enter() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf '\n' > "$work_dir/reply"
    SANDBOX_STDIN="$work_dir/reply"

    local output
    output="$(run_in_sandbox "$work_dir" 'is_interactive() { return 0; }; update_path "$1" false' \
        "$work_dir/install" 2>&1)"
    assert_contains "$output" "add $work_dir/install to your PATH"
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not edit shell config on default empty Enter"
}

# Ctrl-D makes `read` return non-zero, which under `set -e` would otherwise
# abort the script after the binary is already installed.
test_eof_at_prompt_declines_without_aborting() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" \
        'is_interactive() { return 0; }; update_path "$1" false; echo REACHED_END' \
        "$work_dir/install" 2>&1)" \
        || fail "expected EOF at the prompt to decline, not abort" "$output"
    assert_contains "$output" "REACHED_END"
    assert_contains "$output" "add $work_dir/install to your PATH"
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not edit shell config on EOF"
}

# macOS terminals start login shells, which read .bash_profile, not .bashrc.
test_bash_on_macos_uses_bash_profile() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    MOCK_UNAME_S=Darwin
    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$work_dir/home/.bash_profile")" "export PATH='$work_dir/install':\"\$PATH\""
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not write .bashrc on macOS"
}

test_bash_on_linux_uses_bashrc() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$work_dir/home/.bashrc")" "export PATH='$work_dir/install':\"\$PATH\""
    [[ ! -f "$work_dir/home/.bash_profile" ]] || fail "must not write .bash_profile on Linux"
}

test_fish_gets_native_path_syntax() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/usr/local/bin/fish
    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$work_dir/home/.config/fish/config.fish")" "fish_add_path '$work_dir/install'"
}

test_fish_path_honours_xdg_config_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/usr/local/bin/fish
    SANDBOX_XDG_CONFIG_HOME="$work_dir/xdg-config"
    local output
    output="$(run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install")"
    assert_contains "$(cat "$work_dir/xdg-config/fish/config.fish")" "fish_add_path '$work_dir/install'"
    assert_contains "$output" "Added $work_dir/install to PATH in $work_dir/xdg-config/fish/config.fish"
    [[ ! -e "$work_dir/home/.config/fish/config.fish" ]] || fail "must not write ~/.config/fish/config.fish, which fish does not read when XDG_CONFIG_HOME is set"
}

test_fish_path_already_in_xdg_config_is_not_added_again() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/usr/local/bin/fish
    SANDBOX_XDG_CONFIG_HOME="$work_dir/xdg-config"
    mkdir -p "$work_dir/xdg-config/fish"
    printf 'fish_add_path %s\n' "$work_dir/install" > "$work_dir/xdg-config/fish/config.fish"
    local output
    output="$(run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install")"
    assert_contains "$output" "already references $work_dir/install"
    assert_equals "$(grep -c fish_add_path "$work_dir/xdg-config/fish/config.fish")" "1"
    [[ ! -e "$work_dir/home/.config/fish/config.fish" ]] || fail "must not write ~/.config/fish/config.fish"
}

test_zsh_uses_zshrc() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/bin/zsh
    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$work_dir/home/.zshrc")" "export PATH='$work_dir/install':\"\$PATH\""
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not write .bashrc for zsh"
}

test_zsh_path_uses_zdotdir() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/bin/zsh
    local config_dir="$work_dir/zsh config" output
    run_in_sandbox "$work_dir" 'export ZDOTDIR="$2"; update_path "$1" true' \
        "$work_dir/install" "$config_dir" > /dev/null
    assert_contains "$(cat "$config_dir/.zshrc")" "export PATH='$work_dir/install':\"\$PATH\""
    [[ ! -e "$work_dir/home/.zshrc" ]] || fail "must not write HOME/.zshrc with ZDOTDIR set"

    output="$(run_in_sandbox "$work_dir" 'export ZDOTDIR="$2"; update_path "$1" true' \
        "$work_dir/install" "$config_dir" 2>&1)"
    assert_contains "$output" "already references"
    assert_equals "$(grep -c 'export PATH=' "$config_dir/.zshrc")" "1"
}

test_zsh_path_uses_home_when_zdotdir_unset() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/bin/zsh
    run_in_sandbox "$work_dir" 'unset ZDOTDIR; update_path "$1" true' "$work_dir/install" > /dev/null
    assert_contains "$(cat "$work_dir/home/.zshrc")" "export PATH='$work_dir/install':\"\$PATH\""
}

test_unsupported_shell_prints_manual_path_instruction() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SHELL=/bin/sh
    local output
    output="$(run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" 2>&1)"
    assert_contains "$output" "To use pvtr, add $work_dir/install to your PATH."
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not write .bashrc for unsupported shell"
    [[ ! -f "$work_dir/home/.zshrc" ]] || fail "must not write .zshrc for unsupported shell"
}

test_skips_path_update_when_already_on_path() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'PATH="$1:$PATH"; update_path "$1" true' "$work_dir/install" 2>&1)"
    assert_equals "$output" ""
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not edit shell config when already on PATH"
}

test_commented_out_path_line_is_not_treated_as_configured() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf '# export PATH="%s:$PATH"\n' "$work_dir/install" > "$work_dir/home/.bashrc"

    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_equals "$(grep -c "^export PATH" "$work_dir/home/.bashrc")" "1"
}

test_trailing_slash_in_path_is_recognized() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    run_in_sandbox "$work_dir" 'PATH="$1/:$PATH"; update_path "$1" true' "$work_dir/install" > /dev/null
    [[ ! -f "$work_dir/home/.bashrc" ]] || fail "must not modify shell config when PATH already contains dir with trailing slash"
}

test_substring_path_in_config_still_adds_path() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf 'export PATH="%s/sub:%s-old:$PATH"\n' "$work_dir/install" "$work_dir/install" > "$work_dir/home/.bashrc"

    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_equals "$(grep -c "^export PATH='$work_dir/install':" "$work_dir/home/.bashrc")" "1"
}

test_non_path_reference_in_config_still_adds_path() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf 'PVTR_BACKUP="%s"\n' "$work_dir/install" > "$work_dir/home/.bashrc"

    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_equals "$(grep -c "^export PATH='$work_dir/install':" "$work_dir/home/.bashrc")" "1"
}

test_inline_comment_in_config_still_adds_path() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf 'export FOO=1 # installed in %s\n' "$work_dir/install" > "$work_dir/home/.bashrc"

    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_equals "$(grep -c "^export PATH='$work_dir/install':" "$work_dir/home/.bashrc")" "1"
}

test_compound_line_unrelated_statement_still_adds_path() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/home"
    printf 'export PATH="/opt:$PATH"; alias x=%s\n' "$work_dir/install" > "$work_dir/home/.bashrc"
    printf 'if [ -d "%s" ]; then alias y="%s"; fi\n' "$work_dir/install" "$work_dir/install" >> "$work_dir/home/.bashrc"
    printf 'case ":$PATH:" in *:"%s":*) ;; *) alias z="%s" ;; esac\n' "$work_dir/install" "$work_dir/install" >> "$work_dir/home/.bashrc"

    run_in_sandbox "$work_dir" 'update_path "$1" true' "$work_dir/install" > /dev/null
    assert_equals "$(grep -c "^export PATH='$work_dir/install':" "$work_dir/home/.bashrc")" "1"
}

test_handwritten_path_forms_are_recognized() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local dir="$work_dir/install"
    local rc="$work_dir/rc"
    local line
    for line in \
        "path=($dir \$path)" \
        "PATH+=\":$dir\"" \
        "set -U fish_user_paths $dir" \
        "set PATH $dir \$PATH" \
        "export PATH=\"$dir/:\$PATH\"" \
        "if [ -d \"$dir\" ]; then export PATH=\"$dir:\$PATH\"; fi" \
        "{ PATH=\"$dir:\$PATH\"; }" \
        "declare -x PATH=\"$dir:\$PATH\"" \
        "typeset -U path=($dir \$path)" \
        "test -d \"$dir\"; and fish_add_path \"$dir\"" \
        "*) export PATH=\"$dir:\$PATH\" ;;" \
        "case \":\$PATH:\" in *:\"$dir\":*) ;; *) export PATH=\"$dir:\$PATH\" ;; esac"; do
        printf '%s\n' "$line" > "$rc"
        run_in_sandbox "$work_dir" 'config_references_dir "$1" "$2"' "$rc" "$dir" \
            || fail "expected config_references_dir to recognize: $line"
    done

    printf 'case ":$PATH:" in\n    *:%s:*) ;;\n    *) export PATH="%s:$PATH" ;;\nesac\n' "$dir" "$dir" > "$rc"
    run_in_sandbox "$work_dir" 'config_references_dir "$1" "$2"' "$rc" "$dir" \
        || fail "expected config_references_dir to recognize multi-line case guard"
}

test_backslash_in_install_dir_matches_written_line() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local dir="$work_dir/dir\\with\\slash"
    local rc="$work_dir/rc"
    printf 'export PATH="%s:$PATH"\n' "$dir" > "$rc"

    run_in_sandbox "$work_dir" 'config_references_dir "$1" "$2"' "$rc" "$dir" \
        || fail "expected config_references_dir to match literal backslash path via ENVIRON"
}

# --- missing HOME ------------------------------------------------------------

# `set -u` must not abort on the top-level default before -h is handled.
test_help_works_without_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SANDBOX_UNSET_HOME=1
    local output
    output="$(run_in_sandbox "$work_dir" 'main -h' 2>&1)" \
        || fail "expected -h to succeed with HOME unset" "$output"
    assert_contains "$output" "Usage: install.sh"
}

test_explicit_install_dir_works_without_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SANDBOX_UNSET_HOME=1
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1" -y; echo REACHED_END' "$work_dir/install" 2>&1)" \
        || fail "expected an explicit -p install to succeed with HOME unset" "$output"
    assert_contains "$output" "REACHED_END"
    [[ -f "$work_dir/install/pvtr" ]] || fail "expected pvtr to be installed without HOME"
    assert_contains "$output" "add $work_dir/install to your PATH"
    [[ ! -e "$work_dir/home/.bashrc" ]] || fail "must not write a shell config without HOME"
}

# The default is the only case that needs HOME, so refuse it clearly before
# downloading instead of installing into an arbitrary working directory.
test_missing_home_without_p_fails_clearly() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SANDBOX_UNSET_HOME=1
    local output
    output="$(cd "$work_dir" && run_in_sandbox "$work_dir" 'main -y' 2>&1)" \
        && fail "expected main to fail when HOME is unset and no -p is given"
    assert_contains "$output" "HOME is not set"
    assert_contains "$output" "-p"
    [[ ! -e "$MOCK_URL_LOG" ]] || fail "must not download when the default install dir is unavailable"
    [[ ! -e "$work_dir/.privateer" ]] || fail "must not create a working-directory install dir"
}

# --- argument handling -------------------------------------------------------

test_rejects_unexpected_arguments() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'main -y stray-argument' 2>&1)" \
        && fail "expected main to reject a stray positional argument"
    assert_contains "$output" "unexpected argument: stray-argument"
}

test_rejects_unknown_flag() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" 'main -Z' 2>&1)" \
        && fail "expected main to reject an unknown flag"
    assert_contains "$output" "Usage: install.sh"
}

# --- tab completion ----------------------------------------------------------

# Builds $dir/fixture.tar.gz with a pvtr binary and, when with_scripts is
# "yes", a completions/ directory like a release archive's. The binary answers
# `pvtr completion <shell>` with binary_reply, or fails when that is empty,
# to stand in for releases whose archives predate the scripts.
make_completion_archive() {
    local dir="$1" with_scripts="$2" binary_reply="${3:-}"
    local stage_dir="$dir/archive-stage"
    mkdir -p "$stage_dir"
    if [[ -n "$binary_reply" ]]; then
        printf '#!/bin/sh\n[ "$1" = completion ] && echo "%s $2" && exit 0\nexit 1\n' "$binary_reply" > "$stage_dir/pvtr"
    else
        printf '#!/bin/sh\nexit 1\n' > "$stage_dir/pvtr"
    fi
    chmod +x "$stage_dir/pvtr"
    if [[ "$with_scripts" == yes ]]; then
        mkdir -p "$stage_dir/completions"
        echo "# archive bash script" > "$stage_dir/completions/pvtr.bash"
        echo "# archive zsh script" > "$stage_dir/completions/_pvtr"
        echo "# archive fish script" > "$stage_dir/completions/pvtr.fish"
        echo "# archive powershell script" > "$stage_dir/completions/pvtr.ps1"
        tar -czf "$dir/fixture.tar.gz" -C "$stage_dir" pvtr completions
    else
        tar -czf "$dir/fixture.tar.gz" -C "$stage_dir" pvtr
    fi
    rm -rf "$stage_dir"
    MOCK_ARCHIVE_FILE="$dir/fixture.tar.gz"
    MOCK_USE_REAL_TAR=1
}

# Downloads the fixture archive, then installs completions, as main does with -c.
install_with_completions() {
    run_in_sandbox "$1" 'download_release "$1" Linux_x86_64 https://example.test/latest/download latest > /dev/null && install_completions "$1" "$tmp_dir"' \
        "$1/install" 2>&1
}

test_bash_completion_comes_from_the_archive() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/bin/bash
    local output
    output="$(install_with_completions "$work_dir")" || fail "expected the install to succeed" "$output"

    local target="$work_dir/home/.local/share/bash-completion/completions/pvtr"
    assert_equals "$(cat "$target")" "# archive bash script"
    assert_contains "$output" "Installed bash tab completion to $target"
    assert_contains "$output" "bash-completion package"
}

test_bash_completion_honours_xdg_data_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/bin/bash
    SANDBOX_XDG_DATA_HOME="$work_dir/xdg-data"
    install_with_completions "$work_dir" > /dev/null || fail "expected the install to succeed"
    assert_equals "$(cat "$work_dir/xdg-data/bash-completion/completions/pvtr")" "# archive bash script"
}

test_fish_completion_goes_where_fish_loads_it() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    install_with_completions "$work_dir" > /dev/null || fail "expected the install to succeed"
    assert_equals "$(cat "$work_dir/home/.config/fish/completions/pvtr.fish")" "# archive fish script"
}

test_fish_completion_honours_xdg_config_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    SANDBOX_XDG_CONFIG_HOME="$work_dir/xdg-config"
    install_with_completions "$work_dir" > /dev/null || fail "expected the install to succeed"
    assert_equals "$(cat "$work_dir/xdg-config/fish/completions/pvtr.fish")" "# archive fish script"
}

test_zsh_completion_explains_fpath_when_missing() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/bin/zsh
    local output
    output="$(install_with_completions "$work_dir")" || fail "expected the install to succeed" "$output"

    assert_equals "$(cat "$work_dir/home/.zfunc/_pvtr")" "# archive zsh script"
    assert_contains "$output" "before any existing compinit"
    assert_contains "$output" "fpath=(\"$work_dir/home/.zfunc\" \$fpath)"
    [[ ! -e "$work_dir/home/.zshrc" ]] || fail "the installer must not edit .zshrc"
}

test_zsh_completion_quiet_when_fpath_already_set() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/bin/zsh
    mkdir -p "$work_dir/home"
    printf 'fpath=(~/.zfunc $fpath)\nautoload -Uz compinit && compinit\n' > "$work_dir/home/.zshrc"
    local output
    output="$(install_with_completions "$work_dir")" || fail "expected the install to succeed" "$output"
    assert_not_contains "$output" "before any existing compinit"
}

test_completion_falls_back_to_the_installed_binary() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    # An archive from before completions/ existed: the binary makes the script.
    make_completion_archive "$work_dir" no "generated by pvtr completion"
    SHELL=/bin/bash
    install_with_completions "$work_dir" > /dev/null || fail "expected the install to succeed"
    assert_equals "$(cat "$work_dir/home/.local/share/bash-completion/completions/pvtr")" "generated by pvtr completion bash"
}

test_completion_failure_does_not_fail_the_install() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" no
    SHELL=/bin/bash
    local output
    output="$(install_with_completions "$work_dir")" || fail "a completion problem must not fail the install" "$output"

    assert_contains "$output" "has no bash completion script; skipped"
    [[ -x "$work_dir/install/pvtr" ]] || fail "pvtr itself must still be installed"
    local dir="$work_dir/home/.local/share/bash-completion/completions"
    [[ -z "$(ls -A "$dir" 2> /dev/null)" ]] || fail "expected no completion file or staged leftovers" "$(ls -A "$dir")"
}

test_completion_skips_unsupported_shell() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/bin/tcsh
    local output
    output="$(install_with_completions "$work_dir")" || fail "expected the install to succeed" "$output"
    assert_contains "$output" "supports bash, zsh and fish, not 'tcsh'"
    [[ ! -e "$work_dir/home/.local" && ! -e "$work_dir/home/.zfunc" ]] || fail "expected nothing written for an unsupported shell"
}

test_completion_skips_without_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SANDBOX_UNSET_HOME=1
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1" -y -c; echo REACHED_END' "$work_dir/install" 2>&1)" \
        || fail "expected the install to succeed with HOME unset" "$output"
    assert_contains "$output" "Tab completion: HOME is not set; skipped."
    assert_contains "$output" "REACHED_END"
}

test_completion_skips_root_in_another_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output
    output="$(run_in_sandbox "$work_dir" 'root_in_another_home() { return 0; }; main -p "$1" -c; echo REACHED_END' "$work_dir/install" 2>&1)" \
        || fail "expected the install to succeed" "$output"
    assert_contains "$output" "Tab completion: skipped, because root would own the files"
    assert_contains "$output" "REACHED_END"
    if [[ "$output" == *"Installed fish tab completion"* ]]; then
        fail "completion was installed into another user's home" "$output"
    fi
}

test_completion_write_failure_does_not_fail_the_install() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output step
    for step in cp chmod mv; do
        # Fail only for the completion script, not while installing the binary.
        output="$(run_in_sandbox "$work_dir" "$step() { [[ \"\$*\" == *completions* ]] && return 1; command $step \"\$@\"; }; "'main -p "$1" -c; echo REACHED_END' "$work_dir/install" 2>&1)" \
            || fail "a failing $step must not fail the install" "$output"
        assert_contains "$output" "Tab completion: cannot write"
        assert_contains "$output" "REACHED_END"
        if compgen -G "$work_dir/home/.config/fish/completions/pvtr.fish.*" > /dev/null; then
            fail "a failing $step left its staged file behind" "$output"
        fi
    done
}

test_completion_flag_reaches_main() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1" -c' "$work_dir/install" 2>&1)" \
        || fail "expected main -c to succeed" "$output"
    assert_contains "$output" "Installed fish tab completion"
    assert_contains "$output" "pvtr installation complete."
}

test_no_completion_without_the_flag() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' "$work_dir/install" 2>&1)" \
        || fail "expected main to succeed" "$output"
    assert_contains "$output" "re-run with -c"
    [[ ! -e "$work_dir/home/.config/fish/completions" ]] || fail "completions must only be installed with -c"
}

test_usage_lists_the_completion_flag() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    assert_contains "$(run_in_sandbox "$work_dir" 'usage')" "-c  Install tab completion"
}

# --- invocation modes --------------------------------------------------------

# The README installs via `bash -c "$(curl ...)"`, where BASH_SOURCE is unset.
test_runs_when_piped_to_bash() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(/bin/bash -c "$(cat "$INSTALL_SCRIPT")" -- -h < /dev/null)" \
        || fail "expected piped invocation to run main"
    assert_contains "$output" "Usage: install.sh"
}

test_source_does_not_install() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" ':' 2>&1)"
    assert_equals "$output" ""
}

test_detects_linux_arm64_from_aarch64
test_detects_universal_darwin_archive
test_rejects_unsupported_os
test_rejects_unsupported_arch
test_unsupported_platform_aborts_main
test_requires_a_checksum_tool
test_requires_curl
test_prerequisites_pass_on_a_normal_system
test_falls_back_to_shasum_when_sha256sum_missing
test_missing_tool_aborts_before_download
test_installs_when_checksum_matches
test_falls_back_to_legacy_archive_name
test_falls_back_to_legacy_checksums_name
test_latest_does_not_probe_legacy_checksums_name
test_fails_when_no_archive_found
test_fails_when_checksum_download_fails
test_fails_when_archive_missing_from_checksums
test_fails_when_checksum_mismatches
test_leaves_no_binary_when_extraction_fails
test_extracts_real_archive_successfully
test_checksum_mismatch_preserves_existing_installed_binary
test_removes_staged_file_on_success
test_defaults_to_latest_release
test_pins_requested_version
test_normalizes_version_without_v_prefix
test_version_flag_reaches_the_download_url
test_version_env_var_is_honoured
test_version_flag_beats_env_var
test_rejects_empty_version
test_fails_before_downloading_when_dir_not_writable
test_relative_install_dir_is_made_absolute
test_install_dir_is_normalized
test_rejects_empty_install_dir
test_fails_before_downloading_when_target_is_a_file
test_fails_before_downloading_when_parent_is_a_file
test_path_is_not_modified_without_consent
test_path_is_modified_with_consent
test_path_line_escapes_shell_metacharacters
test_fish_quote_escapes_quote_and_backslash
test_update_path_twice_appends_once_with_quoted_dir
test_fish_update_path_twice_appends_once_with_backslash_dir
test_prompt_accepts_yes
test_prompt_declines_on_no
test_prompt_declines_on_empty_enter
test_eof_at_prompt_declines_without_aborting
test_bash_on_macos_uses_bash_profile
test_bash_on_linux_uses_bashrc
test_fish_gets_native_path_syntax
test_fish_path_honours_xdg_config_home
test_fish_path_already_in_xdg_config_is_not_added_again
test_zsh_uses_zshrc
test_zsh_path_uses_zdotdir
test_zsh_path_uses_home_when_zdotdir_unset
test_unsupported_shell_prints_manual_path_instruction
test_skips_path_update_when_already_on_path
test_commented_out_path_line_is_not_treated_as_configured
test_trailing_slash_in_path_is_recognized
test_substring_path_in_config_still_adds_path
test_non_path_reference_in_config_still_adds_path
test_inline_comment_in_config_still_adds_path
test_compound_line_unrelated_statement_still_adds_path
test_handwritten_path_forms_are_recognized
test_backslash_in_install_dir_matches_written_line
test_help_works_without_home
test_explicit_install_dir_works_without_home
test_missing_home_without_p_fails_clearly
test_rejects_unexpected_arguments
test_rejects_unknown_flag
test_bash_completion_comes_from_the_archive
test_bash_completion_honours_xdg_data_home
test_fish_completion_goes_where_fish_loads_it
test_fish_completion_honours_xdg_config_home
test_zsh_completion_explains_fpath_when_missing
test_zsh_completion_quiet_when_fpath_already_set
test_completion_falls_back_to_the_installed_binary
test_completion_failure_does_not_fail_the_install
test_completion_skips_unsupported_shell
test_completion_skips_without_home
# A root-owned HOME (such as /tmp) with id -u mocked to 0 makes the real
# root_in_another_home true without stubbing it, so the guard itself is tested.
test_install_refuses_root_install_into_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SANDBOX_HOME=/tmp
    MOCK_ID_U=0
    local target="/tmp/pvtr-refuse-$$"
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' "$target" 2>&1)" \
        && fail "expected the install to refuse a root-owned path in HOME" "$output"
    assert_contains "$output" "Refusing to install into"
    if [[ -e "$target" ]]; then
        fail "install created a directory in another user's home" "$output"
    fi
}

test_install_refuses_home_itself_as_install_dir() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SANDBOX_HOME=/tmp
    MOCK_ID_U=0
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' /tmp 2>&1)" \
        && fail "expected -p HOME to be refused as root" "$output"
    assert_contains "$output" "Refusing to install into"
}

test_root_install_outside_home_still_works() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    SANDBOX_HOME=/usr
    MOCK_ID_U=0
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"; echo REACHED_END' "$work_dir/opt/bin" 2>&1)" \
        || fail "expected a root install outside HOME to succeed" "$output"
    assert_contains "$output" "REACHED_END"
}

# HOME unset used to abort here, because root_in_another_home expanded a bare
# $HOME under set -u before inside_home could short-circuit.
test_explicit_install_dir_works_without_home_under_the_guard() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    # id -u is mocked to 0: root_in_another_home only reaches the bare $HOME
    # expansion when the first half of its condition is true.
    SANDBOX_UNSET_HOME=1
    MOCK_ID_U=0
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"; echo REACHED_END' "$work_dir/install" 2>&1)" \
        || fail "expected an install with HOME unset and -p to succeed" "$output"
    assert_contains "$output" "REACHED_END"
    if [[ "$output" == *"unbound variable"* ]]; then
        fail "HOME unset aborted the install" "$output"
    fi
}

test_inside_home_normalizes_a_trailing_slash() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(HOME=/home/u/ bash -c 'source "$1"; for d in /home/u/.privateer/bin /home/u /home/other; do if inside_home "$d"; then echo "in $d"; else echo "out $d"; fi; done' _ "$INSTALL_SCRIPT" 2>&1)" \
        || fail "inside_home failed with a trailing slash in HOME" "$output"
    assert_contains "$output" "in /home/u/.privateer/bin"
    assert_contains "$output" "in /home/u"
    assert_contains "$output" "out /home/other"
}

test_inside_home_without_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(env -u HOME bash -c 'source "$1"; set -u; if inside_home /tmp/x; then echo IN; else echo OUT; fi' _ "$INSTALL_SCRIPT" 2>&1)" \
        || fail "inside_home aborted with HOME unset" "$output"
    assert_contains "$output" "OUT"
}

test_completion_skips_root_in_another_home() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output
    output="$(run_in_sandbox "$work_dir" 'root_in_another_home() { return 0; }; main -p "$1" -c; echo REACHED_END' "$work_dir/install" 2>&1)" \
        || fail "expected the install to succeed" "$output"
    assert_contains "$output" "Tab completion: skipped, because root would own the files"
    assert_contains "$output" "REACHED_END"
    if [[ "$output" == *"Installed fish tab completion"* ]]; then
        fail "completion was installed into another user's home" "$output"
    fi
}

test_completion_write_failure_does_not_fail_the_install() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output step
    for step in cp chmod mv; do
        # Fail only for the completion script, not while installing the binary.
        output="$(run_in_sandbox "$work_dir" "$step() { [[ \"\$*\" == *completions* ]] && return 1; command $step \"\$@\"; }; "'main -p "$1" -c; echo REACHED_END' "$work_dir/install" 2>&1)" \
            || fail "a failing $step must not fail the install" "$output"
        assert_contains "$output" "Tab completion: cannot write"
        assert_contains "$output" "REACHED_END"
        if compgen -G "$work_dir/home/.config/fish/completions/pvtr.fish.*" > /dev/null; then
            fail "a failing $step left its staged file behind" "$output"
        fi
    done
}

test_completion_flag_reaches_main() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1" -c' "$work_dir/install" 2>&1)" \
        || fail "expected main -c to succeed" "$output"
    assert_contains "$output" "Installed fish tab completion"
    assert_contains "$output" "pvtr installation complete."
}

test_no_completion_without_the_flag() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    make_completion_archive "$work_dir" yes
    SHELL=/usr/bin/fish
    local output
    output="$(run_in_sandbox "$work_dir" 'main -p "$1"' "$work_dir/install" 2>&1)" \
        || fail "expected main to succeed" "$output"
    assert_contains "$output" "re-run with -c"
    [[ ! -e "$work_dir/home/.config/fish/completions" ]] || fail "completions must only be installed with -c"
}

test_usage_lists_the_completion_flag() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    assert_contains "$(run_in_sandbox "$work_dir" 'usage')" "-c  Install tab completion"
}

# --- invocation modes --------------------------------------------------------

# The README installs via `bash -c "$(curl ...)"`, where BASH_SOURCE is unset.
test_runs_when_piped_to_bash() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(/bin/bash -c "$(cat "$INSTALL_SCRIPT")" -- -h < /dev/null)" \
        || fail "expected piped invocation to run main"
    assert_contains "$output" "Usage: install.sh"
}

test_source_does_not_install() {
    local work_dir; setup
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_in_sandbox "$work_dir" ':' 2>&1)"
    assert_equals "$output" ""
}

test_detects_linux_arm64_from_aarch64
test_detects_universal_darwin_archive
test_rejects_unsupported_os
test_rejects_unsupported_arch
test_unsupported_platform_aborts_main
test_requires_a_checksum_tool
test_requires_curl
test_prerequisites_pass_on_a_normal_system
test_falls_back_to_shasum_when_sha256sum_missing
test_missing_tool_aborts_before_download
test_installs_when_checksum_matches
test_falls_back_to_legacy_archive_name
test_falls_back_to_legacy_checksums_name
test_latest_does_not_probe_legacy_checksums_name
test_fails_when_no_archive_found
test_fails_when_checksum_download_fails
test_fails_when_archive_missing_from_checksums
test_fails_when_checksum_mismatches
test_leaves_no_binary_when_extraction_fails
test_extracts_real_archive_successfully
test_checksum_mismatch_preserves_existing_installed_binary
test_removes_staged_file_on_success
test_defaults_to_latest_release
test_pins_requested_version
test_normalizes_version_without_v_prefix
test_version_flag_reaches_the_download_url
test_version_env_var_is_honoured
test_version_flag_beats_env_var
test_rejects_empty_version
test_fails_before_downloading_when_dir_not_writable
test_relative_install_dir_is_made_absolute
test_install_dir_is_normalized
test_rejects_empty_install_dir
test_fails_before_downloading_when_target_is_a_file
test_fails_before_downloading_when_parent_is_a_file
test_path_is_not_modified_without_consent
test_path_is_modified_with_consent
test_path_line_escapes_shell_metacharacters
test_fish_quote_escapes_quote_and_backslash
test_update_path_twice_appends_once_with_quoted_dir
test_fish_update_path_twice_appends_once_with_backslash_dir
test_prompt_accepts_yes
test_prompt_declines_on_no
test_prompt_declines_on_empty_enter
test_eof_at_prompt_declines_without_aborting
test_bash_on_macos_uses_bash_profile
test_bash_on_linux_uses_bashrc
test_fish_gets_native_path_syntax
test_fish_path_honours_xdg_config_home
test_fish_path_already_in_xdg_config_is_not_added_again
test_zsh_uses_zshrc
test_zsh_path_uses_zdotdir
test_zsh_path_uses_home_when_zdotdir_unset
test_unsupported_shell_prints_manual_path_instruction
test_skips_path_update_when_already_on_path
test_commented_out_path_line_is_not_treated_as_configured
test_trailing_slash_in_path_is_recognized
test_substring_path_in_config_still_adds_path
test_non_path_reference_in_config_still_adds_path
test_inline_comment_in_config_still_adds_path
test_compound_line_unrelated_statement_still_adds_path
test_handwritten_path_forms_are_recognized
test_backslash_in_install_dir_matches_written_line
test_help_works_without_home
test_explicit_install_dir_works_without_home
test_missing_home_without_p_fails_clearly
test_rejects_unexpected_arguments
test_rejects_unknown_flag
test_bash_completion_comes_from_the_archive
test_bash_completion_honours_xdg_data_home
test_fish_completion_goes_where_fish_loads_it
test_fish_completion_honours_xdg_config_home
test_zsh_completion_explains_fpath_when_missing
test_zsh_completion_quiet_when_fpath_already_set
test_completion_falls_back_to_the_installed_binary
test_completion_failure_does_not_fail_the_install
test_completion_skips_unsupported_shell
test_completion_skips_without_home
test_install_refuses_root_install_into_home
test_install_refuses_home_itself_as_install_dir
test_root_install_outside_home_still_works
test_explicit_install_dir_works_without_home_under_the_guard
test_inside_home_normalizes_a_trailing_slash
test_inside_home_without_home
test_completion_skips_root_in_another_home
test_completion_write_failure_does_not_fail_the_install
test_completion_flag_reaches_main
test_no_completion_without_the_flag
test_usage_lists_the_completion_flag
test_runs_when_piped_to_bash
test_source_does_not_install
test_attestation_flag_verifies_and_installs
test_attestation_flag_fails_when_gh_verify_fails
test_attestation_flag_requires_gh
test_attestation_flag_requires_gh_auth
test_attestation_flag_rejects_older_version
test_attestation_flag_fails_on_empty_source_digest
test_default_does_not_run_gh_attestation

echo "All install.sh tests passed."
