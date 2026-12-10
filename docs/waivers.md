# Waivers

A waiver accepts one known finding until a date. `pvtr waiver check` then fails
only on findings that no live waiver covers, so a CI pipeline can keep gating on
new problems while old ones are being fixed.

Waivers never change the results `pvtr run` writes. They are applied when the
results are read.

## Quick start

```sh
pvtr run
pvtr waiver check                # exits 1 while anything is unwaived
pvtr waiver add --target my-repo --control OSPS-AC-01 \
  --reason "tracked in issue 12" --days 30
pvtr waiver check
```

## Starting on a project that already fails

Take a baseline of the current findings, review the file, and commit it:

```sh
pvtr run || [ $? -eq 1 ]
pvtr waiver baseline --reason "existing findings" --days 90
```

From then on the check fails only on new findings. With `--per-requirement` each
failing requirement is waived on its own, so a requirement that starts failing
later in an already waived control is still reported. A baseline never renews an
expired waiver and refuses a corrupted target.

## The waiver file

Waivers are kept in `./waivers.yml`, or the file named by `--file`. Commit it so
that accepting a finding goes through review.

```yaml
version: 1
waivers:
  - id: W-1
    target: my-repo
    control: OSPS-AC-01
    reason: tracked in issue 12
    owner: '@alice'
    created: "2026-12-10"
    expires: "2027-01-09"
```

| Field | Required | Meaning |
| --- | --- | --- |
| `id` | yes | Unique name for the waiver |
| `target` | yes | Target name from the config, or `*` for all targets |
| `control` | yes | Control ID |
| `requirement` | no | Only waive this assessment requirement |
| `reason` | yes | Why the finding is accepted |
| `owner` | no | Who is responsible |
| `created` | no | Date the waiver was added |
| `expires` | yes | Last day it applies, `YYYY-MM-DD` in UTC |

Unknown keys are errors, so a misspelling cannot silently drop a field.

## How findings are matched

- A waiver without `requirement` covers the whole control.
- Waivers with `requirement` cover a control only when together they cover every
  failing requirement in it.
- An expired waiver covers nothing. The finding is reported as `expired`.
- A target left in a corrupted state fails the check even if everything in it is
  waived.

## Commands

| Command | Does |
| --- | --- |
| `pvtr waiver add` | Adds a waiver. Needs `--expires` or `--days` |
| `pvtr waiver baseline [directory]` | Waives every unwaived finding of a run |
| `pvtr waiver list` | Lists waivers and whether they are still active |
| `pvtr waiver remove <id>...` | Removes waivers |
| `pvtr waiver prune` | Removes expired waivers; `--dry-run` previews |
| `pvtr waiver check [directory]` | Applies waivers to the last run |

## Using it in CI

`pvtr run` exits 1 when a control fails, so let the check decide the outcome:

```sh
pvtr run || [ $? -eq 1 ]
pvtr waiver check
```

| Exit code | Meaning |
| --- | --- |
| 0 | Every finding is waived, or there are none |
| 1 | A finding is unwaived, a waiver expired, or a target is corrupted |
| 3 | The results or the waiver file could not be read |
| 4 | A flag or argument is invalid |

`check` reads `yaml`, `json` and `gemara` output. SARIF has no control results,
so a SARIF-only run is an error rather than a pass.

`--fail-on needs-review` also requires waivers for controls that need review.
`--max-days` fails the check when any waiver runs further ahead than your policy
allows. `--warn-days` sets how early to warn about waivers that are about to expire.
