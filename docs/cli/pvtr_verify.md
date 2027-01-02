# pvtr verify

Check installed plugin binaries against the digests recorded at install.

## Usage

```text
pvtr verify [<plugin>[@<version>]...] [flags]
```

## Description

Check every installed plugin (or only the ones named) with the check pvtr run makes just before it starts one: the binary must be on disk and match the sha256 digest recorded in plugins.json at install. With require-signed-plugins on, unsigned installs and installs without a recorded digest are refused as well. verify also requires each binary to be inside binaries-path, symlinks included, which pvtr run does not check. Nothing is run or changed.

Use it as a CI step before pvtr run to fail early on a modified or missing plugin. It exits non-zero when any plugin is modified, missing, refused or cannot be checked. A plugin installed by an older pvtr has no recorded digest; it is reported as unrecorded and does not fail the check unless require-signed-plugins is on.

The digests are read from plugins.json next to the binaries, so this catches accidental or out-of-band changes to a binary, not someone who can also rewrite plugins.json. Keep binaries-path writable only by the user running pvtr.

## Examples

```text
pvtr verify
pvtr verify openssf/github-repo
pvtr verify openssf/github-repo@0.33.2 --json
pvtr verify --require-signed-plugins
```

## Flags

```text
      --json[=true|false]   Print the results as JSON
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
