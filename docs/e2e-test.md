# End To End Tests

`test/e2e` holds tests that run the pvtr binary. The local plugin test below
needs a templates checkout. Every other test there, including the
[hub tests](#hub-tests), runs on every `go test ./...`.

## Verify tests

`test/e2e/verify_test.go` installs stub files with `install --local`, so it
needs no templates, hub or network. It checks that `verify`:

* Reports an untouched binary as `verified` and passes.
* Reports a changed binary as `modified` and a deleted one as `missing`, and
  fails.
* Reports every plugin when one is bad, checks only a named one, and fails for
  a name that is not installed.
* Refuses a local plugin when signed plugins are required.
* Passes and says so when nothing is installed.

## Benchmark tests

`TestBenchmarkPlugin` builds an SDK plugin from
`test/e2e/testdata/benchmark-plugin` and benchmarks the binary directly. The
fixture records which loaders and steps ran and supplies deterministic API call
counts. It requires no install, templates checkout, or hub.

The test checks that:

* Full runs time the orchestrator and selected catalog loaders and the applicable
  steps. The JSON on stdout matches the plugin's report on disk, with wall-clock
  time added by the harness.
* A failed assessment still yields a successful benchmark and a failed
  assessment result.
* `--payload-only` skips evaluation and writes the benchmark report.
* `PVTR_WRITE=false` runs all applicable steps and writes only timings.
* A failed loader leaves the prior assessment result intact, clears the old
  benchmark report, and allows a later run to write a fresh one.
* A blocked report path is reported before any loader runs.
* `--write-directory` selects an explicit destination. With no flag, the
  benchmark uses its own temporary directory.

Run this test by itself with `go test ./test/e2e -run '^TestBenchmarkPlugin$'`.

## Local plugin test

`TestLocalPlugin` checks the path a plugin author takes with pvtr, from a catalog to
a results file:

1. Build pvtr from this checkout.
2. `pvtr generate-plugin` from the real
   [plugin-generator-templates](https://github.com/privateerproj/plugin-generator-templates)
   and a small test catalog.
3. Pin the plugin to the SDK version in pvtr's `go.mod`, swap the generated
   placeholder step and loader for test fixtures, then build the plugin.
4. `pvtr install --local` the binary and `pvtr list --installed`.
5. `pvtr run` it with passing, failing and broken configs, and check the exit
   code and the results file of each run.

It needs no token and no network access to grc.store. Every command gets a
temporary HOME, no `XDG_` or `PVTR_` variables, a temporary plugin directory
and `--hub-url http://127.0.0.1:9`, where nothing listens. It does use the network to download
Go modules for the generated plugin.

### Running it

The test needs a checkout of the templates. Without one it is skipped, so
`go test ./...` and `make test` are unchanged.

```sh
git clone https://github.com/privateerproj/plugin-generator-templates.git /tmp/plugin-generator-templates
PVTR_E2E_TEMPLATES=/tmp/plugin-generator-templates make test-e2e
```

It takes a few seconds once the Go module cache is warm. The test keeps your
Go module and build caches, and changes nothing else in your home directory.

To try a template change against pvtr, point `PVTR_E2E_TEMPLATES` at your
templates branch.

### What it checks

`install --local` and `list --installed`:

* The plugin is installed as `local/e2esvc` (`local/e2esvc.exe` on Windows), its binary is in the plugin
  directory and `plugins.json` lists it.
* Installing it again replaces it, and `list --installed` shows it once.
* Installing a binary that does not exist fails and leaves `plugins.json` as
  it was.
* `env` lists it as `local/e2esvc@local`.
* `list --installed` shows it as installed.

`run`, one target, with the step's outcome set by the `outcome` var:

| Outcome | Exit code | Suite result |
| --- | --- | --- |
| `pass` | 0 | Passed |
| `fail` | 1 | Failed |
| `review` | 1 | Needs Review |
| any other value | 1 | Unknown |

For each run it also checks:

* The results file is at `<write-directory>/mytarget/mytarget.json`. pvtr
  lowercases target names, and so the directory and file names.
* The requirement ran the generated evaluation plan's step.
* The requirement outside the target's applicability did not run.

Output and targets:

* `yaml`, `json` and `sarif` output each write a file that parses and reports
  the requirement.
* Two targets in one run, one passing and one failing, exit 1 and each write
  their own results.
* `--write=false` writes no results.

Failure paths:

| Case | Exit code |
| --- | --- |
| The target's plugin is not installed | 4 |
| The plugin does not provide the requested catalog | 4 |
| The plugin's loader returns an error | 3 |
| A step panics | 3 |
| The installed binary was removed | 4 |

Each failure also checks the error pvtr prints, and that no results file was
written.

The plugin also runs on its own: `e2esvc debug` with the same config writes a
results file that reports the failed requirement. Its exit code is not
checked, because `debug` exits 0 when controls fail
([privateer-sdk#328](https://github.com/privateerproj/privateer-sdk/issues/328)).

### How the plugin is made

The fixtures are in `test/e2e/testdata`:

* `catalog.yaml` has two controls. `E2E.C01.TR01` applies to the `default`
  group and `E2E.C02.TR01` only to `extended`.
* `plugin/steps.go` replaces the generated
  `evaluation_plans/reusable_steps/steps.go`. It keeps the name of the
  template's placeholder step, `NotImplemented`, so the generated evaluation
  plan runs it unchanged. It returns the result named by the `outcome` var, or
  panics when the var is `panic`.
* `plugin/data_collection.go` replaces the generated `data/data_collection.go`.
  Its loader fails when the `loader` var is `fail`.

`generate-plugin` builds against the latest SDK. The test then runs `go get`
for `privateer-sdk` and `go-gemara` at the versions in pvtr's `go.mod`. Exit
codes, error text and the results schema come from the SDK, so this keeps an
SDK release from changing the test's outcome on an unrelated pvtr change. A
pvtr change that bumps the SDK runs the test against the new version.

Go tools skip `testdata`, so the fixtures are not built as part of pvtr.

When the templates stop generating a file the test replaces, the test fails
and names the file. That is
a template change the fixtures need to follow.

### In CI

The `Local Plugin End To End Test` job in
`.github/workflows/integration.yaml` checks out the templates' default branch
next to pvtr and runs the test. It turns off the Go cache, so modules and
builds from the unpinned templates are not saved to the cache other jobs on
`main` restore. It is not pinned to a templates commit, so a
template change that breaks pvtr shows up here, as the scanner integration test
does for the published scanner plugin. The job fails if the test was skipped.

## Uninstall tests

`test/e2e/uninstall_test.go` installs stub files with `install --local`, so it
needs no templates, hub or network. It checks that `uninstall`:

* Removes only the named plugin's binary and `plugins.json` entry.
* Changes nothing with `--dry-run`.
* Refuses a plugin or version that is not installed, a local plugin named
  without `local/`, and an empty version, leaving the directory as it was.
* Still removes a plugin whose binary is already gone.

## Init, validate, and env tests

`test/e2e/init_validate_env_test.go` runs `pvtr init`, `pvtr config validate`,
and `pvtr env` against stub plugins, so it needs no templates checkout, hub, or
network:

* Scaffolds a config from an installed stub plugin, validates it with
  `config validate`, and confirms `--require-signed-plugins` refuses an
  unsigned local plugin.
* Refuses to overwrite an existing config without `--force`, overwrites with
  `--force`, prints pure YAML to stdout with `init -` while keeping the empty
  plugins hint on stderr, and rejects non-YAML output extensions.
* Reports valid config and installed plugin states in `env --json` and text
  output, marks deleted binaries as missing, and reports a missing explicit
  config as `not found` while `config validate` fails.

## Doctor tests

`test/e2e/doctor_test.go` runs `pvtr doctor` against stub plugins and the
local fake hub, so it needs no templates checkout or network:

* Reports a healthy setup in both `--json` and text output while keeping
  `plugins.json` untouched and leaving a missing `write-directory` uncreated.
* Skips the hub check with `--offline` without sending any hub request.
* Warns without failing when the hub cannot be reached, and fails when
  `--hub-url` is not a valid HTTP(S) URL.
* Fails on a modified or deleted plugin binary, a corrupt `plugins.json`, or a
  config referencing an uninstalled plugin.

## Output preflight and install-hint tests

`test/e2e/doctor_output_test.go`, `test/e2e/run_output_test.go`, and
`test/e2e/validate_install_hint_test.go` build the minimal SDK fixture plugin
in `test/e2e/testdata/output-plugin` and need no templates checkout or hub:

* `doctor_output_test.go` checks parity between `doctor`, `config validate`,
  and `run`: `write: false` skips `write-directory` and leaves blocked
  destinations untouched, blocked log/result paths are reported identically and
  scoped by `PVTR_TARGET`, and (on Unix) existing writable outputs succeed
  even when parent directories disallow file creation.
* `run_output_test.go` checks `run`'s output preflight: `config validate`
  fails and `run` exits `3` before starting the plugin when a log or result
  file is blocked by a directory, symlinks to `/dev/null` remain writable on
  Unix, `--target` lets a healthy target run when another is blocked, and
  `--write=false` leaves blocked destinations untouched.
* `validate_install_hint_test.go` checks that `config validate` includes
  `--binaries-path` in its install hint when a missing plugin is checked
  against a non-default directory, or against the default directory while
  `./config.yml` names another one. It then runs the suggested
  `install --local` command and checks that `config validate` passes.

## Plugin verification tests

`test/e2e/run_verify_test.go` compiles the fixture plugin in
`test/e2e/testdata/output-plugin` and needs no templates checkout or hub. The
fixture writes a marker file only when its loader starts, proving refused
plugins are never executed. It checks that:

* An intact local plugin validates and runs (writing the marker file).
* A tampered binary fails `config validate` and is refused by `run` (exit `4`)
  before execution.
* An unsigned local plugin is refused under `PVTR_REQUIRE_SIGNED_PLUGINS=true`
  before execution.
* An unreadable binary with a recorded digest (Unix, non-root) is refused
  before execution.
* A tampered unselected target does not block running a healthy `--target`.

## Publish tests

`test/e2e/publish_test.go` runs `pvtr publish` against the compiled binary,
GoReleaser `dist` fixtures, and the local fake hub, so it needs no templates
checkout, network, or credentials. It checks that:

* Unknown flags and unexpected positional arguments exit `4` with `Error:` and
  `Usage:` on stderr and make no hub requests.
* A malformed active config fails before reading `--dist`, and missing, empty,
  or incomplete GoReleaser `dist` directories (`metadata.json` without
  `version`, `artifacts.json` with no `Binary` entries) fail cleanly with
  `Error:` and no `Usage:` text.
* A non-plugin binary is rejected by the static go-plugin handshake scan
  before execution, a `dist` missing the host OS/arch binary fails before
  running `publish-manifest`, and the SDK fixture plugin in
  `test/e2e/testdata/output-plugin` (which sets no `orchestrator.Publisher`)
  fails cleanly at `publish-manifest`.
* Hub preflight rejects a missing license, an invalid SPDX expression, and an
  empty `evaluates` list before contacting the hub.
* `--registry` rejects missing or non-HTTP(S) schemes before contacting the
  hub, and an unreachable `--registry` override assembles the index and skips
  hub discovery before failing on push.
* Against the hub path, an unreachable hub fails at discovery after index
  assembly, a discovery document missing `registry_url` fails cleanly, and an
  unauthenticated sandbox fails with `authentication required to publish`
  after discovery.

## Hub tests

The hub tests (`test/e2e/hub_*_test.go` and `test/e2e/search_test.go`) run
the pvtr binary against a fake grc.store: a local server that is both the hub
and the OCI registry its discovery document advertises
(`test/e2e/fakehub_test.go`). They need no templates checkout and no network,
so they run with `go test ./...` and `make test`, and take a few seconds.

The fake registry never serves a signed index, so no install from it can
succeed. That is what the tests use: every install they make must be refused,
and the plugin directory and its `plugins.json` must be byte for byte as they
were before. A successful install needs a real Sigstore signature, which a
local test cannot make, so it is not covered here.

`list --installable`:

* Lists the plugins the hub publishes, and skips a listing entry with no
  coordinate.
* Says the hub has published nothing, naming the hub, when its listing is
  empty.
* Fails, with the hub's status or address in the error, when the hub returns
  an error or cannot be reached.

`search`:

* Filters the hub's listing by every term, ignoring case, and lists an exact
  plugin ID match before prefix or partial matches.
* `--signed` lists only plugins whose latest release is signed, and `--json`
  prints the same results as JSON for scripts and CI.
* Fails, with the hub's status in the error and no usage text, when the hub
  returns an error.

The hub URL comes from `--hub-url`, then `PVTR_HUB_URL`, then `hub-url` in the
config file. The tests run three fake hubs at once and check only the one that
should win is contacted.

`install <coordinate>` is refused when:

| Case | Error includes |
| --- | --- |
| The hub does not have the plugin | `plugin not found on grc.store` |
| The hub does not have the version | `has no version` |
| The discovery document has no `registry_url` | `did not advertise registry_url` |
| The registry's index digest is not the one the hub recorded | `registry diverged from hub` |
| The index is not signed | `plugin index is not signed` |
| The hub answers with the record of a different plugin, such as one in the reserved `local` namespace | `answered for a different plugin` |
| The coordinate is in a reserved namespace such as `local`; the hub gets no request at all | `is reserved` |
| The coordinate is not valid; the hub gets no request at all | `invalid namespace` |

For the unsigned index, the test also checks pvtr asked the hub for the
plugin, fetched the discovery document, and pulled the index and its
referrers from the advertised registry, so the refusal comes from signature
verification and not an earlier step.

`install --from-config` names a configured plugin the hub does not have and
writes nothing. `run --autoinstall` stops in its preflight, before any plugin
runs and without writing results, when a configured plugin is missing from the
hub or is not signed.

`outdated` and `info` run against a `plugins.json` the test writes, since no
install from the fake hub can succeed. Their exit codes are part of what each
command documents, so these tests check them:

| Command | Case | Exit code |
| --- | --- | --- |
| `outdated` | An update is available, the plugin is up to date, or the hub does not have it | 0 |
| `outdated --exit-code` | An update is available | 1 |
| `outdated --exit-code` | The plugin is up to date | 0 |
| `outdated` | The hub cannot be reached | 3 |
| `outdated` | The named plugin is not installed | 4 |
| `info` | The plugin is published | 0 |
| `info` | The plugin is not published | 1 |
| `info` | The hub cannot be reached | 3 |
| `info` | The argument names a version, or is not a valid coordinate | 4 |

`outdated` also leaves the plugin directory as it was, and `info` says whether
the pinned signer matches the one the hub declares.

`update` (`test/e2e/hub_update_test.go`) also runs against a `plugins.json`
written by the test and checks `--dry-run` and refusal/failure paths with
`--json`, leaving the plugin directory unchanged:

* `--dry-run` reports `would-update` (exit `0`) when a newer version is
  published. Without `--dry-run`, an up-to-date plugin reports `up-to-date`
  (exit `0`), an unpublished plugin reports `skipped` (exit `0`), and a
  changed signer identity is refused with `identity-changed` (exit `3`)
  without attempting an install.
* `--dry-run --prune` lists an unpinned older version under `pruned`, and keeps
  it under `kept` (with `configPins`) when the active config pins that version.
* Exits `3` with `failed` status when the hub cannot be reached, `4` when the
  named plugin is not installed, and `4` when the active config is malformed.

`login` and `logout` (`test/e2e/hub_auth_test.go`) run against local fake hubs
and an isolated `XDG_DATA_HOME` credential store:

* `login` exits `1` with `Error:` and no usage text when the hub cannot be
  reached, uses an invalid URL scheme, or omits `oidc_issuer` or
  `oidc_cli_client_id` from discovery; refuses a malformed config without
  contacting the hub; follows `--hub-url` > `PVTR_HUB_URL` > config
  precedence; and exits `4` with usage text on unknown flags or unexpected
  positional arguments.
* `logout` exits `1` with no usage text and leaves stored credentials untouched
  when the hub cannot be reached or advertises no `oidc_issuer` (pointing at
  `pvtr logout --all`), or when the active config is malformed (without
  contacting the hub); forgets only the advertised issuer's entry when one is
  returned; forgets every stored credential (or succeeds when the store is
  empty) with `--all` without contacting the hub; and exits `4` with usage text
  on unknown flags or unexpected positional arguments.

For everything else above except `update`, `login`, and `logout`, the tests
check that pvtr fails, not which exit code
it uses. All of them match the part of each error that names the cause.
