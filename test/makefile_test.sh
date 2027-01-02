#!/usr/bin/env bash

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
MAKEFILE_PATH="${MAKEFILE_PATH:-$REPO_ROOT/Makefile}"

if [[ -n "${MAKE_BIN:-}" ]]; then
    MAKE_CMD="$MAKE_BIN"
elif command -v make >/dev/null 2>&1; then
    MAKE_CMD="make"
elif command -v mingw32-make >/dev/null 2>&1; then
    MAKE_CMD="mingw32-make"
else
    echo "ERROR: neither make nor mingw32-make is available" >&2
    exit 1
fi

fail() {
    echo "FAIL: ${FUNCNAME[1]}: $1" >&2
    [[ $# -gt 1 ]] && echo "$2" >&2
    exit 1
}

assert_contains() {
    [[ "$1" == *"$2"* ]] || fail "expected log to contain: $2" "$1"
}

assert_not_contains() {
    [[ "$1" != *"$2"* ]] || fail "expected log NOT to contain: $2" "$1"
}

# Returns the 1-based line number of the first line matching $2 in $1.
line_of() {
    local text="$1" pattern="$2"
    local num
    num="$(printf '%s\n' "$text" | grep -n -m1 -F "$pattern" | cut -d: -f1 || true)"
    [[ -n "$num" ]] || fail "pattern not found in event log: $pattern" "$text"
    printf '%s\n' "$num"
}

assert_before() {
    local text="$1" first="$2" second="$3"
    local n1 n2
    n1="$(line_of "$text" "$first")"
    n2="$(line_of "$text" "$second")"
    (( n1 < n2 )) || fail "expected '$first' (line $n1) before '$second' (line $n2)" "$text"
}

setup_workspace() {
    local work_dir
    work_dir="$(mktemp -d)"
    mkdir -p "$work_dir/mock-bin" "$work_dir/repo/test"

    cp "$MAKEFILE_PATH" "$work_dir/repo/Makefile"

    # Stub script tests so `make test` exercises the Makefile graph without
    # running the full installer/formula suites or recursing into this file.
    cat <<'EOF' > "$work_dir/repo/test/install_test.sh"
#!/usr/bin/env bash
exit 0
EOF
    cat <<'EOF' > "$work_dir/repo/test/update_formula_test.sh"
#!/usr/bin/env bash
exit 0
EOF
    cat <<'EOF' > "$work_dir/repo/test/integration_token_test.sh"
#!/usr/bin/env bash
exit 0
EOF
    cat <<'EOF' > "$work_dir/repo/test/makefile_test.sh"
#!/usr/bin/env bash
exit 0
EOF
    cat <<'EOF' > "$work_dir/repo/test/coverage.sh"
#!/usr/bin/env bash
exit 0
EOF
    chmod +x "$work_dir/repo/test/"*.sh

    # Stub git/powershell helpers if absent so Makefile $(shell ...) probes stay quiet.
    cat <<'EOF' > "$work_dir/mock-bin/go"
#!/usr/bin/env bash
set -euo pipefail

log_event() {
    printf '%s\n' "$1" >> "$MOCK_EVENT_LOG"
}

cmd="${1:-}"
sub="${2:-}"

case "$cmd" in
    mod)
        if [[ "$sub" == "tidy" ]]; then
            log_event "START tidy"
            sleep "${MOCK_TIDY_SLEEP:-0.15}"
            if [[ "${MOCK_FAIL_TIDY:-0}" == "1" ]]; then
                log_event "FAIL tidy"
                exit 1
            fi
            log_event "END tidy"
            exit 0
        fi
        ;;
    vet)
        log_event "START vet"
        sleep "${MOCK_VET_SLEEP:-0.05}"
        log_event "END vet"
        exit 0
        ;;
    test)
        if [[ "$*" == *"-coverprofile"* ]]; then
            log_event "START cov"
            : > coverage.out
            log_event "END cov"
            exit 0
        fi
        log_event "START test"
        sleep "${MOCK_TEST_SLEEP:-0.15}"
        if [[ "${MOCK_FAIL_TEST:-0}" == "1" ]]; then
            log_event "FAIL test"
            exit 1
        fi
        log_event "END test"
        exit 0
        ;;
    tool)
        if [[ "$sub" == "cover" ]]; then
            echo "total: (statements) 85.0%"
            exit 0
        fi
        ;;
    build)
        out=""
        shift
        while (($#)); do
            case "$1" in
                -o) out="$2"; shift 2 ;;
                *) shift ;;
            esac
        done
        log_event "START build:${out}"
        if [[ -n "${MOCK_BARRIER_DIR:-}" ]]; then
            mkdir -p "$MOCK_BARRIER_DIR/${out}"
            # Wait up to 2s for at least 2 distinct platform builds to overlap,
            # proving independent release targets are not serialized.
            deadline=$((SECONDS + 2))
            while (( $(find "$MOCK_BARRIER_DIR" -mindepth 1 -maxdepth 1 -type d | wc -l) < 2 )); do
                if (( SECONDS >= deadline )); then
                    break
                fi
                sleep 0.02
            done
        fi
        : > "${out:-pvtr}"
        log_event "END build:${out}"
        exit 0
        ;;
esac

exit 0
EOF
    chmod +x "$work_dir/mock-bin/go"
    if [[ "${OS:-}" == "Windows_NT" ]] && command -v cygpath >/dev/null 2>&1; then
        local win_go
        win_go="$(cygpath -w "$work_dir/mock-bin/go")"
        printf '@echo off\r\nbash "%s" %%*\r\n' "$win_go" > "$work_dir/mock-bin/go.cmd"
    fi

    printf '%s\n' "$work_dir"
}

