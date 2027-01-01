#!/usr/bin/env bash

set -euo pipefail

REPO="privateerproj/pvtr"
# HOME can be unset in minimal containers, cron jobs and some CI runners.
# Expanding it here would abort under `set -u` before -h or an explicit -p is
# handled, so use it only when it is set and refuse the default in main
# otherwise rather than dropping a binary into an arbitrary working directory.
if [[ -n "${HOME:-}" ]]; then
    DEFAULT_INSTALL_DIR="$HOME/.privateer/bin"
else
    DEFAULT_INSTALL_DIR='$HOME/.privateer/bin'
fi
DEFAULT_VERSION="latest"

# Set by detect_platform. A global rather than a stdout value because `fail`
# calls `exit`, which only unwinds the subshell inside a `$(...)` and would
# leave the caller running with an empty platform.
PLATFORM=""

usage() {
    cat <<EOF
Usage: install.sh [-p install_dir] [-v version] [-a] [-y] [-c] [-h]

  -p  Install directory (default: $DEFAULT_INSTALL_DIR)
  -v  Release to install, e.g. v0.22.0 (default: $DEFAULT_VERSION)
  -a  Verify release build provenance attestation with gh
  -y  Add the install directory to PATH in your shell config without prompting
  -c  Install tab completion for your shell (bash, zsh or fish)
  -h  Show this help

Environment:
  PVTR_VERSION  Same as -v. The flag wins if both are set.
EOF
}

fail() {
    echo "ERROR: $*" >&2
    exit 1
}

# Overridden by the test suite to exercise the prompt without a pty.
is_interactive() {
    [[ -t 0 && -t 1 ]]
}

