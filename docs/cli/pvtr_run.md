# pvtr run

Run plugins that have been specified in the config.

## Usage

```text
pvtr run [flags]
```

## Description

Run every target in the config with the plugin it names.

```text
pvtr reads the file passed with -c, or ./config.yml, or ~/.privateer/config.yml.
Results are written to evaluation_results/<target>/ (change it with -w), with the run log next to them.
A run waits for another pvtr run that is still writing to the same results.
```

```text
pvtr logs at error level by default, so a run where every check passes prints nothing.
Use -l info to see each check as it runs.
```

## Flags

```text
      --concurrency int                Max plugins to run in parallel; 0 means one per CPU; capped at 100 or the CPU count, whichever is larger; must not be negative (default 1)
      --include-payload[=true|false]   Include the raw evaluated payload in results output (large; useful for tracing)
  -o, --output string                  Output format for results: yaml, json, sarif, or gemara (default "yaml")
  -s, --service string                 Named service to execute from the config (alias for --target)
      --silent[=true|false]            Only show essential log information
      --target string                  Named target to execute from the config
  -t, --test-suites string             Named set of test sets to execute from the plugin (default "default")
      --write[=true|false]             Keep all of the detailed result outputs in a file. Disabling does not disable log files (default true)
  -w, --write-directory string         Directory to write evaluation results to (default "evaluation_results")
```

## Flags inherited from parent commands

```text
      --autoinstall[=true|false]              Before a run, install any config-requested plugins that are not yet installed
  -b, --binaries-path string                  Path to the directory where plugins are installed (default "~/.privateer/bin")
  -c, --config string                         Configuration file, JSON or YAML (if omitted, falls back to ./config.yml then ~/.privateer/config.yml)
  -h, --help[=true|false]                     Give me a heading! Help for the specified command
      --hub-url string                        grc.store hub base URL; the registry host is discovered from it (default "https://hub.grc.store")
  -l, --loglevel string                       Log level (trace, debug, info, warn, error, off) (default "error")
      --require-signed-plugins[=true|false]   Refuse local installs, and have pvtr run and `pvtr benchmark` refuse plugins that plugins.json does not record as signature-verified. Trusts plugins.json (a hand-edited manifest passes); a first install with no hub-declared identity accepts any valid signer
```

## See also

- [pvtr](pvtr.md): Run security and compliance checks with plugins
- [Command reference](README.md)
