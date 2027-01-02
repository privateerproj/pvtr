# pvtr info

Show a plugin's grc.store releases and signer next to what is installed.

## Usage

```text
pvtr info <namespace>/<plugin_id> [flags]
```

## Description

Show what grc.store publishes for a plugin: its latest version, every release and whether it is signed, and the signer identity the hub declares. Next to that, show the installed versions, the signer identity pinned at first install and whether it still matches the hub, and the install command when an update is available. Nothing is installed or changed.

Use it before installing a plugin to see who signs it, or afterwards to check an install against the hub.

Exit status: 0 when the hub publishes the plugin, 1 when it does not (the report is still printed), 3 when the hub cannot be reached or answers with an error, or the manifest cannot be read or output cannot be written or flushed, and 4 for a usage error such as a malformed coordinate, one with a version, or an unreadable config.

## Examples

```text
pvtr info openssf/github-repo
pvtr info openssf/github-repo --json
```

## Flags

```text
      --json[=true|false]   Print the plugin's details as JSON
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
