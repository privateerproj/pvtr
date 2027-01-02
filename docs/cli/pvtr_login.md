# pvtr login

Sign in to grc.store (OIDC device grant) for `pvtr publish`.

## Usage

```text
pvtr login [flags]
```

## Description

Run an OAuth 2.0 device-authorization flow against the auth server the hub advertises (hub-url config / PVTR_HUB_URL → discovery → oidc_issuer / oidc_cli_client_id) and store the token so `pvtr publish` can authenticate. In CI, set PVTR_TOKEN instead of logging in.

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
