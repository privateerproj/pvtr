# pvtr uninstall

Remove an installed plugin.

## Usage

```text
pvtr uninstall <namespace>/<plugin_id>[@<version>] [flags]
```

## Description

Remove an installed plugin: its entry in plugins.json and its binary, plus any directories that leaves empty. Name the plugin as `pvtr list` shows it (the grc.store coordinate, or local/\<binary\> for a --local install). Add @\<version\> to remove one version; a plugin with several versions installed needs @\<version\> or --all. Cached control catalogs are kept, since other plugins may use them.

Removing the last installed version also removes the signer identity pinned at first install, so the next install trusts the identity grc.store reports. That is how to accept a publisher's new signing identity.

## Examples

```text
pvtr uninstall openssf/github-repo
pvtr uninstall openssf/github-repo@0.2.0
pvtr uninstall openssf/github-repo --all --dry-run
pvtr uninstall local/my-plugin
```

## Flags

```text
      --all[=true|false]       Remove every installed version when no @<version> is given
      --dry-run[=true|false]   Show what would be removed without removing anything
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
