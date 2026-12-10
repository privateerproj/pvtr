// Package cmd provides the command-line interface for pvtr.
// It defines the root command and all subcommands, handles configuration,
// and manages the execution flow of the application.
package cmd

import (
	"errors"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
)

// CLI holds the shared dependencies for all pvtr commands.
type CLI struct {
	buildVersion       string
	buildGitCommitHash string
	buildTime          string

	logger  hclog.Logger
	writer  *tabwriter.Writer
	rootCmd *cobra.Command
}

// NewCLI creates a CLI instance with the given build metadata
// and registers all subcommands.
func NewCLI(version, commitHash, builtAt string) *CLI {
	c := &CLI{
		buildVersion:       version,
		buildGitCommitHash: commitHash,
		buildTime:          builtAt,
		logger:             hclog.NewNullLogger(),
		writer:             tabwriter.NewWriter(os.Stdout, 1, 1, 1, ' ', 0),
	}

	c.rootCmd = &cobra.Command{
		Use:              "pvtr",
		Short:            "pvtr root command",
		PersistentPreRun: c.persistentPreRun,
		SilenceErrors:    true,
		SilenceUsage:     true,
	}
	c.rootCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return newBadUsageError(err)
	})

	command.SetBase(c.rootCmd)
	harness.SetHarnessFlags(c.rootCmd)
	c.rootCmd.PersistentFlags().StringP("binaries-path", "b", defaultBinariesPath(), "Path to the directory where plugins are installed")
	_ = viper.BindPFlag("binaries-path", c.rootCmd.PersistentFlags().Lookup("binaries-path"))

	c.addRunCmd()
	c.addEnvCmd()
	c.addInitCmd()
	c.addVersionCmd()
	c.addListCmd()
	c.addConfigCmd()
	c.addGenPluginCmd()
	c.addInstallCmd()
	c.addPublishCmd()
	c.addLoginCmds()
	c.addBenchmarkCmd()
	c.addDoctorCmd()
	c.rootCmd.InitDefaultHelpCmd()
	c.rootCmd.InitDefaultCompletionCmd()
	wrapCompletionOutput(c.rootCmd)
	wrapCommandArgs(c.rootCmd)

	return c
}

// Execute runs the root command and exits with the resulting status code.
// This is called by main.main().
func (c *CLI) Execute() {
	if code := c.execute(); code != 0 {
		os.Exit(code)
	}
}

func (c *CLI) execute() int {
	executedCmd, err := c.rootCmd.ExecuteC()
	if err == nil {
		return int(command.TestPass)
	}

	// Match only pvtr's exitCodeError, the SDK's harness.ExitCodeError, or
	// Cobra command/flag validation failures—not foreign errors such as
	// *exec.ExitError that also implement ExitCode() int.
	var exitErr *exitCodeError
	var sdkExitErr *harness.ExitCodeError
	var code int
	var silent, printUsage bool

	switch {
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
		silent = exitErr.isSilent()
		printUsage = code == int(command.BadUsage) && !silent
	case errors.As(err, &sdkExitErr):
		code = harness.ExitCode(err)
		printUsage = code == int(command.BadUsage) && (executedCmd == nil || !executedCmd.SilenceUsage)
	case isRootLookupError(executedCmd, c.rootCmd):
		code = int(command.BadUsage)
		printUsage = true
	default:
		code = int(command.TestFail)
	}

	// Root silences Cobra's automatic printing for NewCLI so execute() owns the
	// output policy centrally without mutating per-command Silence* flags.
	if c.rootCmd.SilenceErrors && !silent {
		target := executedCmd
		if target == nil {
			target = c.rootCmd
		}
		target.PrintErrln(target.ErrPrefix(), err.Error())
		if printUsage {
			target.Println(target.UsageString())
		}
	}

	return code
}

