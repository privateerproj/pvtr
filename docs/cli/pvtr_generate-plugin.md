# pvtr generate-plugin

Generate a new plugin.

## Usage

```text
pvtr generate-plugin [flags]
```

## Flags

```text
      --local-templates string   Path to a directory to use instead of downloading the latest templates
  -g, --organization string      The GitHub organization for the plugin (e.g. 'privateerproj')
  -o, --output-dir string        Pathname for the generated plugin (default "generated-plugin/")
  -n, --service-name string      The name of the service (e.g. 'ECS, AKS, GCS')
  -p, --source-path string       The source file to generate the plugin from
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

- [pvtr](pvtr.md): pvtr root command
- [Command reference](README.md)
