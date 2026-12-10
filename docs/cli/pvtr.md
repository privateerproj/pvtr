# pvtr

pvtr root command.

## Commands

- [pvtr benchmark](pvtr_benchmark.md): Time a plugin's payload retrieval and every step, and print a cost breakdown.
- [pvtr completion](pvtr_completion.md): Generate the autocompletion script for the specified shell
- [pvtr config](pvtr_config.md): Work with the pvtr config file.
- [pvtr doctor](pvtr_doctor.md): Check that pvtr is set up to install and run plugins.
- [pvtr env](pvtr_env.md): Display runtime environment details.
- [pvtr generate-plugin](pvtr_generate-plugin.md): Generate a new plugin
- [pvtr init](pvtr_init.md): Write a starter config file.
- [pvtr install](pvtr_install.md): Install a verified plugin from grc.store, or a local path.
- [pvtr list](pvtr_list.md): Consult the Charts! List all plugins that have been installed.
- [pvtr login](pvtr_login.md): Sign in to grc.store (OIDC device grant) for `pvtr publish`.
- [pvtr logout](pvtr_logout.md): Forget stored grc.store credentials.
- [pvtr publish](pvtr_publish.md): Assemble, push, and sync a plugin's OCI index to grc.store.
- [pvtr run](pvtr_run.md): Run plugins that have been specified in the config.
- [pvtr version](pvtr_version.md): Display version details.

## Flags

```text
      --autoinstall[=true|false]              Before a run, install any config-requested plugins that are not yet installed
  -b, --binaries-path string                  Path to the directory where plugins are installed (default "~/.privateer/bin")
  -c, --config string                         Configuration file, JSON or YAML (if omitted, falls back to ./config.yml then ~/.privateer/config.yml)
  -h, --help[=true|false]                     Give me a heading! Help for the specified command
      --hub-url string                        grc.store hub base URL; the registry host is discovered from it (default "https://hub.grc.store")
  -l, --loglevel string                       Log level (trace, debug, info, warn, error, off) (default "error")
      --require-signed-plugins[=true|false]   Refuse local installs, and have pvtr run and `pvtr benchmark` refuse plugins that plugins.json does not record as signature-verified. Trusts plugins.json (a hand-edited manifest passes); a first install with no hub-declared identity accepts any valid signer
```
