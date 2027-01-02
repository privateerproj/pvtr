# pvtr publish

Assemble, push, and sync a plugin's OCI index to grc.store.

## Usage

```text
pvtr publish [flags]
```

## Description

Assemble a multi-platform OCI plugin index from a GoReleaser dist directory, push it to the plugin's staging repository (staging/\<namespace\>/plugins/\<id\>) on the grc.store registry (discovered from the hub-url config / PVTR_HUB_URL, default <https://hub.grc.store>), and POST /sync so the hub verifies it and promotes it into the served repository.

The plugin's coordinate and evaluated catalogs are read from the built binary itself (its publish-manifest), not from flags — set orchestrator.Publisher in the plugin (coordinate = \<publisher\>/\<plugin-name\>).

Authenticate first with `pvtr login` (interactive device grant); in CI set PVTR_TOKEN to a GitHub-Actions OIDC token (trusted publishing). Use --registry to push to a different host (e.g. a local zot or GHCR) for testing — that path is anonymous and skips sync.

## Flags

```text
      --dist string            GoReleaser dist directory (contains artifacts.json + metadata.json) (default "dist")
      --no-sync[=true|false]   push-only smoke: push to staging, skip signing and /sync (no signing identity needed; nothing is published)
      --registry string        registry override WITH scheme for testing, e.g. http://localhost:5000 or https://ghcr.io/<owner> (anonymous, skips signing + sync)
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
