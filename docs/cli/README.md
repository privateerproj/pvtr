# pvtr command reference

These pages are generated from pvtr's commands by `make docs`. Edit the command's help text in `cmd/`, not these files.

Run `pvtr <command> --help` for the same text in a terminal.

| Command | Description |
| --- | --- |
| [pvtr](pvtr.md) | Run security and compliance checks with plugins |
| [pvtr benchmark](pvtr_benchmark.md) | Time a plugin's payload retrieval and every step, and print a cost breakdown. |
| [pvtr completion](pvtr_completion.md) | Generate the autocompletion script for the specified shell |
| [pvtr completion bash](pvtr_completion_bash.md) | Generate the autocompletion script for bash |
| [pvtr completion fish](pvtr_completion_fish.md) | Generate the autocompletion script for fish |
| [pvtr completion powershell](pvtr_completion_powershell.md) | Generate the autocompletion script for powershell |
| [pvtr completion zsh](pvtr_completion_zsh.md) | Generate the autocompletion script for zsh |
| [pvtr config](pvtr_config.md) | Work with the pvtr config file. |
| [pvtr config validate](pvtr_config_validate.md) | Check the config file for problems before running it. |
| [pvtr doctor](pvtr_doctor.md) | Check that pvtr is set up to install and run plugins. |
| [pvtr env](pvtr_env.md) | Display runtime environment details. |
| [pvtr generate-plugin](pvtr_generate-plugin.md) | Generate a new plugin |
| [pvtr info](pvtr_info.md) | Show a plugin's grc.store releases and signer next to what is installed. |
| [pvtr init](pvtr_init.md) | Write a starter config file. |
| [pvtr install](pvtr_install.md) | Install a verified plugin from grc.store, or a local path. |
| [pvtr list](pvtr_list.md) | Consult the Charts! List all plugins that have been installed. |
| [pvtr login](pvtr_login.md) | Sign in to grc.store (OIDC device grant) for `pvtr publish`. |
| [pvtr logout](pvtr_logout.md) | Forget stored grc.store credentials. |
| [pvtr outdated](pvtr_outdated.md) | Show installed plugins that have a newer version on grc.store. |
| [pvtr plan](pvtr_plan.md) | Preview configured assessment targets and requested policy |
| [pvtr plan compare](pvtr_plan_compare.md) | Compare two saved plan JSON files |
| [pvtr publish](pvtr_publish.md) | Assemble, push, and sync a plugin's OCI index to grc.store. |
| [pvtr run](pvtr_run.md) | Run plugins that have been specified in the config. |
| [pvtr search](pvtr_search.md) | Find plugins published on grc.store by name. |
| [pvtr uninstall](pvtr_uninstall.md) | Remove an installed plugin. |
| [pvtr update](pvtr_update.md) | Install the newest grc.store release of installed plugins. |
| [pvtr verify](pvtr_verify.md) | Check installed plugin binaries against the digests recorded at install. |
| [pvtr version](pvtr_version.md) | Display version details. |