// wrapCompletionOutput rebinds Cobra's default completion shell subcommands
// to resolve cmd.OutOrStdout() at execution time rather than keeping the
// writer captured when InitDefaultCompletionCmd runs during NewCLI.
func wrapCompletionOutput(root *cobra.Command) {
	var compCmd *cobra.Command
	for _, sub := range root.Commands() {
		if sub.Name() == "completion" {
			compCmd = sub
			break
		}
	}
	if compCmd == nil {
		return
	}

	generators := map[string]func(*cobra.Command, bool) error{
		"bash": func(c *cobra.Command, noDesc bool) error {
			return c.Root().GenBashCompletionV2(c.OutOrStdout(), !noDesc)
		},
		"zsh": func(c *cobra.Command, noDesc bool) error {
			if noDesc {
				return c.Root().GenZshCompletionNoDesc(c.OutOrStdout())
			}
			return c.Root().GenZshCompletion(c.OutOrStdout())
		},
		"fish": func(c *cobra.Command, noDesc bool) error {
			return c.Root().GenFishCompletion(c.OutOrStdout(), !noDesc)
		},
		"powershell": func(c *cobra.Command, noDesc bool) error {
			if noDesc {
				return c.Root().GenPowerShellCompletion(c.OutOrStdout())
			}
			return c.Root().GenPowerShellCompletionWithDesc(c.OutOrStdout())
		},
	}

	for _, sub := range compCmd.Commands() {
		gen, ok := generators[sub.Name()]
		if !ok {
			continue
		}
		sub.RunE = func(cmd *cobra.Command, _ []string) error {
			noDesc, _ := cmd.Flags().GetBool("no-descriptions")
			return gen(cmd, noDesc)
		}
	}
}

// wrapCommandArgs recursively wraps every registered subcommand's Args
// validator with badUsageArgs and chains PreRunE validation on runnable
// commands so required-flag and flag-group errors exit with command.BadUsage.
func wrapCommandArgs(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		wrapCommandValidation(sub)
		wrapCommandArgs(sub)
	}
}

func wrapCommandValidation(cmd *cobra.Command) {
	if cmd.Args != nil {
		cmd.Args = badUsageArgs(cmd.Args)
	}
	if !cmd.Runnable() {
		return
	}

	origPreRun := cmd.PreRun
	origPreRunE := cmd.PreRunE
	// Cobra ignores PreRun once PreRunE is set, so preserve PreRun inside PreRunE
	// and clear it before attaching validation.
	cmd.PreRun = nil
	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		if origPreRunE != nil {
			if err := origPreRunE(c, args); err != nil {
				return err
			}
		} else if origPreRun != nil {
			origPreRun(c, args)
		}
		if err := c.ValidateRequiredFlags(); err != nil {
			return newBadUsageError(err)
		}
		if err := c.ValidateFlagGroups(); err != nil {
			return newBadUsageError(err)
		}
		return nil
	}
}

// badUsageArgs wraps a Cobra positional argument validator so any validation
// error exits with command.BadUsage while preserving Cobra's message.
func badUsageArgs(fn cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := fn(cmd, args); err != nil {
			var sdkErr *harness.ExitCodeError
			if errors.As(err, &sdkErr) {
				return err
			}
			return newBadUsageError(err)
		}
		return nil
	}
}

// isRootLookupError reports whether err came from Cobra failing to match a
// subcommand on the non-runnable root command (e.g. `pvtr foo`).
func isRootLookupError(executedCmd, rootCmd *cobra.Command) bool {
	return executedCmd == rootCmd && !rootCmd.Runnable()
}

// setupCloseHandler creates a signal listener on a new goroutine which will notify
// the program if it receives an interrupt from the OS (SIGINT or SIGTERM).
// Shared across subcommands that perform long-running or interruptible work.
func (c *CLI) setupCloseHandler() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ch
		c.logger.Error("Execution was aborted by user")
		os.Exit(int(command.Aborted))
	}()
}

// persistentPreRun initializes the logger and writer for use by all commands.
func (c *CLI) persistentPreRun(cmd *cobra.Command, args []string) {
	cfg := config.NewConfig(nil)
	c.logger = cfg.Logger

	if cmd != nil {
		c.writer = tabwriter.NewWriter(cmd.OutOrStdout(), 1, 1, 1, ' ', 0)
	} else if c.writer == nil {
		c.writer = tabwriter.NewWriter(os.Stdout, 1, 1, 1, ' ', 0)
	}
	command.ReadConfig()
}

// defaultBinariesPath returns the default path where plugins are installed.
// It constructs a path in the user's home directory under .privateer/bin.
// If the home directory cannot be determined, it falls back to a relative
// path (./.privateer/bin) and logs a warning.
func defaultBinariesPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Printf("Warning: could not determine home directory: %v", err)
		return filepath.Join(".", ".privateer", "bin")
	}
	return filepath.Join(home, ".privateer", "bin")
}
