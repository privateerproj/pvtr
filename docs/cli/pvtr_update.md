# pvtr update

Install the newest grc.store release of installed plugins.

## Usage

```text
pvtr update [<namespace>/<plugin_id>...] [flags]
```

## Description

Install the newest release grc.store publishes for each installed plugin (or only the ones named) that has one. What counts as out of date is the same as for pvtr outdated.

Each release is installed the way pvtr install installs it: the signature, digest chain and the signer identity pinned at first install are all verified. A plugin whose signer identity declared on grc.store no longer matches the pinned one is not attempted: pvtr install still checks such a release against the pin, and update leaves that to you. Verify the rotation with the publisher before re-pinning. Plugins installed with --local, GitHub Releases installs and plugins no longer on grc.store are skipped. One plugin failing does not stop the others.

The old versions stay installed unless --prune is set. --prune removes the versions an update replaced, but keeps any version a target in the config pins with its version key, since pvtr run keeps using a pinned version. Only the active config is read for pins (--config, else ./config.yml, else ~/.privateer/config.yml); versions pinned in other config files are not seen, so pass each one with --config or prune by hand. update refuses to run when the active config cannot be read. Targets that pin an older version are listed after the update.

Exit status: 0 when every plugin is updated or needs nothing, 3 when a plugin could not be checked, installed or pruned (including a changed signer identity) or the manifest cannot be read, or the report cannot be written or flushed. Exit status 4 indicates a usage error such as naming a plugin that is not installed or an unreadable config.

## Examples

```text
pvtr update
pvtr update openssf/github-repo
pvtr update --dry-run --prune   # show what would change
pvtr update --prune
pvtr update --json
```

## Flags

```text
      --dry-run[=true|false]   Show what would be installed and pruned without changing anything
      --json[=true|false]      Print the results as JSON
      --prune[=true|false]     Remove the versions an update replaced, except versions the config pins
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
