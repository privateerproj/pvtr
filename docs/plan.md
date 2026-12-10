# Preview and compare assessment plans

Run `pvtr plan` before an assessment to see which catalogs and requirements
each installed plugin would evaluate. The plugin reads its configuration and
catalogs during planning. Assessment loaders, steps, and changes only run
during the assessment itself.

## Preview a target

Use the same configuration file and target selection you would use for a
run:

```sh
pvtr plan --config privateer.yml
pvtr plan --config privateer.yml --target example-repo
pvtr plan --config privateer.yml --target example-repo --json
```

The command honors the normal configuration search and `PVTR_*` overrides.
`--target` selects one target, with an explicit value taking precedence over
the configured default. With no selection, planning uses all configured
targets. Target plugins must already be installed. Planning uses the same
pre-execution binary verification as a run and creates no assessment results
or assessment log files.

The text view names each target and plugin and shows the selected catalogs.
Each requirement has a status:

| Status | What the assessment would do |
| --- | --- |
| `runs` | Execute the listed steps. Their results are decided at run time. |
| `not-applicable` | Skip it because the target's applicability has no overlap. |
| `no-steps` | Report Unknown because a step is missing. |
| `invalid` | Report Failed because the catalog entry is incomplete. |

The plan also shows requested catalogs that were skipped and applicability
values unused by any requirement. These details can expose a mistyped policy
value before the assessment starts.

A plugin built before the SDK added the plan subcommand must be rebuilt
before this command can preview it. Use plugins you trust, since live
planning starts the plugin executable. Comparison of saved JSON works
independently of the installed plugins and configuration.

## Save and compare plans

Save a baseline from a known configuration and a second plan after changing
the policy, plugin version, or target applicability.

```sh
pvtr plan --config baseline.yml --json > baseline.json
pvtr plan --config candidate.yml --json > candidate.json
pvtr plan compare baseline.json candidate.json
```

Use the same target scope for both snapshots. A target present in just one
snapshot appears as an addition or removal, even if the difference was
caused by using `--target` for only one capture. To read one snapshot from a
pipe, use `-` in its place.

```sh
pvtr plan --config candidate.yml --json |
  pvtr plan compare baseline.json -
```

For CI, capture the candidate in its own command and check its exit status
before comparing it. A pipeline may report only the comparison's status
unless your shell also checks upstream failures.

### What counts as a change

Targets are matched by their name, catalogs by their full ID, and
requirements by the combination of control and requirement ID. A new catalog
version with a different ID appears as an addition and a removal. Additions
and removals of whole targets or catalogs are summarized at that level.

The report includes changed applicability, plugin identity, skipped catalogs,
catalog errors, and requirement details. Reordering targets, catalogs, or
requirements in the JSON does not change the report. Applicability and
available catalog lists are treated as sets. Requested catalog order and
step execution order are significant.

### Gate a change in CI

By default, a successful comparison exits zero and prints the report even
when it finds differences.

```sh
pvtr plan compare --fail-on change baseline.json candidate.json
pvtr plan compare --fail-on regression --json baseline.json candidate.json
```

The change gate returns 1 for any difference. The regression gate returns 1
when one of these changes occurs:

- A previously runnable requirement stops being runnable.
- A removed target or catalog contained runnable requirements.
- A new target or catalog contains an error or blocked requirements.
- A new or newly blocked requirement has status `no-steps` or `invalid`.
- A target or catalog gains a planning error, or its error changes.

A changed name, description, or step order remains visible without being
classified as a regression on its own. Review the plan and comparison
alongside the intended policy change.

## Output and exit status

`pvtr plan --json` emits the SDK's array of target plans. A target can contain
a complete plan, a partial plan with an error, or an error explaining why
the plugin could not provide a plan. When planning fails before any
targets are available, the command writes the diagnostic to stderr and may
have no JSON to save.

`pvtr plan compare --json` emits an object containing a `changes` array and a
`regressions` count. Each change identifies its target and, where relevant,
catalog, control, and requirement. The optional `fields` list contains
previous and current values. This is an example of a requirement losing
its registered steps:

```json
{
  "changes": [
    {
      "kind": "changed",
      "target": "example-repo",
      "catalog": "review-policy",
      "control": "review",
      "requirement": "review.1",
      "fields": [
        {
          "name": "status",
          "before": "runs",
          "after": "no-steps"
        }
      ],
      "regression": true
    }
  ],
  "regressions": 1
}
```

Live planning preserves the SDK's exit codes, including status 4 for a
target or plugin planning error. Comparison returns 4 for unreadable or
invalid snapshots and 3 if it cannot deliver the report. It accepts one
JSON array per input with a maximum of 32 MiB. A requested comparison
gate prints its report before returning status 1.
