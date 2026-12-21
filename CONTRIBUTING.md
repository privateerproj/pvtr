# Contributing to Privateer (pvtr)

Thank you for your interest in contributing to Privateer! This document covers everything that you will need to set up and run the project locally, understand the project layout, run the tests, and submit changes.

All contributions are covered by the [Apache 2 License](https://github.com/privateerproj/pvtr?tab=Apache-2.0-1-ov-file) at the time the pull request is opened. All community interactions are governed by our [Code of Conduct](https://github.com/privateerproj/pvtr?tab=coc-ov-file).

All changes follow the project's [secure development practices](https://github.com/privateerproj/.github/blob/main/.github/SECURITY.md#secure-development).

To report a bug or learn the pull request process, follow the [Privateer contributing guide](https://github.com/privateerproj/.github/blob/main/.github/CONTRIBUTING.md). This file covers what is specific to pvtr.

---

## Table of Contents

- [Local Development](#local-development)
  - [Prerequisites](#prerequisites)
  - [Clone and Set Up](#clone-and-set-up)
- [Make Targets](#make-targets)
  - [Core Development](#core-development)
  - [Release Builds](#release-builds)
  - [Utilities](#utilities)
- [Running Tests](#running-tests)
- [Project Structure](#project-structure)
- [Submitting Changes](#submitting-changes)
- [Privateer Ecosystem](#privateer-ecosystem)

---

## Local Development

### Prerequisites

| Tool                                       | Version            | Purpose                         |
| ------------------------------------------ | ------------------ | ------------------------------- |
| [Go](https://go.dev/dl/)                   | 1.27.4 or later    | Building pvtr and running tests |
| [Make](https://www.gnu.org/software/make/) | Any recent version | Running Makefile targets        |
| [Git](https://git-scm.com/)                | Any recent version | Version control                 |

### Clone and Set Up

```bash
git clone https://github.com/privateerproj/pvtr.git
cd pvtr
go mod tidy
```

Build the binary:

```bash
make build
```

This runs `tidy → test → binary` in sequence and produces a `pvtr` binary in the project root.

---

## Make Targets

### Core Development

| Target           | Description                                                                                    |
| ---------------- | ---------------------------------------------------------------------------------------------- |
| `make build`     | Full build: runs `tidy`, then `test`, then compiles the binary. Alias for `tidy test binary`.  |
| `make binary`    | Compile the `pvtr` binary only (no tests, no tidy).                                            |
| `make test`      | Run `go vet` checks and all unit tests (`go test ./...`).                                      |
| `make test-race` | Run all tests with the Go race detector enabled (`go test -race ./...`).                       |
| `make testcov`   | Run tests and vet, report coverage, and enforce the >80% gate.                                 |
| `make test-e2e`  | Generate, install and run a local plugin end to end. See [docs/e2e-test.md](docs/e2e-test.md). |
| `make tidy`      | Run `go mod tidy` to clean up module dependencies.                                             |
| `make docs`      | Regenerate `docs/cli`, `manpages` and `completions`. Run it after changing a command.          |

### Release Builds

| Target                   | Description                                                                                                    |
| ------------------------ | -------------------------------------------------------------------------------------------------------------- |
| `make release`           | Full release: runs `tidy`, `test`, then builds binaries for all platforms and architectures (amd64 and arm64). |
| `make release-candidate` | Build RC binaries for all platforms and architectures (tagged with `-rc` version postfix).                     |
| `make release-nix`       | Build Linux binaries for both amd64 and arm64.                                                                 |
| `make release-nix-amd64` | Build Linux amd64 binary only.                                                                                 |
| `make release-nix-arm64` | Build Linux arm64 binary only.                                                                                 |
| `make release-win`       | Build Windows binaries for both amd64 and arm64.                                                               |
| `make release-win-amd64` | Build Windows amd64 binary only.                                                                               |
| `make release-win-arm64` | Build Windows arm64 binary only.                                                                               |
| `make release-mac`       | Build macOS (Darwin) binaries for both amd64 and arm64.                                                        |
| `make release-mac-amd64` | Build macOS (Darwin) amd64 binary only.                                                                        |
| `make release-mac-arm64` | Build macOS (Darwin) arm64 binary only.                                                                        |

> **Note:** Production releases are handled by [GoReleaser](https://goreleaser.com/) via the `.goreleaser.yaml` configuration and the GitHub Actions release workflow. The `make release-*` targets are intended for local verification before tagging.

### Utilities

| Target       | Description                                                        |
| ------------ | ------------------------------------------------------------------ |
| `make clean` | Remove the built `pvtr` binaries and `coverage.out`.               |
| `make todo`  | Interactively append a to-do item to `TODO.md`. Prompts for input. |

---

## Running Tests

Run all tests and vet checks:

```bash
make test
```

Run tests with coverage and enforce the quality gate. Coverage must be greater than the threshold (default: 80%):

```bash
make testcov
```

If Bash is unavailable, `make test-cov` prints the report but skips the threshold check.

You can override the threshold with the `TESTCOVERAGE_THRESHOLD` environment variable:

```bash
TESTCOVERAGE_THRESHOLD=85 make testcov
```

The end to end test builds pvtr, generates a plugin from the real templates, installs it with `install --local` and runs it. It needs a checkout of the templates and is skipped without one. See [docs/e2e-test.md](docs/e2e-test.md).

The hub tests in the same package run pvtr against a fake grc.store hub and registry, with no network, and check that installs it cannot back with a signed index are refused without writing anything. They run with `make test`. See [Hub tests](docs/e2e-test.md#hub-tests).

The package's other tests need neither templates nor a hub, and also run with `make test`.

---

## Project Structure

```bash
pvtr/
├── .github/
│   └── workflows/      # CI configurations
├── cmd/                # CLI commands (run, list, search, generate-plugin, install, uninstall, verify, outdated, update, info, publish, login/logout, benchmark, init, doctor, config, env, version)
├── docs/               # Additional project documentation
│   └── cli/            # Command reference, generated by make docs
├── completions/        # Shell completion scripts, generated by make docs
├── manpages/           # Man pages, generated by make docs
├── internal/docgen/    # Command reference generator
├── test/               # Test data, fixtures, and shell/e2e integration tests
├── main.go             # Application entry point
├── main_test.go        # Top-level tests
├── go.mod              # Go module definition
├── go.sum              # Dependency checksums
├── Makefile            # Build and development targets
├── .goreleaser.yaml    # Multi-platform release configuration
├── install.sh          # Installation script (used by install-via-script option)
└── Dockerfile          # Container image definition
```

## Submitting Changes

### Step 1: Fork and clone the repo

If you haven't already, click **Fork** at the top right of the GitHub page to create your own copy, then clone it locally:

```bash
git clone https://github.com/<your-username>/pvtr.git
cd pvtr
```

### Step 2: Create a branch for your changes

Never work directly on `main`. Create a branch with a short name that describes what you're doing:

```bash
git checkout -b my-feature-branch
```

> **Tip:** Good branch names are short and descriptive, e.g. `fix-list-command`, `add-env-docs`, `update-readme`.

### Step 3: Make your changes, then check what changed

Once you have made your edits, run this to see which files were modified:

```bash
git status
```

You will see a list of changed files in red (not yet staged) and green (staged and ready to commit).

### Step 4: Verify your build locally

Before staging and committing your changes, verify your build and test coverage locally:

```bash
make build    # compiles the binary and runs all tests
make testcov  # checks your test coverage hasn't dropped
```

If either of these fails, fix the issues before proceeding; CI will catch the same problems.

### Step 5: Stage the files you want to include

Add the specific files you changed. Replace the filenames with your actual changed files:

```bash
git add your-file
```

To stage everything at once (use carefully, double-check with `git status` first):

```bash
git add .
```

### Step 6: Commit with a sign-off

The `-s` flag automatically appends a `Signed-off-by` line to your commit, which is required to certify that your contribution is made under the project license. The `-m` flag lets you write your commit message inline:

```bash
git commit -s -m "description of the change"
```

> **Example:** `git commit -s -m "fix: correct install script in README"`

Keep your message short, describing _what_ the commit does.

### Step 7: Push your branch to GitHub

```bash
git push origin my-feature-branch
```

### Step 8: Open a Pull Request

Go to your fork on GitHub. You will see a prompt to open a pull request for your recently pushed branch, click it, fill in a clear title and description, and submit.

> **Note:** PR titles are validated by CI. Keep them short and descriptive (the same style as your commit message). Merges require approval from a maintainer. Refer here for [PR naming conventions](https://www.conventionalcommits.org/en/v1.0.0/).

---

Before writing code, follow the [contribution policy](https://github.com/privateerproj/.github/blob/main/.github/CONTRIBUTING.md#contribution-policy): most changes need an issue first, and new commands, flags, config keys, and exported APIs need a maintainer's agreement on that issue. AI coding agents also follow [AGENTS.md](AGENTS.md).

---

## Privateer Ecosystem

| Project                                                         | Description                     |
| --------------------------------------------------------------- | ------------------------------- |
| [pvtr](https://github.com/privateerproj/pvtr)                   | Core CLI (this repo)            |
| [privateer-sdk](https://github.com/privateerproj/privateer-sdk) | SDK for developing pvtr plugins |

**[Browse all projects →](https://github.com/privateerproj)**

For SDK usage, CLI command reference, and the developers guide, visit the **[Privateer documentation library](https://privateerproj.com/library/)**.
