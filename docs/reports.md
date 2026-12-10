# Reports

`pvtr report` turns the result files of a run into something to read or share.

```sh
pvtr run
pvtr report -o report.html
```

The HTML report is a single file with no external requests. It shows totals,
controls that fail in more than one target, and each target's controls, worst
first. You can filter it by text, result and target.

## Formats

| Format | Use it for | Chosen by |
| --- | --- | --- |
| `html` | Sharing and reading | default, `.html`, `.htm` |
| `markdown` | Pull request comments and CI job summaries | `.md`, `.markdown` |
| `csv` | Spreadsheets: one row per assessment requirement | `.csv` |
| `json` | Other tools | `.json` |

`--format` overrides the choice made from the `--output` file name. Without
`--output` the report is printed.

## Choosing what to include

| Flag | Effect |
| --- | --- |
| `--target <name>` | Report one target |
| `--status <result>` | List only controls with that result; repeatable. Counts still cover every control |
| `--title <text>` | Set the report title |
| `--waivers <file>` | Mark findings covered by a [waiver](waivers.md) as waived or expired |

## Across targets and runs

`--matrix` adds a table of every control against every target, with the controls
that fail in the most targets first. A dash means the control was not part of
that target's run.

```sh
pvtr report -o report.html --matrix
```

`--history` takes an earlier results directory and adds a trend, oldest first.
Repeat it for more points. Keep each run's results by giving it its own
`--write-directory`:

```sh
pvtr run -w results/2026-12-10
pvtr report results/2026-12-10 --history results/2026-12-03 -o report.html
```

The score is the share of passed controls among those that passed, failed or
need review. Not Run and Not Applicable do not move it. Runs are ordered by when
their result files were written, so restoring old files from an archive may need
their modification times preserved.

## In GitHub Actions

```yaml
- run: pvtr run || [ $? -eq 1 ]
- run: pvtr report --format markdown >> "$GITHUB_STEP_SUMMARY"
- run: pvtr report -o report.html
- uses: actions/upload-artifact@v4
  with:
    name: pvtr-report
    path: report.html
```

## Handling

Messages in a report can quote the evaluated target, such as file names or
configuration values. Report files are written readable only by their owner.
Share them as you would the result files.

Every value is escaped for its format: HTML is rendered with Go's
`html/template`, Markdown control characters are escaped, and CSV cells that a
spreadsheet would run as formulas are quoted.

`pvtr report` exits 0 whatever the results are, 4 for an invalid flag, and 3 when it cannot read the
results or the waiver file. To fail a build, use `pvtr waiver check`.
