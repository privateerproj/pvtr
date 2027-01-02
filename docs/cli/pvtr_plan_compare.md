# pvtr plan compare

Compare two saved plan JSON files.

## Usage

```text
pvtr plan compare BASELINE CURRENT [flags]
```

## Description

Compare two snapshots saved by pvtr plan --json or two evaluation snapshots. Use - for either input to read stdin. The comparison runs offline and shows changes in targets, catalogs, requirements and their statuses.

## Examples

```text
pvtr plan compare baseline.json current.json
pvtr plan compare --fail-on regression baseline.json current.json
```

## Flags

```text
      --fail-on string      Exit with status 1 on change or regression (none, change, regression) (default "none")
      --json[=true|false]   Print the comparison as JSON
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

- [pvtr plan](pvtr_plan.md): Preview configured assessment targets and requested policy
- [Command reference](README.md)
