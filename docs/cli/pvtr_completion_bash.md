# pvtr completion bash

Generate the autocompletion script for bash.

## Usage

```text
pvtr completion bash
```

## Description

Generate the autocompletion script for the bash shell.

This script depends on the 'bash-completion' package. If it is not installed already, you can install it via your OS's package manager.

To load completions in your current shell session:

```text
source <(pvtr completion bash)
```

To load completions for every new session, execute once:

Linux:

```text
pvtr completion bash > /etc/bash_completion.d/pvtr
```

macOS:

```text
pvtr completion bash > $(brew --prefix)/etc/bash_completion.d/pvtr
```

You will need to start a new shell for this setup to take effect.

## Flags

```text
      --no-descriptions[=true|false]   disable completion descriptions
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

- [pvtr completion](pvtr_completion.md): Generate the autocompletion script for the specified shell
- [Command reference](README.md)
