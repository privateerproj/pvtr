# pvtr install

Install a verified plugin from grc.store, or a local path.

## Usage

```text
pvtr install [<namespace>/<plugin_id>[@<version>]] [flags]
```

## Description

Install a plugin from grc.store by its \<namespace\>/\<plugin_id\> coordinate (optionally pinned with @\<version\>; defaults to the latest). The signed OCI index is pulled and verified end-to-end (signature + signer identity + digest chain) before anything is written. Use --local to install a local plugin binary, or --from-config to install every plugin the active config references that is not yet installed.

## Flags

```text
      --from-config[=true|false]   Install all not-yet-installed plugins referenced by the active config (concurrently)
      --local string               Path to a local plugin binary to install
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
