# pvtr results

Summarize the results of the last run.

## Usage

```text
pvtr results [directory] [flags]
```

## Description

Summarize the result files pvtr run wrote: the overall result and the count of controls by result for each target, then the details of each control that fails the --fail-on gate.

Results are read from the given directory, else from write-directory in the config, else from ./evaluation_results. Each target's results are expected at \<directory\>/\<target\>/\<target\>.yaml or .json (output yaml, json or gemara); SARIF files are listed but not summarized.

The exit status is the one pvtr run uses, so a CI gate can tell the outcomes apart: 1 when a control has a result --fail-on counts as a failure; 3 when the report cannot be written; 4 for an invalid --status or --fail-on, a results directory or target that is missing, a result file that cannot be read, or a target with no results to summarize (a SARIF file, or a run that wrote none); 5 when the results show nothing was evaluated (every control or suite Not Run), which --fail-on none turns off.

## Examples

```text
pvtr results
pvtr results --status all
pvtr results --target my-repo --fail-on failed
pvtr results ci-results --json
```

## Flags

```text
      --fail-on string      Exit with status 1 when a control has this result or worse: needs-review, failed, or none (default "needs-review")
      --json[=true|false]   Print the full summary as JSON
      --status string       Which controls to list in detail: failed, needs-review, not-run, passed, not-applicable, or all (default: the controls --fail-on counts)
      --target string       Only summarize this target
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
