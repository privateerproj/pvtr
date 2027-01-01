# pvtr

[![OSPS Baseline](https://github.com/privateerproj/pvtr/actions/workflows/osps-security-assessment.yaml/badge.svg)](https://github.com/privateerproj/pvtr/actions/workflows/osps-security-assessment.yaml)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/15145/baseline)](https://www.bestpractices.dev/projects/15145/baseline-1)

**pvtr** is a validation framework that simplifies infrastructure testing and compliance validation. Built with infrastructure engineers in mind, pvtr helps accelerate security and compliance validation of any software asset.

## Key Features

- **Community-Driven Plugins**: Plugins are crafted and maintained collaboratively by the community or privately within your organization
- **Comprehensive Resource Validation**: Validate diverse resources in a single execution, regardless of how many resources or validations you need to queue
- **Consistent Machine-Readable Output**: Standardized output simplifies automation and integration
- **Plugin Generation**: Generate plugin scaffolding from [Gemara](https://gemara.openssf.org) Layer 2 schema catalogs with the push of a button

## Quick Start

**For detailed ecosystem documentation, visit [privateerproj.com](https://privateerproj.com)**

### Step 1: Star this Repo

Click the star at the top right of this page so that you can find it easily the next time you sign in to GitHub.

### Step 2: Choose Your Installation Method

#### Option 1: Install via Homebrew

```bash
brew install privateerproj/tap/pvtr
```

#### Option 2: Install via Script

```bash
/bin/bash -c "$(curl -sSL https://raw.githubusercontent.com/privateerproj/pvtr/main/install.sh)"
```

Installs the latest release to `~/.privateer/bin`, verifying its checksum before
installing. Pass flags after `--`:

```bash
/bin/bash -c "$(curl -sSL https://raw.githubusercontent.com/privateerproj/pvtr/main/install.sh)" -- -p /usr/local/bin -y
```

| Flag | Effect |
| --- | --- |
| `-p <dir>` | Install to `<dir>` instead of `~/.privateer/bin` |
| `-v <version>` | Install a specific release, e.g. `v0.22.0`, instead of the latest |
| `-a` | Verify release build provenance attestation with `gh` (requires GitHub CLI) |
| `-y` | Add the install directory to `PATH` without prompting |
| `-c` | Install tab completion for your shell (bash, zsh or fish); see [Tab completion and man pages](docs/shell-completion.md) |
| `-h` | Print usage and exit |

`PVTR_VERSION` is equivalent to `-v`; the flag wins if both are set. Pin a
version to keep CI reproducible:

```bash
PVTR_VERSION=v0.22.0 /bin/bash -c "$(curl -sSL https://raw.githubusercontent.com/privateerproj/pvtr/main/install.sh)" -- -p /usr/local/bin -y
```

Without `-y` the script asks before editing your shell config, and prints the
`PATH` line for you to add yourself if you decline or it is run unattended.
For zsh, the PATH entry goes in `$ZDOTDIR/.zshrc` when `ZDOTDIR` is exported
and nonempty, otherwise in `$HOME/.zshrc`.
Installing to a directory you do not own (such as `/usr/local/bin`) requires
elevated permissions.

#### Option 3: Download from Releases

Download the latest release from [GitHub Releases](https://github.com/privateerproj/pvtr/releases).
Each archive also holds shell completion scripts and man pages; see
[Tab completion and man pages](docs/shell-completion.md).

#### Option 4: Build from Source

```bash
git clone https://github.com/privateerproj/pvtr.git
cd pvtr
go mod tidy
make build
```

#### Verifying a pvtr release

Every `pvtr` release starting with `v0.23.2` includes a signed SLSA build provenance attestation covering `checksums.txt` and the release archives (earlier releases either lack attestations or were published under the previous repository name). You can verify it with the [GitHub CLI](https://cli.github.com/) (requires `gh auth login` first):

```bash
gh attestation verify checksums.txt --repo privateerproj/pvtr \
  --signer-workflow github-community-projects/ospo-reusable-workflows/.github/workflows/release.yaml \
  --source-digest "$(gh api repos/privateerproj/pvtr/commits/<tag> --jq .sha)"
```

Or pass `-a` to `install.sh` to verify `checksums.txt` automatically before installing:

```bash
/bin/bash -c "$(curl -sSL https://raw.githubusercontent.com/privateerproj/pvtr/main/install.sh)" -- -a
```

### Docker

The container runs as UID/GID `10001:10001` by default. When mounting host
directories, pass `--user "$(id -u):$(id -g)"` to have files written there
owned by your host user. Config and plugin data live at
`/home/pvtr/.privateer` (not `/root/.privateer`), and results are written to
`/app/evaluation_results`.

Create the host directories before running Docker; Docker creates missing bind
mount directories as root:

```bash
mkdir -p .privateer evaluation_results
```

1. Initialize the config in the mounted Privateer data directory:

   ```bash
   docker run --rm --user "$(id -u):$(id -g)" \
     -v "$PWD/.privateer:/home/pvtr/.privateer" \
     <image> init /home/pvtr/.privateer/config.yml
   ```

2. Run pvtr with the config and results directories mounted:

   ```bash
   docker run --rm --user "$(id -u):$(id -g)" \
     -v "$PWD/.privateer:/home/pvtr/.privateer" \
     -v "$PWD/evaluation_results:/app/evaluation_results" \
     <image> run --config /home/pvtr/.privateer/config.yml
   ```

Arguments after the image are passed to pvtr, for example:
`docker run <image> run ...`. To open a shell in the container, run
`docker run --entrypoint sh <image>`.

### Step 3: Choose Your Plugins

Plugins are published to grc.store and named by a coordinate, `<namespace>/<plugin_id>`. To see the ones you can install:

```bash
pvtr list --installable
```

You can also filter plugins by keyword with `pvtr search <term>` (add `--signed` to show only signed releases, or `--json` for scripts).

To scan a GitHub repo against the _Open Source Project Security Baseline_, use `openssf/github-repo` ([source](https://github.com/ossf/pvtr-github-repo-scanner)). Install it with `pvtr install openssf/github-repo`, not from the plugin's releases page. The releases download skips the signature and identity checks that `pvtr install` runs. The steps below use it as the example.

### Step 4: Install & Verify Your Plugins

Install a plugin from grc.store by its coordinate:

```bash
pvtr install <namespace>/<plugin_id>[@<version>]
```

For example, `pvtr install openssf/github-repo`.

Every plugin installed this way is checked before it is written to disk: its Sigstore signature, its signer identity (pinned the first time you install it), and its full digest chain. See [Plugin Supply-Chain Security](docs/plugin-supply-chain.md) for the trust model, its first-install limits, and installing from an air-gapped or internal registry.

The default location for plugin binaries is `$HOME/.privateer/bin`. You may specify a different location at runtime via `--binaries-path` if you install your plugins elsewhere.

To review the plugins you have installed, run `pvtr list`.

To check that installed plugin binaries still match the digests recorded at install, run `pvtr verify`.

To see which installed plugins have a newer version on grc.store, run `pvtr outdated`. To install those newer versions, run `pvtr update`, or `pvtr update --dry-run` to see what it would change first.

To remove an installed plugin, run `pvtr uninstall <namespace>/<plugin_id>`.

To see which config file, plugins directory, and plugins pvtr is using, run `pvtr env`. Add `--json` to `pvtr env` for output scripts can parse, for example `pvtr env --json | jq -r '.plugins[].name'`.

Print the installed version with `pvtr --version`. Use `pvtr version --verbose` or `pvtr version --json` for commit and build details.

To check that pvtr is set up to install and run plugins, run `pvtr doctor`. Its hub check warns when a response within 1 MiB cannot be decoded as the plugin list used by `pvtr list --installable`. A larger response gives an inconclusive warning; try `pvtr list --installable` to check it directly. Use `pvtr doctor --offline` to skip the hub check.

Doctor's `write-directory` check uses the selected targets' log and result paths. It skips the check when writes are disabled. Existing writable outputs can be reused in a directory that disallows file creation.

To see a plugin's grc.store releases and signer next to what is installed, run `pvtr info <namespace>/<plugin_id>`.

### Step 5: Write a Config

`pvtr run` reads `./config.yml` by default, or the file you pass with `-c`. Each entry under `targets` names one thing to evaluate and the plugin that evaluates it:

```yaml
targets:
  my-repo:                        # any name; results are written under it
    plugin: openssf/github-repo   # the coordinate you installed
    policy:
      catalogs: [osps-baseline]   # the control catalog to assess against
      applicability: [maturity-1] # which of its requirements apply
    vars:                         # defined by each plugin; see its README
      owner: <github org or user>
      repo: <repo name>
      token: <GitHub token>
```

To start from a generated file, run `pvtr init`. It writes `./config.yml` with one target per installed plugin; set the policy with `--catalog` and `--applicability`, then add each plugin's vars. For example:

```bash
pvtr init --plugin openssf/github-repo --catalog osps-baseline --applicability maturity-1
```

When a plugin named with `--plugin` is not installed at the requested version, `pvtr init` includes the required `pvtr install` command in its next steps.
If the plugin manifest cannot be read, init still writes the config and asks you to check the manifest; it does not assume the plugin is missing.

For a custom output path, use a filename ending in `.yml` or `.yaml`. Use `pvtr init -` to print the YAML to stdout.

`openssf/github-repo` needs a GitHub token; its [example config](https://github.com/ossf/pvtr-github-repo-scanner/blob/main/example-config.yml) lists the scopes. Don't commit a config that holds a token.

Before running, `pvtr config validate` checks the config the way `pvtr run` reads it, `PVTR_*` environment variables included, and lists every problem it finds: a missing plugin, a plugin binary with no execute permission on Unix, an empty policy, a value still left as a `<placeholder>`, and more. It exits with status 1 when there are errors, so it also works as a CI step. A top-level policy value is checked when a selected target inherits it; a target policy value overrides that field.

Both `pvtr config validate` and `pvtr run` check the selected targets' log and result paths when writes are enabled. If a directory or an unwritable regular file blocks any selected target, `pvtr run` reports the path and exits 3 before starting any plugin, including those for other selected targets. These checks leave existing output files intact and allow destinations such as symlinks to `/dev/null`.

### Step 6: Run and Read the Results

```bash
pvtr run -l info
```

pvtr logs at `error` level by default, so a run where every check passes prints nothing. `-l info` prints each passing check as well. If the config is missing a var the plugin requires, the run stops before any check with `missing required variables: [...]`.

Results are written to `evaluation_results/<target>/<target>.yaml`, with the run's log next to it.

Every command and flag is described in the [command reference](docs/cli/README.md).

### Exit Codes

`pvtr run` sets the process exit code so CI jobs can tell the outcomes apart. (`pvtr generate-plugin` has its own codes, listed in its [command reference](docs/cli/pvtr_generate-plugin.md).)

| Code | Name | Meaning |
| --- | --- | --- |
| `0` | TestPass | Every check passed. |
| `1` | TestFail | At least one check failed, needs review, or couldn't be determined. |
| `2` | Aborted | The run was interrupted with Ctrl-C or SIGTERM. |
| `3` | InternalError | A plugin or pvtr failed to run, for example a plugin reported `missing required variables`. |
| `4` | BadUsage | The run was set up incorrectly, for example the target you named isn't in the config, a plugin the config asks for isn't installed, or `concurrency` is invalid. A config file that is missing, can't be read or can't be parsed, an unknown flag and an extra argument also exit `4`. |
| `5` | NoTests | Nothing ran: the config is readable but defines no targets with a plugin. |

The codes come from [privateer-sdk](https://github.com/privateerproj/privateer-sdk/blob/main/shared/exitcodes.go). When a run covers several plugins, the most severe outcome wins, in this order: `3`, `4`, `2`, `1`, `5`, `0`.

## Contributing

We welcome contributions! See our [Contributing Guidelines](https://github.com/privateerproj/pvtr?tab=contributing-ov-file) for details.

All contributions are covered by the [Apache 2 License](https://github.com/privateerproj/pvtr?tab=Apache-2.0-1-ov-file) at the time the pull request is opened, and all community interactions are governed by our [Code of Conduct](https://github.com/privateerproj/pvtr?tab=coc-ov-file).

### Local Development Prerequisites

- **Go 1.27.5 or later** - Required for building pvtr and running tests
- **Make** - For using the Makefile build targets

### Testing

Run all tests:

```bash
make test
```

Run tests with coverage:

```bash
make testcov
```

### Available Make Targets

See [Make Targets](CONTRIBUTING.md#make-targets) in the contributing guide for every target and what it does. Run `make docs` after changing a command to regenerate the [command reference](docs/cli/README.md), man pages and completion scripts.

### Project Structure

See [Project Structure](CONTRIBUTING.md#project-structure) in the contributing guide for an overview of the repository layout.

## Security

Please do not open public issues for vulnerabilities or security questions. Report them privately through [GitHub private vulnerability reporting](https://github.com/privateerproj/pvtr/security/advisories/new), and see our [Security Policy](https://github.com/privateerproj/pvtr?tab=security-ov-file) for the full process.

See the [Security Policy](https://github.com/privateerproj/.github/blob/main/.github/SECURITY.md) for the project's EU Cyber Resilience Act (CRA) readiness statement.

## Helpful Links

- **[Privateer SDK](https://github.com/privateerproj/privateer-sdk)** - SDK for developing pvtr plugins
- **[Privateer Documentation](https://privateerproj.com)** - Complete documentation site
- **[Example Plugin](https://github.com/privateerproj/plugin-example)** - Reference implementation