run_make() {
    local work_dir="$1"
    shift
    (
        cd "$work_dir/repo"
        export PATH="$work_dir/mock-bin:$PATH"
        export MOCK_EVENT_LOG="$work_dir/events.log"
        export PVTR_IN_MAKEFILE_TEST=1
        "$MAKE_CMD" "$@"
    )
}

test_parallel_build_orders_tidy_test_binary() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    local output
    output="$(run_make "$work_dir" -j3 build 2>&1)" \
        || fail "expected make -j3 build to succeed" "$output"
    local log
    log="$(cat "$work_dir/events.log")"
    assert_before "$log" "END tidy" "START vet"
    assert_before "$log" "END tidy" "START test"
    assert_before "$log" "END test" "START build:"
}

test_parallel_build_stops_on_failing_test() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    local status=0
    MOCK_FAIL_TEST=1 run_make "$work_dir" -j3 build >/dev/null 2>&1 || status=$?
    [[ "$status" -ne 0 ]] || fail "expected make -j3 build to fail when tests fail"

    local log
    log="$(cat "$work_dir/events.log")"
    assert_contains "$log" "FAIL test"
    assert_not_contains "$log" "START build:"
    [[ ! -e "$work_dir/repo/pvtr" && ! -e "$work_dir/repo/pvtr.exe" ]] \
        || fail "must not produce a binary after test failure"
}

test_parallel_build_stops_on_failing_tidy() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    local status=0
    MOCK_FAIL_TIDY=1 run_make "$work_dir" -j3 build >/dev/null 2>&1 || status=$?
    [[ "$status" -ne 0 ]] || fail "expected make -j3 build to fail when tidy fails"

    local log
    log="$(cat "$work_dir/events.log")"
    assert_contains "$log" "FAIL tidy"
    assert_not_contains "$log" "START vet"
    assert_not_contains "$log" "START test"
    assert_not_contains "$log" "START build:"
}

test_standalone_binary_skips_tidy_and_test() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    run_make "$work_dir" -j3 binary >/dev/null 2>&1 \
        || fail "expected standalone make binary to succeed"
    local log
    log="$(cat "$work_dir/events.log")"
    assert_contains "$log" "START build:"
    assert_not_contains "$log" "START tidy"
    assert_not_contains "$log" "START vet"
    assert_not_contains "$log" "START test"
}

test_parallel_testcov_orders_test_before_coverage() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    run_make "$work_dir" -j3 testcov >/dev/null 2>&1 \
        || fail "expected make -j3 testcov to succeed"
    local log
    log="$(cat "$work_dir/events.log")"
    assert_before "$log" "END test" "START cov"
}

test_parallel_release_orders_validation_and_allows_concurrent_platforms() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    mkdir -p "$work_dir/barrier"
    MOCK_BARRIER_DIR="$work_dir/barrier" run_make "$work_dir" -j3 release >/dev/null 2>&1 \
        || fail "expected make -j3 release to succeed"

    local log
    log="$(cat "$work_dir/events.log")"
    assert_before "$log" "END tidy" "START test"
    assert_before "$log" "END test" "START build:"

    # If platform builds overlapped at the barrier, at least one second
    # START build: appears before the first END build:.
    local first_end second_start
    first_end="$(line_of "$log" "END build:")"
    second_start="$(printf '%s\n' "$log" | grep -n "START build:" | sed -n '2p' | cut -d: -f1 || true)"
    [[ -n "$second_start" ]] || fail "expected multiple platform builds in release" "$log"
    (( second_start < first_end )) \
        || fail "expected independent release platform builds to run concurrently (second START at $second_start, first END at $first_end)" "$log"
}

test_serial_build_orders_tidy_test_binary() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    run_make "$work_dir" build >/dev/null 2>&1 \
        || fail "expected serial make build to succeed"
    local log
    log="$(cat "$work_dir/events.log")"
    assert_before "$log" "END tidy" "START test"
    assert_before "$log" "END test" "START build:"
}

test_inherited_makeflags_parallel_build() {
    local work_dir; work_dir="$(setup_workspace)"
    trap 'rm -rf "$work_dir"' RETURN

    local status=0
    MAKEFLAGS="-j3" MOCK_FAIL_TEST=1 run_make "$work_dir" build >/dev/null 2>&1 || status=$?
    [[ "$status" -ne 0 ]] || fail "expected inherited MAKEFLAGS=-j3 build to fail when tests fail"

    local log
    log="$(cat "$work_dir/events.log")"
    assert_contains "$log" "FAIL test"
    assert_not_contains "$log" "START build:"
    [[ ! -e "$work_dir/repo/pvtr" && ! -e "$work_dir/repo/pvtr.exe" ]] \
        || fail "must not produce a binary after test failure under MAKEFLAGS=-j3"
}

test_parallel_build_orders_tidy_test_binary
test_parallel_build_stops_on_failing_test
test_parallel_build_stops_on_failing_tidy
test_standalone_binary_skips_tidy_and_test
test_parallel_testcov_orders_test_before_coverage
test_parallel_release_orders_validation_and_allows_concurrent_platforms
test_serial_build_orders_tidy_test_binary
test_inherited_makeflags_parallel_build

echo "All Makefile scheduling tests passed."
