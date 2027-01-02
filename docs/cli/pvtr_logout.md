# pvtr logout

Forget stored grc.store credentials.

## Usage

```text
pvtr logout [flags]
```

## Description

Forget the credentials `pvtr login` stored for the issuer the hub advertises (hub-url config / PVTR_HUB_URL → discovery → oidc_issuer). This needs the hub: when it cannot be reached, or advertises no issuer, nothing is removed and logout fails.

With --all, every stored pvtr credential is forgotten without contacting the hub, for example to drop a leaked token while the hub is down.

Either way the tokens are only deleted from this machine. They are not revoked, so a leaked refresh token stays valid at the identity provider until it expires or is revoked there.

## Flags

```text
      --all[=true|false]   Forget every stored pvtr credential, without contacting the hub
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
