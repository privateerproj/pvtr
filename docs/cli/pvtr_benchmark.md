# pvtr benchmark

Time a plugin's payload retrieval and every step, and print a cost breakdown.

## Usage

```text
pvtr benchmark <plugin-binary> [flags]
```

## Description

Run a plugin once with benchmark instrumentation enabled and print a breakdown of where the time went: payload retrieval (the loader) separately from each individual assessment step, using monotonic sub-millisecond durations.

Takes the path to a compiled plugin binary — the plugin runs as a separate process, so build it first (`make build`, or `go build -o \<name\> .`) and pass the resulting executable. The named --target (or its legacy alias --service) must exist in the config file so the plugin has its vars, catalogs, and applicability. With --json, the report goes to stdout and plugin console output goes to stderr.

## Flags

```text
      --json[=true|false]           Emit the machine-readable benchmark report as JSON (for diffing runs in CI)
      --payload-only[=true|false]   Stop after payload retrieval and time only the loader (skip assessment steps)
  -s, --service string              Named service from the config to evaluate (alias for --target)
      --target string               Named target from the config to evaluate (required)
  -w, --write-directory string      Directory for the run's results and report (default: a temp directory)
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
