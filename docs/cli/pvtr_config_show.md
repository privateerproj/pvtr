# pvtr config show

Show the settings each target's plugin will run with, and where each comes from.

## Usage

```text
pvtr config show [flags]
```

## Description

Show, for each target, the settings pvtr run hands its plugin once the config file, PVTR_\* environment variables, flags and defaults are combined: the plugin and the binary it resolves to, output, loglevel, write, write-directory, invasive, the policy catalogs and applicability, and every var.

Each value is followed by where it comes from: the config key that set it (a target's own value wins over the top-level one), the environment variable (env PVTR_...), the flag, plugins.json, or the default. Vars whose names look sensitive (token, auth, password, secret, api key) are shown as (redacted).

Nothing is run or installed. Without --target, the target comes from PVTR_TARGET or the config's target key, as for pvtr run; when none is set, every target is shown. Use --format json for a machine-readable copy.

## Examples

```text
pvtr config show
pvtr config show --target my-repo
PVTR_VARS_ORG=acme pvtr config show --format json
```

## Flags

```text
      --format string   Output format: text or json (default "text")
      --target string   Only show this target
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

- [pvtr config](pvtr_config.md): Work with the pvtr config file.
- [Command reference](README.md)
