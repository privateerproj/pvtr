# pvtr outdated

Show installed plugins that have a newer version on grc.store.

## Usage

```text
pvtr outdated [<namespace>/<plugin_id>...] [flags]
```

## Description

Compare the newest grc.store-installed version of each installed plugin (or only the ones named) with the latest version grc.store publishes, and print the install command for each update. Nothing is installed or changed.

When a plugin has both grc.store and GitHub Releases installs, the newest grc.store version is checked. It also flags a plugin whose signer identity on grc.store no longer matches the identity pinned at first install (install keeps enforcing the pinned identity), and an installed version that is no longer published. Plugins installed only with --local or from GitHub Releases (with no grc.store coordinate) are listed at their latest installed version and not checked.

Exit status: 0 when the check completes, 1 when --exit-code is set and an update is available, 3 when a plugin could not be checked on grc.store, the manifest cannot be read, or output cannot be written or flushed, and 4 for a usage error such as naming a plugin that is not installed or an unreadable config.

## Examples

```text
pvtr outdated
pvtr outdated openssf/github-repo
pvtr outdated --json
pvtr outdated --exit-code   # exit 1 when an update is available
```

## Flags

```text
      --exit-code[=true|false]   Exit with status 1 when any plugin has an update available
      --json[=true|false]        Print the comparison as JSON
```

## Flags inherited from parent commands

```text
      --autoinstall[=true|false]              Before a run, install any config-requested plugins that are not yet installed
  -b, --binaries-path string                  Path to the directory where plugins are installed (default "~/.privateer/bin")
  -c, --config string                         Configuration file, JSON or YAML (if omitted, falls back to ./config.yml then ~/.privateer/config.yml; a ./config.yml found through fallback cannot set ai_base_url, autoinstall, binaries-path or hub-url, or turn off require-signed-plugins)
  -h, --help[=true|false]                     Give me a heading! Help for the specified command
      --hub-url string                        grc.store hub base URL; the registry host is discovered from it (default "https://hub.grc.store")
  -l, --loglevel string                       Log level (trace, debug, info, warn, error, off) (default "error")
      --require-signed-plugins[=true|false]   Refuse local installs, and have pvtr run and `pvtr benchmark` refuse plugins that plugins.json does not record as signature-verified. Trusts plugins.json (a hand-edited manifest passes); a first install with no hub-declared identity accepts any valid signer
```

## See also

- [pvtr](pvtr.md): Run security and compliance checks with plugins
- [Command reference](README.md)
