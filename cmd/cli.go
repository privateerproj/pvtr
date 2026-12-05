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

	// Match only pvtr's own exitCodeError, not wrapped foreign errors
	// such as *exec.ExitError that also implement ExitCode() int.
	var exitErr *exitCodeError
	isExitCodeError := errors.As(err, &exitErr)

	// Root silences Cobra's automatic printing for NewCLI so execute() owns the
	// output policy centrally without mutating per-command Silence* flags.
	if c.rootCmd.SilenceErrors && (!isExitCodeError || !exitErr.isSilent()) {
		target := executedCmd
		if target == nil {
			target = c.rootCmd
		}
		target.PrintErrln(target.ErrPrefix(), err.Error())
		if isExitCodeError && exitErr.ExitCode() == int(command.BadUsage) {
			target.Println(target.UsageString())
		}
	}

	if isExitCodeError {
		return exitErr.ExitCode()
	}
	return int(command.TestFail)
}

// badUsageArgs wraps a Cobra positional argument validator so any validation
// error exits with command.BadUsage while preserving Cobra's message.
func badUsageArgs(fn cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := fn(cmd, args); err != nil {
			return newBadUsageError(err)
		}
		return nil
	}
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
