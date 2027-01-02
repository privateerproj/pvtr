# pvtr compare

Compare two runs' results and list the requirements whose result changed.

## Usage

```text
pvtr compare <baseline> <current> [flags]
```

## Description

Compare the results of two pvtr runs, requirement by requirement, and list what changed between them. Each argument is a results directory, such as the write-directory of a run, or a single results file.

A directory holds one folder per target, each with \<target\>.yaml, .yml or .json, the way pvtr run writes them; when a target has more than one, the newest is read. A file can be the yaml or json output (--output yaml or json) or gemara EvaluationLogs (--output gemara). SARIF cannot be compared.

Requirements are matched by target, catalog, control and requirement id, and each lands in one of these groups:

```text
regressed  the result got worse and is now Needs Review, Unknown or Failed,
           or a requirement new in the current run has one of those results
improved   the result was Needs Review, Unknown or Failed and got better
changed    another change, such as Passed to Not Applicable
added      new in the current run, with a result that is not a problem
removed    in the baseline only
```

Results are ranked as gemara ranks them when it aggregates: Failed, then Unknown, Needs Review, Passed, and Not Applicable or Not Run.

Exits with status 1 when a requirement regressed, so the command can gate CI on new failures against a baseline run. --fail-on changed also fails on any other difference, and --fail-on none never fails. A results path that cannot be read exits with status 3.

## Examples

```text
pvtr compare baseline/evaluation_results evaluation_results
pvtr compare old/my-repo/my-repo.yaml new/my-repo/my-repo.yaml
pvtr compare --target my-repo --json baseline current
```

## Flags

```text
      --fail-on string      Exit 1 when: regressed (a requirement got worse), changed (any difference), or none (default "regressed")
      --json[=true|false]   Print the comparison as JSON
      --target string       Only compare this target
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
