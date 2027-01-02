# Preview and compare assessment plans

Use `pvtr plan` to check which targets, plugins, and policy values your
configuration selects before an assessment. It reads local configuration and
plugin records without starting a plugin, installing anything, or writing
assessment results.

## Preview a target

```sh
pvtr plan --config privateer.yml
pvtr plan --config privateer.yml --target example-repo
pvtr plan --config privateer.yml --target example-repo --json
```

The plan shows the target's plugin and version selection, requested catalogs,
and applicability. With no version pin, the plan uses the SDK's installed
version selection. With no target selection, it shows all configured
targets. An explicit `--target` takes precedence over `PVTR_TARGET` and the
config's target. Catalogs and applicability inherit their respective
top-level lists when the target does not set them.

Known local problems, such as a missing plugin binary or empty policy list,
appear alongside the affected target. If autoinstall would try to install a
missing plugin during a run, the plan reports a warning. The preview covers
configuration and local resolution. The assessment resolves catalog
contents, verifies the binary at execution time, and evaluates requirements.

## Save and compare plans

```sh
pvtr plan --config baseline.yml --json > baseline.json
pvtr plan --config candidate.yml --json > candidate.json
pvtr plan compare baseline.json candidate.json
```

The comparison runs offline and has no config or installed-plugin
requirement. Use the same target selection for both snapshots. A target
present in only one snapshot appears as an addition or removal. To read
one snapshot from a pipe, use `-` in its place:

```sh
pvtr plan --config candidate.yml --json |
  pvtr plan compare baseline.json -
```

For CI, capture the candidate in its own command and check its exit status
before comparing it. A pipeline may report only the comparison's status
unless your shell also checks upstream failures.

### Gate changes in CI

```sh
pvtr plan compare --fail-on change baseline.json candidate.json
pvtr plan compare --fail-on regression --json baseline.json candidate.json
```

By default, a successful comparison exits zero even when it finds changes.
The change gate returns 1 for any difference. The regression gate returns
1 for a new planning error, a changed planning error, or the loss of a
previously healthy target, requested catalog, or applicability value.

Targets are matched by name. Applicability values are treated as a set.
Requested catalog order is significant because it can affect selection.

## Snapshot formats

`pvtr plan --json` emits an array of target plans marked with
`"source": "configuration"`. Target entries can include warnings and errors.
When planning fails before a target can be identified, the command prints a
diagnostic to stderr and exits 4. When only some targets have errors, it
prints the full array before exiting 4. Target vars are omitted.

```json
[
  {
    "target": "example-repo",
    "plugin": "openssf/github-repo",
    "source": "configuration",
    "plan": {
      "target": "example-repo",
      "plugin-version": "1.2.3",
      "requested-catalogs": ["osps-baseline"],
      "applicability": ["maturity-1"]
    }
  }
]
```

The offline comparator also accepts saved evaluation snapshots from
plan-capable tools. Evaluation snapshots can include catalog and requirement
details. Compare two snapshots of the same kind to avoid treating missing
evaluation detail as a change in coverage. In evaluation snapshots, a
requirement that loses its steps, becomes invalid, or falls outside the
configured applicability after being runnable can count as a regression.
Catalog IDs include version suffixes when present, so a versioned ID change
appears as an addition and a removal.

`pvtr plan compare --json` returns a `changes` array and a `regressions`
count. Each change identifies its target and, where available, its catalog,
control, and requirement. Each optional `fields` entry gives the old and
new value:

```json
{
  "changes": [
    {
      "kind": "changed",
      "target": "example-repo",
      "fields": [
        {
          "name": "applicability",
          "before": ["maturity-1", "maturity-2"],
          "after": ["maturity-1"]
        }
      ],
      "regression": true
    }
  ],
  "regressions": 1
}
```

Comparison accepts one JSON array per input with a maximum of 32 MiB. It
returns 4 for unreadable, invalid, or incompatible snapshots and 3 when the
report cannot be written. A gate prints its report before returning 1.
