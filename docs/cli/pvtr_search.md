# pvtr search

Find plugins published on grc.store by name.

## Usage

```text
pvtr search [<term>...] [flags]
```

## Description

List the plugins grc.store publishes whose \<namespace\>/\<plugin_id\> contains every term, ignoring case, with each plugin's latest version, whether that release is signed, and the versions you have installed. Exact and prefix matches on the plugin id are listed first. With no terms, every published plugin is listed.

Presence on grc.store is discovery, not curation: install still verifies each plugin's signature. Use pvtr info \<plugin\> to see a plugin's releases and signer before installing.

Exit status: 0 when the search completes, including when no plugins match; 3 when the hub lookup fails, the manifest cannot be read, or output cannot be written or flushed; and 4 for an unreadable config or invalid flag.

## Examples

```text
pvtr search github
pvtr search openssf repo
pvtr search --signed --json
```

## Flags

```text
      --json[=true|false]     Print the results as JSON
      --signed[=true|false]   Only list plugins whose latest release is signed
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
