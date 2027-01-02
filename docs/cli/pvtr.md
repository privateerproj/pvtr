# pvtr

Run security and compliance checks with plugins.

## Description

```text
pvtr is a validation framework for security and compliance checks.
It runs plugins against your targets and writes the results to files.
```

```text
Get started:
  pvtr list --installable   see which plugins you can install
  pvtr install <plugin>     install one, e.g. openssf/github-repo
  pvtr verify               check installed plugin digests
  pvtr outdated             see which installed plugins have updates
  pvtr update               install the newest release of installed plugins
  pvtr uninstall <plugin>   remove an installed plugin
  pvtr doctor               check that pvtr is set up to install and run plugins
  pvtr info <plugin>        show a plugin's grc.store releases and signer
  pvtr init                 write a starter config.yml
  pvtr config validate      check the config for problems
  pvtr run -c config.yml    run the plugins listed in your config
```

## Commands

- [pvtr benchmark](pvtr_benchmark.md): Time a plugin's payload retrieval and every step, and print a cost breakdown.
- [pvtr compare](pvtr_compare.md): Compare two runs' results and list the requirements whose result changed.
- [pvtr completion](pvtr_completion.md): Generate the autocompletion script for the specified shell
- [pvtr config](pvtr_config.md): Work with the pvtr config file.
- [pvtr doctor](pvtr_doctor.md): Check that pvtr is set up to install and run plugins.
- [pvtr env](pvtr_env.md): Display runtime environment details.
- [pvtr generate-plugin](pvtr_generate-plugin.md): Generate a new plugin
- [pvtr info](pvtr_info.md): Show a plugin's grc.store releases and signer next to what is installed.
- [pvtr init](pvtr_init.md): Write a starter config file.
- [pvtr install](pvtr_install.md): Install a verified plugin from grc.store, or a local path.
- [pvtr list](pvtr_list.md): Consult the Charts! List all plugins that have been installed.
- [pvtr login](pvtr_login.md): Sign in to grc.store (OIDC device grant) for `pvtr publish`.
- [pvtr logout](pvtr_logout.md): Forget stored grc.store credentials.
- [pvtr outdated](pvtr_outdated.md): Show installed plugins that have a newer version on grc.store.
- [pvtr publish](pvtr_publish.md): Assemble, push, and sync a plugin's OCI index to grc.store.
- [pvtr run](pvtr_run.md): Run plugins that have been specified in the config.
- [pvtr search](pvtr_search.md): Find plugins published on grc.store by name.
- [pvtr uninstall](pvtr_uninstall.md): Remove an installed plugin.
- [pvtr update](pvtr_update.md): Install the newest grc.store release of installed plugins.
- [pvtr verify](pvtr_verify.md): Check installed plugin binaries against the digests recorded at install.
- [pvtr version](pvtr_version.md): Display version details.

## Flags

```text
      --autoinstall[=true|false]              Before a run, install any config-requested plugins that are not yet installed
  -b, --binaries-path string                  Path to the directory where plugins are installed (default "~/.privateer/bin")
  -c, --config string                         Configuration file, JSON or YAML (if omitted, falls back to ./config.yml then ~/.privateer/config.yml; a ./config.yml found through fallback cannot set ai_base_url, autoinstall, binaries-path or hub-url, or turn off require-signed-plugins)
  -h, --help[=true|false]                     Give me a heading! Help for the specified command
      --hub-url string                        grc.store hub base URL; the registry host is discovered from it (default "https://hub.grc.store")
  -l, --loglevel string                       Log level (trace, debug, info, warn, error, off) (default "error")
      --require-signed-plugins[=true|false]   Refuse local installs, and have pvtr run and `pvtr benchmark` refuse plugins that plugins.json does not record as signature-verified. Trusts plugins.json (a hand-edited manifest passes); a first install with no hub-declared identity accepts any valid signer
  -v, --version[=true|false]                  version for pvtr
```
