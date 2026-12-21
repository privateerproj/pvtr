# pvtr results

Summarize the results of the last run.

## Usage

```text
pvtr results [directory] [flags]
```

## Description

Summarize the result files pvtr run wrote: the overall result and the count of controls by result for each target, then the details of each failed control.

Results are read from the given directory, else from write-directory in the config, else from ./evaluation_results. Each target's results are expected at \<directory\>/\<target\>/\<target\>.yaml or .json (output yaml, json or gemara); SARIF files are listed but not summarized.

The command exits with status 1 when any control failed, so it can gate CI; use --fail-on to change which results count as a failure.

## Examples

```text
pvtr results
pvtr results --status all
pvtr results --target my-repo --fail-on needs-review
pvtr results ci-results --json
```

## Flags

```text
      --fail-on string      Exit with status 1 when a control has this result or worse: failed, needs-review, or none (default "failed")
      --json[=true|false]   Print the full summary as JSON
      --status string       Which controls to list in detail: failed, needs-review, not-run, passed, not-applicable, or all (default "failed")
      --target string       Only summarize this target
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
