# pvtr generate-plugin

Generate a new plugin.

## Usage

```text
pvtr generate-plugin [flags]
```

## Description

Generate the source code for a new plugin from a Gemara control catalog.

--source-path, --service-name and --organization are required. If one is missing, the command exits with status 4.

--source-path is a local file or a URL for the catalog the plugin will assess. The plugin is written to --output-dir (default generated-plugin/).

Unless --local-templates is set, the plugin templates are cloned from github.com/privateerproj/plugin-generator-templates into a privateer-templates folder in the system temp directory, replacing any earlier copy.

After the templates are rendered, it runs go get and go mod tidy in the output directory to bring the plugin's dependencies up to date.

Exits with status 0 on success, 1 if some templates failed to render, and 3 on an I/O, fetch or parse error, or if updating the dependencies fails.

## Examples

```text
pvtr generate-plugin -p catalog.yaml -n ECS -g my-org
pvtr generate-plugin -p catalog.yaml -n ECS -g my-org -o ./my-plugin
pvtr generate-plugin -p catalog.yaml -n ECS -g my-org --local-templates ./templates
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
  -c, --config string                         Configuration file, JSON or YAML (if omitted, falls back to ./config.yml then ~/.privateer/config.yml; a ./config.yml found through fallback cannot set ai_base_url, autoinstall, binaries-path or hub-url, or turn off require-signed-plugins)
  -h, --help[=true|false]                     Give me a heading! Help for the specified command
      --hub-url string                        grc.store hub base URL; the registry host is discovered from it (default "https://hub.grc.store")
  -l, --loglevel string                       Log level (trace, debug, info, warn, error, off) (default "error")
      --require-signed-plugins[=true|false]   Refuse local installs, and have pvtr run and `pvtr benchmark` refuse plugins that plugins.json does not record as signature-verified. Trusts plugins.json (a hand-edited manifest passes); a first install with no hub-declared identity accepts any valid signer
```

## See also

- [pvtr](pvtr.md): Run security and compliance checks with plugins
- [Command reference](README.md)
