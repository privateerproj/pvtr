# pvtr doctor

Check that pvtr is set up to install and run plugins.

## Usage

```text
pvtr doctor [flags]
```

## Description

Run a series of checks on the pvtr setup and print a fix for each problem:

```text
pvtr             which pvtr binary is running, and whether another one comes first on PATH
config           the checks of pvtr config validate, on the config pvtr run would use
binaries-path    the plugins directory exists and is writable
plugins          the installed plugins pvtr env lists, from plugins.json
plugin-binaries  every installed version's binary matches the digest recorded at install
write-directory  log and result paths for the selected targets, skipped when writes are disabled
hub              grc.store answers, for pvtr install and list --installable
```

On Windows, whether a directory accepts writes cannot be told without writing, so binaries-path and write-directory say it was not checked.

Nothing is installed or changed. A warning is worth fixing but does not stop pvtr from working, such as having no config yet. Exits with status 1 when any check fails, so it also works as a CI step.

## Examples

```text
pvtr doctor
pvtr doctor --offline
pvtr doctor --json
```

## Flags

```text
      --json[=true|false]      Print the checks as JSON
      --offline[=true|false]   Skip the grc.store reachability check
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
