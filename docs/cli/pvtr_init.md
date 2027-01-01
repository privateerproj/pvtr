# pvtr init

Write a starter config file.

## Usage

```text
pvtr init [path] [flags]
```

## Description

Write a starter config file for pvtr run, with one target per plugin.

The config is written to ./config.yml by default. Use a .yml or .yaml filename for a custom path, or pass "-" to print the YAML to stdout. Missing parent directories are created. An existing file is never overwritten unless --force is set.

Targets come from --plugin when it is given, otherwise from the plugins installed in --binaries-path, otherwise from the example plugin openssf/github-repo. Set the policy with --catalog and --applicability; any left out are written as placeholders to fill in. Add the vars each plugin needs by hand; see the plugin's README.

## Examples

```text
pvtr init
pvtr init --plugin openssf/github-repo --catalog osps-baseline --applicability maturity-1
pvtr init ci/config.yml --force
pvtr init - > config.yml
```

## Flags

```text
      --applicability strings   Applicability for every target's policy.applicability (repeatable)
      --catalog strings         Control catalog for every target's policy.catalogs (repeatable)
      --force[=true|false]      Overwrite the config file if it already exists
  -p, --plugin strings          Plugin to add a target for, as <namespace>/<plugin_id>[@<version>] (repeatable; default: installed plugins)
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