# Absolute path with redundant '.' and '/' segments collapsed, so the PATH line
# printed to the user is clean. `realpath` is absent from a stock macOS, so this
# stays in shell. '..' is deliberately left in place: resolving it lexically
# would give the wrong answer under a symlinked parent, and a PATH entry
# containing '..' still works.
abspath() {
    local path="$1" part result=""
    local -a parts=()

    [[ -n "$path" ]] || fail "Install directory path must not be empty."
    [[ "$path" == /* ]] || path="$PWD/$path"

    local IFS='/'
    read -r -a parts <<< "$path"
    for part in "${parts[@]}"; do
        [[ -z "$part" || "$part" == "." ]] && continue
        result="$result/$part"
    done

    printf '%s\n' "${result:-/}"
}

detect_platform() {
    local os arch
    os="$(uname -s)"
    arch="$(uname -m)"

    case "$os" in
        Darwin)
            # Darwin archives are universal binaries, so the arch is irrelevant.
            PLATFORM="Darwin_all"
            return
            ;;
        Linux) ;;
        *)
            fail "Unsupported OS: $os. Download a release directly from https://github.com/${REPO}/releases"
            ;;
    esac

    case "$arch" in
        x86_64 | amd64) arch="x86_64" ;;
        aarch64 | arm64) arch="arm64" ;;
        i386 | i686) arch="i386" ;;
        *)
            fail "Unsupported architecture: $arch. Download a release directly from https://github.com/${REPO}/releases"
            ;;
    esac

    PLATFORM="Linux_${arch}"
}

validate_version() {
    local version="$1"

    [[ -n "$version" ]] || fail "Version must not be empty."

    if [[ "$version" == "latest" ]]; then
        return 0
    fi

    # Match .github/scripts/update-formula.sh (allowing an optional leading 'v').
    # Semver build metadata (+...) is deliberately excluded.
    if [[ ! "$version" =~ ^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
        fail "Invalid version format (expected 'latest' or [v]X.Y.Z[-prerelease]): $version"
    fi
}

release_base_url() {
    local version="$1"

    validate_version "$version"

    if [[ "$version" == "latest" ]]; then
        printf '%s\n' "https://github.com/${REPO}/releases/latest/download"
        return
    fi

    [[ "$version" == v* ]] || version="v$version"
    printf '%s\n' "https://github.com/${REPO}/releases/download/${version}"
}

# Checked by ensure_prerequisites, so this never has to report a missing tool.
# Reporting one here would be swallowed anyway: the caller runs it in a command
# substitution, where `fail` would exit only the subshell and leave an empty
# digest that reads as a checksum mismatch.
sha256() {
    if command -v sha256sum > /dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    else
        shasum -a 256 "$1" | awk '{print $1}'
    fi
}

# Fail before downloading rather than part-way through.
ensure_prerequisites() {
    local verify_attestation="${1:-false}"
    local tool
    for tool in curl tar awk; do
        command -v "$tool" > /dev/null 2>&1 || fail "$tool is required but was not found."
    done

    command -v sha256sum > /dev/null 2>&1 || command -v shasum > /dev/null 2>&1 \
        || fail "Neither sha256sum nor shasum is available; cannot verify the download."

    if [[ "$verify_attestation" == true ]]; then
        command -v gh > /dev/null 2>&1 \
            || fail "gh is required for attestation verification (-a) but was not found."
        gh auth status > /dev/null 2>&1 \
            || fail "gh is not authenticated; run 'gh auth login' before using -a."
    fi
}

check_attestation_version() {
    validate_version "$1"
    local version="${1#v}"
    local major minor patch

    IFS='.' read -r major minor patch <<< "${version%%-*}"
    if [[ "$major" =~ ^[0-9]+$ && "$minor" =~ ^[0-9]+$ && "$patch" =~ ^[0-9]+$ ]]; then
        if (( major == 0 && (minor < 23 || (minor == 23 && patch < 2)) )); then
            fail "Attestation verification (-a) is only supported for v0.23.2 and later; got v${version}."
        fi
    fi
}

resolve_release_tag() {
    local version="$1"
    validate_version "$version"
    if [[ "$version" == "latest" ]]; then
        gh api "repos/${REPO}/releases/latest" --jq '.tag_name' \
            || fail "Failed to resolve latest release tag for ${REPO}."
    else
        [[ "$version" == v* ]] && printf '%s\n' "$version" || printf 'v%s\n' "$version"
    fi
}

resolve_tag_commit() {
    local tag="$1"
    validate_version "$tag"
    gh api "repos/${REPO}/commits/${tag}" --jq '.sha' \
        || fail "Failed to resolve commit SHA for tag ${tag}."
}

# Fail before downloading rather than after, so `-p /usr/local/bin` (which needs
# root on most systems) reports something actionable.
ensure_writable_dir() {
    local dir="$1" ancestor="$1"

    # Root writing into another user's home leaves a directory that user cannot
    # update or remove without sudo again, so refuse it before the download, the
    # way tab completion and the PATH line already do. inside_home runs first:
    # it is the check that tolerates HOME being unset, and root_in_another_home
    # would expand a bare $HOME under set -u and abort a -p install.
    if inside_home "$dir" && root_in_another_home; then
        fail "Refusing to install into $dir: root would own it in $HOME. Re-run without sudo, or pass -p to install into a directory root should own."
    fi

    if [[ -d "$dir" ]]; then
        [[ -w "$dir" ]] || fail "$dir is not writable. Re-run with sudo, or choose another directory with -p."
        return
    fi

    if [[ -e "$dir" || -L "$dir" ]]; then
        fail "$dir exists and is not a directory. Choose another directory with -p."
    fi

    while [[ ! -d "$ancestor" ]]; do
        if [[ -e "$ancestor" || -L "$ancestor" ]]; then
            fail "Cannot create $dir: $ancestor exists and is not a directory."
        fi
        ancestor="$(dirname "$ancestor")"
    done

    [[ -w "$ancestor" ]] || fail "Cannot create $dir: $ancestor is not writable. Re-run with sudo, or choose another directory with -p."
}

cleanup() {
    [[ -n "${tmp_dir:-}" ]] && rm -rf "$tmp_dir"
    [[ -n "${staged_binary:-}" ]] && rm -f "$staged_binary"
    return 0
}

# Downloads the first candidate asset name that exists and echoes that name.
# Asset names have changed across releases, so a pinned older version needs the
# name that release actually used. The probe is deliberately quiet (-s, no -S):
# a miss is expected and the caller reports the aggregate failure.
fetch_first_asset() {
    local base_url="$1" dest="$2"
    shift 2

    local name
    for name in "$@"; do
        if curl -fsL --retry 3 --retry-delay 1 -o "$dest" "$base_url/$name"; then
            printf '%s\n' "$name"
            return 0
        fi
    done
    return 1
}

download_release() {
    local install_dir="$1" platform="$2" base_url="$3" version="$4" verify_attestation="${5:-false}" source_digest="${6:-}"
    local archive checksums expected actual
    local -a checksum_names=("checksums.txt")

    # Not local: the EXIT trap runs after this function returns.
    tmp_dir="$(mktemp -d)"
    staged_binary=""
    trap cleanup EXIT

    # v0.22.0 and earlier published archives as privateer_* rather than pvtr_*.
    archive="$(fetch_first_asset "$base_url" "$tmp_dir/archive.tar.gz" \
        "pvtr_${platform}.tar.gz" "privateer_${platform}.tar.gz")" \
        || fail "Failed to download a release archive for ${platform} from $base_url"
    echo "Downloaded $archive"

    # v0.21.0 and earlier named the checksums file privateer_<version>_checksums.txt.
    # Only worth probing for a pinned version; "latest" is always v0.22.0 or newer.
    if [[ "$version" != "latest" ]]; then
        checksum_names+=("privateer_${version#v}_checksums.txt")
    fi

    checksums="$(fetch_first_asset "$base_url" "$tmp_dir/checksums.txt" "${checksum_names[@]}")" \
        || fail "Failed to download a checksums file from $base_url; refusing to install an unverified binary."

    if [[ "$verify_attestation" == true ]]; then
        [[ "$source_digest" =~ ^[0-9a-fA-F]{40}$ ]] \
            || fail "Invalid or empty source digest '${source_digest}'; refusing to install."
        gh attestation verify "$tmp_dir/checksums.txt" --repo "$REPO" \
            --signer-workflow github-community-projects/ospo-reusable-workflows/.github/workflows/release.yaml \
            --source-digest "$source_digest" \
            || fail "Attestation verification failed for $checksums; refusing to install."
        echo "Attestation verified."
    fi

    echo "Verifying against $checksums"

    expected="$(awk -v name="$archive" '$2 == name { print $1 }' "$tmp_dir/checksums.txt")"
    [[ -n "$expected" ]] || fail "No entry for $archive in $checksums; refusing to install an unverified binary."

    actual="$(sha256 "$tmp_dir/archive.tar.gz")"
    [[ "$actual" == "$expected" ]] || fail "Checksum mismatch for $archive.
  Expected: $expected
  Actual:   $actual
The download is corrupt or has been altered in transit."
    echo "Checksum verified."

    tar -xzf "$tmp_dir/archive.tar.gz" -C "$tmp_dir" pvtr \
        || fail "Archive $archive does not contain a pvtr binary."

    # Stage inside the install dir, then rename. A rename within one filesystem
    # is atomic, so an interrupted install cannot leave a truncated pvtr behind,
    # and an in-use or code-signed binary is replaced rather than overwritten.
    mkdir -p "$install_dir" || fail "Failed to create $install_dir"
    staged_binary="$(mktemp "$install_dir/.pvtr.download.XXXXXX")"
    cp "$tmp_dir/pvtr" "$staged_binary"
    chmod 755 "$staged_binary"
    mv -f "$staged_binary" "$install_dir/pvtr"
    staged_binary=""

    echo "Installed $install_dir/pvtr"

    # Newer archives ship completion scripts under completions/. Older ones do
    # not, and install_completions then asks the installed binary instead, so
    # a missing directory is not an error.
    tar -xzf "$tmp_dir/archive.tar.gz" -C "$tmp_dir" completions > /dev/null 2>&1 || true
}

# Sets COMPLETION_SCRIPT (the file name in the archive's completions/) and
# COMPLETION_TARGET (where the shell loads it from) for a shell name, or
# returns 1 for a shell -c does not support. Each target is a directory the
# shell already searches, except zsh's, which has to be on fpath.
COMPLETION_SCRIPT=""
COMPLETION_TARGET=""
completion_paths() {
    case "$1" in
        bash)
            # bash-completion 2 loads user completions from here on demand.
            COMPLETION_SCRIPT="pvtr.bash"
            COMPLETION_TARGET="${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions/pvtr"
            ;;
        zsh)
            COMPLETION_SCRIPT="_pvtr"
            COMPLETION_TARGET="${ZDOTDIR:-$HOME}/.zfunc/_pvtr"
            ;;
        fish)
            COMPLETION_SCRIPT="pvtr.fish"
            COMPLETION_TARGET="${XDG_CONFIG_HOME:-$HOME/.config}/fish/completions/pvtr.fish"
            ;;
        *) return 1 ;;
    esac
}

# Reports whether this is root with someone else's HOME, as under a sudo that
# keeps it. Files created there would belong to root, and the user could not
# replace them.
root_in_another_home() {
    [[ "$(id -u)" == 0 && ! -O "$HOME" ]]
}

# True when a path is HOME itself or inside it, the part of the filesystem root
# should not write into on another user's behalf. HOME is normalized first, so a
# trailing slash cannot turn the pattern into one that matches nothing.
inside_home() {
    [[ -n "${HOME:-}" ]] || return 1
    local home
    home="$(abspath "$HOME")"
    [[ "$1" == "$home" || "$1" == "$home"/* ]]
}

# Removes the half-written script, which for zsh would otherwise sit on fpath.
abandon_completion() {
    rm -f "$1"
    echo "Tab completion: cannot write $COMPLETION_TARGET; skipped. See: pvtr completion $2 --help"
}

# Installs tab completion for the user's shell. pvtr is already installed by
# the time this runs, so a problem here is reported and skipped rather than
# failing the install.
install_completions() {
    local install_dir="$1" extracted_dir="$2"
    local shell staged zshrc fpath_dir

    # Every target is found from HOME, which -p installs do not require.
    if [[ -z "${HOME:-}" ]]; then
        echo "Tab completion: HOME is not set; skipped. See: pvtr completion --help"
        return 0
    fi

    if root_in_another_home; then
        echo "Tab completion: skipped, because root would own the files in $HOME. As yourself, see: pvtr completion --help"
        return 0
    fi

    shell="$(basename "${SHELL:-}")"
    if ! completion_paths "$shell"; then
        echo "Tab completion: -c supports bash, zsh and fish, not '${shell:-unknown}'. See: pvtr completion --help"
        return 0
    fi

    if ! mkdir -p "$(dirname "$COMPLETION_TARGET")" 2> /dev/null \
        || ! staged="$(mktemp "$COMPLETION_TARGET.XXXXXX" 2> /dev/null)"; then
        echo "Tab completion: cannot write $COMPLETION_TARGET; skipped. See: pvtr completion $shell --help"
        return 0
    fi

    if [[ -s "$extracted_dir/completions/$COMPLETION_SCRIPT" ]]; then
        cp "$extracted_dir/completions/$COMPLETION_SCRIPT" "$staged" || { abandon_completion "$staged" "$shell"; return 0; }
    elif ! "$install_dir/pvtr" completion "$shell" > "$staged" 2> /dev/null || [[ ! -s "$staged" ]]; then
        rm -f "$staged"
        echo "Tab completion: this release has no $shell completion script; skipped. See: pvtr completion $shell --help"
        return 0
    fi
    chmod 644 "$staged" && mv -f "$staged" "$COMPLETION_TARGET" \
        || { abandon_completion "$staged" "$shell"; return 0; }
    echo "Installed $shell tab completion to $COMPLETION_TARGET"

    case "$shell" in
        bash)
            echo "bash loads it through the bash-completion package; install that if completion does not start in a new shell."
            ;;
        zsh)
            # zsh only finds _pvtr if its directory is on fpath before compinit
            # runs. Editing that order into someone's .zshrc is easy to get
            # wrong, so say what to add rather than adding it.
            zshrc="${ZDOTDIR:-$HOME}/.zshrc"
            fpath_dir="$(dirname "$COMPLETION_TARGET")"
            if ! grep -qF "$fpath_dir" "$zshrc" 2> /dev/null && ! grep -qF '.zfunc' "$zshrc" 2> /dev/null; then
                echo "To load it, add these lines to $zshrc, before any existing compinit:"
                echo "  fpath=(\"$fpath_dir\" \$fpath)"
                echo "  autoload -Uz compinit && compinit"
            fi
            ;;
    esac
    echo "Start a new shell to use it."
}

# Checks whether a shell config file already adds install_dir to PATH.
# Skips full-line `#` comments, strips trailing `#` comments preceded by
# whitespace, splits compound lines on `;`, `&&`, and `||`, strips optional
# leading shell keywords/braces/case patterns (`then`, `else`, `do`, `{`,
# `and`, `or`, `pattern)`), and inspects only statements that modify PATH
# (POSIX/bash/zsh `PATH=`/`PATH+=` and zsh `path=`/`path+=` with optional
# `export`/`declare`/`typeset`, plus fish `fish_add_path` or
# `set ... PATH|fish_user_paths`). Matches install_dir literally via ENVIRON
# at path boundaries (allowing an optional trailing `/`), so subdirectories,
# unrelated statements, and comments are not treated as configured.
config_references_dir() {
    local config_file="$1" install_dir="$2"
    [[ -n "$install_dir" && -f "$config_file" ]] || return 1

    PVTR_INSTALL_DIR="$install_dir" awk '
        BEGIN {
            dir = ENVIRON["PVTR_INSTALL_DIR"]
            dir_len = length(dir)
            found = 0
        }
        /^[ \t]*#/ { next }
        {
            line = $0
            sub(/[ \t]#.*$/, "", line)
            n = split(line, stmts, /;|&&|\|\|/)
            for (i = 1; i <= n; i++) {
                stmt = stmts[i]
                sub(/^[ \t]+/, "", stmt)
                while (sub(/^((then|else|do|and|or)[ \t]+|[{][ \t]*|[(]?[^ \t()=]+[)][ \t]*)/, "", stmt)) {}
                if (stmt !~ /^((export|declare|typeset)([ \t]+-[A-Za-z0-9-]+)*[ \t]+)?(PATH|path)\+?=/ &&
                    stmt !~ /^fish_add_path([ \t]|$)/ &&
                    stmt !~ /^set([ \t]+-[A-Za-z0-9-]+)*[ \t]+(PATH|fish_user_paths)([ \t]|$)/) {
                    continue
                }
                rest = stmt
                while ((pos = index(rest, dir)) > 0) {
                    prev = (pos > 1) ? substr(rest, pos - 1, 1) : ""
                    if (prev == "" || prev ~ /^[=:"'\''( \t]$/) {
                        after_idx = pos + dir_len
                        nxt = substr(rest, after_idx, 1)
                        if (nxt == "/" && dir != "/") {
                            nxt = substr(rest, after_idx + 1, 1)
                        }
                        if (nxt == "" || nxt ~ /^[:;"'\'') \t]$/) {
                            found = 1
                            exit
                        }
                    }
                    rest = substr(rest, pos + 1)
                }
            }
        }
        END { exit(found ? 0 : 1) }
    ' "$config_file"
}

# shell_quote prints s single-quoted for a POSIX shell (bash/zsh). A startup
# file holds the install directory as data, so quoting it keeps $, backticks and
# command substitutions in the path from expanding when the file is sourced.
shell_quote() {
    local s="$1" out="" char i
    for ((i = 0; i < ${#s}; i++)); do
        char="${s:i:1}"
        if [[ "$char" == "'" ]]; then
            out+="'\\''"
        else
            out+="$char"
        fi
    done
    printf "'%s'" "$out"
}

# fish_quote prints s single-quoted for fish, where only ' and \ are special.
# Built character by character: bash 4.2 and older (macOS /bin/bash 3.2)
# expands the replacement in ${s//pat/repl} under different quote rules, which
# would emit \\' for a quote and let it close the string in fish.
fish_quote() {
    local s="$1" out="" char i
    for ((i = 0; i < ${#s}; i++)); do
        char="${s:i:1}"
        case "$char" in
            \\) out+='\\' ;;
            "'") out+="\\'" ;;
            *) out+="$char" ;;
        esac
    done
    printf "'%s'" "$out"
}

update_path() {
    local install_dir="$1" assume_yes="$2"
    local config_file path_line consent reply

    case ":$PATH:" in
        *":$install_dir:"* | *":$install_dir/:"*) return ;;
    esac

    # Without HOME there is no safe shell config to edit; print the line to add
    # instead of aborting the install under `set -u`.
    if [[ -z "${HOME:-}" ]]; then
        echo "HOME is not set, so pvtr will not update a shell config."
        echo "To use pvtr, add $install_dir to your PATH."
        return
    fi

    case "$(basename "${SHELL:-}")" in
        bash)
            # macOS terminals start login shells, which read .bash_profile and
            # never source .bashrc.
            if [[ "$(uname -s)" == "Darwin" ]]; then
                config_file="$HOME/.bash_profile"
            else
                config_file="$HOME/.bashrc"
            fi
            path_line="export PATH=$(shell_quote "$install_dir"):\"\$PATH\""
            ;;
        zsh)
            config_file="${ZDOTDIR:-$HOME}/.zshrc"
            path_line="export PATH=$(shell_quote "$install_dir"):\"\$PATH\""
            ;;
        fish)
            # fish reads its config from XDG_CONFIG_HOME when that is set, as
            # it does the completions install_completions writes there.
            config_file="${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish"
            path_line="fish_add_path $(fish_quote "$install_dir")"
            ;;
        *)
            echo "To use pvtr, add $install_dir to your PATH."
            return
            ;;
    esac

    # config_references_dir matches the raw directory, but the line we write
    # holds the escaped form. Compare the exact line too, so a re-run before a
    # shell restart does not append a duplicate when the path needs escaping.
    if grep -Fqx -e "$path_line" "$config_file" 2>/dev/null \
        || config_references_dir "$config_file" "$install_dir"; then
        echo "$config_file already references $install_dir. Restart your shell to use pvtr."
        return
    fi

    if root_in_another_home; then
        echo "PATH setup: skipped, because root would own files created in $HOME."
        echo "As yourself, add $install_dir to PATH in $config_file:"
        echo "  $path_line"
        return
    fi

    consent="$assume_yes"
    if [[ "$consent" != true ]] && is_interactive; then
        reply=""
        # `read` returns non-zero at EOF (Ctrl-D). Treat that as declining rather
        # than letting `set -e` abort an otherwise complete install.
        read -r -p "Add $install_dir to PATH in $config_file? [y/N] " reply || reply=""
        if [[ "$reply" == [yY]* ]]; then
            consent=true
        fi
    fi

    if [[ "$consent" == true ]]; then
        mkdir -p "$(dirname "$config_file")"
        printf '\n%s\n' "$path_line" >> "$config_file"
        echo "Added $install_dir to PATH in $config_file. Restart your shell to use pvtr."
    else
        echo "To use pvtr, add $install_dir to your PATH:"
        echo "  $path_line"
    fi
}

main() {
    local install_dir="$DEFAULT_INSTALL_DIR" assume_yes=false install_dir_set=false
    local verify_attestation=false completions=false
    local version="${PVTR_VERSION:-$DEFAULT_VERSION}"

    while getopts "p:v:aych" opt; do
        case "$opt" in
            p)
                [[ -n "$OPTARG" ]] || fail "Install directory (-p) must not be empty."
                install_dir="$OPTARG"
                install_dir_set=true
                ;;
            v)
                [[ -n "$OPTARG" ]] || fail "Version (-v) must not be empty."
                version="$OPTARG"
                ;;
            a) verify_attestation=true ;;
            y) assume_yes=true ;;
            c) completions=true ;;
            h)
                usage
                exit 0
                ;;
            *)
                usage >&2
                exit 1
                ;;
        esac
    done
    shift $((OPTIND - 1))

    if [[ $# -gt 0 ]]; then
        echo "ERROR: unexpected argument: $1" >&2
        usage >&2
        exit 1
    fi

    # The default is the only path that needs HOME; fail before downloading
    # rather than falling back to the cwd.
    if [[ "$install_dir_set" != true && -z "${HOME:-}" ]]; then
        fail "HOME is not set; pass the install directory with -p, or set HOME."
    fi

    validate_version "$version"
    install_dir="$(abspath "$install_dir")"
    ensure_prerequisites "$verify_attestation"
    detect_platform
    ensure_writable_dir "$install_dir"

    local base_url source_digest=""
    if [[ "$verify_attestation" == true ]]; then
        if [[ "$version" != "latest" ]]; then
            check_attestation_version "$version"
        fi
        local tag
        tag="$(resolve_release_tag "$version")"
        check_attestation_version "$tag"
        source_digest="$(resolve_tag_commit "$tag")"
        base_url="$(release_base_url "$tag")"
    else
        base_url="$(release_base_url "$version")"
    fi

    download_release "$install_dir" "$PLATFORM" "$base_url" "$version" "$verify_attestation" "$source_digest"
    update_path "$install_dir" "$assume_yes"
    if [[ "$completions" == true ]]; then
        install_completions "$install_dir" "$tmp_dir"
    else
        echo "For tab completion, re-run with -c, or see: pvtr completion --help"
    fi
    echo "pvtr installation complete."
}

# BASH_SOURCE is unset under `curl | bash` and `bash -c`, where $0 is the
# fallback; when sourced (see test/install_test.sh) the two differ.
if [[ "${BASH_SOURCE[0]:-$0}" == "$0" ]]; then
    main "$@"
fi
