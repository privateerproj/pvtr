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
	}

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

// Root returns the root command with every subcommand registered, for tools
// that read the command tree, such as the CLI reference generator.
func (c *CLI) Root() *cobra.Command {
	return c.rootCmd
}

// Execute runs the root command. This is called by main.main().
func (c *CLI) Execute() {
	if code := c.execute(); code != 0 {
		os.Exit(code)
	}
}

func (c *CLI) execute() int {
	if err := c.rootCmd.Execute(); err != nil {
		// Match only pvtr's own internalError, not wrapped foreign errors
		// such as *exec.ExitError that also implement ExitCode() int.
		var ie *internalError
		if errors.As(err, &ie) {
			return ie.ExitCode()
		}
		return int(command.TestFail)
	}
	return int(command.TestPass)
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
