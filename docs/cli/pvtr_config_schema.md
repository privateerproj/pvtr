# pvtr config schema

Print a JSON Schema for the config file, for editor completion and checks.

## Usage

```text
pvtr config schema [flags]
```

## Description

Print a JSON Schema (draft 2020-12) that describes the pvtr config file: the keys pvtr run reads, their types, their defaults and the values they accept. An editor that reads JSON Schema can then complete keys, show what each one does, and flag a mistyped key or value as you write config.yml.

For VS Code with the YAML extension, save the schema next to the config and point the config at it on its first line:

```text
pvtr config schema > pvtr.schema.json
# yaml-language-server: $schema=./pvtr.schema.json
```

A target accepts only the keys pvtr reads from it, so a typo such as "plugn" is flagged. Top-level keys the schema does not describe are allowed, since any pvtr flag can also be set in the file. The schema checks the file on its own: PVTR_\* environment variables, installed plugins and the policy a target inherits are for pvtr config validate.

## Examples

```text
pvtr config schema > pvtr.schema.json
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
