# pvtr plan

Preview configured assessment targets and requested policy.

## Usage

```text
pvtr plan [flags]
```

## Description

Show the plugin, version selection, requested catalogs and applicability for each target. Checks local plugin availability without executing or installing anything.

## Examples

```text
pvtr plan --target my-repo
pvtr plan --json > plan.json
```

## Commands

- [pvtr plan compare](pvtr_plan_compare.md): Compare two saved plan JSON files

## Flags

```text
      --json[=true|false]   Print the plan snapshot as JSON
      --target string       Only preview this target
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
