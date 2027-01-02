# Tab completion and man pages

pvtr can complete its commands, flags and arguments in bash, zsh, fish and
PowerShell, and every release ships a man page for each command.

Besides command and flag names, completion suggests:

- installed plugins for `pvtr uninstall` and `pvtr verify`
- target names from your config for `--target`
- the accepted values of `--output` and `--loglevel`

Suggestions come only from the plugin manifest and the config file, with no
network requests. `--config` and `--binaries-path` on the line you are typing
are followed. Names holding spaces or shell punctuation are not suggested.

## With the install script

Pass `-c` to install completion for the shell in `$SHELL`:

```bash
/bin/bash -c "$(curl -sSL https://raw.githubusercontent.com/privateerproj/pvtr/main/install.sh)" -- -c
```

The script puts the completion script where the shell looks for it. It never
edits your shell config:

| Shell | Installed to | Loaded by |
| --- | --- | --- |
| bash | `${XDG_DATA_HOME:-~/.local/share}/bash-completion/completions/pvtr` | the bash-completion package, which most distributions and Homebrew's `bash-completion@2` provide |
| zsh | `${ZDOTDIR:-~}/.zfunc/_pvtr` | `compinit`, once that directory is on `fpath` (see below) |
| fish | `${XDG_CONFIG_HOME:-~/.config}/fish/completions/pvtr.fish` | fish itself |

zsh only finds `_pvtr` if its directory is on `fpath` before `compinit` runs.
If your `.zshrc` does not already mention `.zfunc`, the script prints the lines
to add, before any existing `compinit`:

```zsh
fpath=("$HOME/.zfunc" $fpath)
autoload -Uz compinit && compinit
```

Releases that predate the scripts in the archive still work: the installer
asks the installed `pvtr` for the script instead. If neither is available, or
the directory cannot be written, it says so and finishes the install without
completion.

Start a new shell after installing.

## From a release archive

Each archive has a `completions/` directory:

| File | Shell |
| --- | --- |
| `completions/pvtr.bash` | bash |
| `completions/_pvtr` | zsh |
| `completions/pvtr.fish` | fish |
| `completions/pvtr.ps1` | PowerShell |

Copy the one for your shell to the location in the table above. For
PowerShell, add this line to your profile (`$PROFILE`):

```powershell
. /path/to/completions/pvtr.ps1
```

## From pvtr itself

`pvtr completion <shell>` prints the same script, which is useful when pvtr was
built from source:

```bash
source <(pvtr completion bash)
```

Run `pvtr completion <shell> --help` for the steps that make it permanent. The
[command reference](cli/pvtr_completion.md) has the same steps.

## Man pages

Each archive also has a `manpages/` directory with a page per command, such as
`pvtr.1`, `pvtr-run.1` and `pvtr-config-validate.1`. To read one without
installing it:

```bash
man ./manpages/pvtr-run.1
```

To install them for your user, copy them into a `man1` directory on your
`MANPATH`:

```bash
mkdir -p ~/.local/share/man/man1
cp manpages/*.1 ~/.local/share/man/man1/
man pvtr-run
```

The pages hold the same text as `pvtr <command> --help` and the
[command reference](cli/README.md).
