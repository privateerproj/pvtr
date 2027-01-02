# pvtr config validate

Check the config file for problems before running it.

## Usage

```text
pvtr config validate [flags]
```

## Description

Check the config file that pvtr run would use, and report every problem found instead of stopping at the first one. It does not run any plugin.

Errors are problems that stop or break a run: a config file that is missing or cannot be parsed, no targets, targets whose names differ only in case, a target without a plugin, a setting such as write or require-signed-plugins that is not true or false, a plugin that is not installed or whose binary is missing, has no execute permission on Unix, or no longer matches the digest recorded when it was installed, an empty policy, a policy written as one comma-separated string, an unknown output, an invalid hub-url, a concurrency that is not a non-negative integer, a write-directory pvtr run cannot write results to, or a value still left as a \<placeholder\>. Warnings are worth fixing but do not stop a run, such as the legacy services key, an unknown loglevel, an empty write-directory, a key in a target or policy that pvtr does not read (with the known key it looks like), or a missing plugin that autoinstall will install. With autoinstall on, a missing plugin is still an error when the installer would refuse it before reaching grc.store: a coordinate it does not accept (a bare name, or the reserved local/ and catalogs/ namespaces), a plugins.json it cannot read, or a plugin already in plugins.json that require-signed-plugins refuses, since autoinstall never replaces an installed plugin.

The config is read the same way as for pvtr run: --config, else ./config.yml, else ~/.privateer/config.yml, with PVTR_\* environment variables applied on top. A var left as a \<placeholder\> passes when PVTR_VARS_\<KEY\> or PVTR_TARGETS_\<TARGET\>_VARS_\<KEY\> sets it. Without --target, the target comes from PVTR_TARGET or the config's target key, as for pvtr run; when none is set, every target is checked. Exits with status 1 when there are errors.

## Examples

```text
pvtr config validate
pvtr config validate -c ci/config.yml
pvtr config validate --target my-repo
```

## Flags

```text
      --target string   Only check this target (and the config as a whole)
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

- [pvtr config](pvtr_config.md): Work with the pvtr config file.
- [Command reference](README.md)
