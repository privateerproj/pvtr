# Managing targets

`pvtr config target` reads and edits the targets in your config without opening
it. It works on the file `pvtr run` would read: `--config`, else `./config.yml`,
else `~/.privateer/config.yml`. Create a first config with `pvtr init`.

## Commands

| Command | Does |
| --- | --- |
| `list` | Shows every target, its plugin, version and policy |
| `show <name>` | Prints one target, with credentials masked |
| `add [name]` | Adds a target |
| `set <name>` | Changes a target's plugin, version, policy or vars |
| `copy <from> <to>` | Copies a target, optionally changing settings |
| `rename <old> <new>` | Renames a target, and the default `target` if it named it |
| `remove <name>` | Removes a target, and the default `target` if it named it |

## Adding a target

```sh
pvtr config target add api --plugin openssf/github-repo \
  --catalog osps-baseline --applicability maturity-1 --var repo=api
```

Or let pvtr ask. It offers the installed plugins and asks for anything the flags
did not give:

```sh
pvtr config target add --interactive
```

## Changing several targets alike

```sh
pvtr config target copy api web --var repo=web
pvtr config target set web --version 0.33.2
pvtr config target set web --clear-version --unset-var debug
```

`--catalog` and `--applicability` replace the whole list.

## Previewing

Every edit accepts `--dry-run`, which prints the change and writes nothing:

```sh
pvtr config target remove web --dry-run
```

## What is preserved

Comments, key order and quoting are kept, as are the file's permissions and a
symlink to it. The YAML encoder may remove blank lines and normalize
indentation.

Some edits are refused and need to be made by hand:

- a config that is not `.yml` or `.yaml`, or holds more than one document
- editing a target that is a YAML alias
- removing a target whose anchor another part of the file uses

## Vars and credentials

`true`, `false` and whole numbers are written unquoted, so plugins read them as
booleans and integers. Anything else is a string.

A value given with `--var` is kept in your shell history. For a token, use
`--interactive` or set `PVTR_VARS_<KEY>` in the environment instead of writing it
to the file. Note that `--interactive` shows what you type.

`show` and `--dry-run` mask values whose name looks like a credential, such as
`token`, `secret`, `password` or `api_key`. This is a safeguard, not a guarantee:
do not paste the output anywhere public without reading it.
