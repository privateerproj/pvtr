// Package cmd provides the command-line interface for pvtr.
// It defines the root command and all subcommands, handles configuration,
// and manages the execution flow of the application.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
)

// CLI holds the shared dependencies for all pvtr commands.
type CLI struct {
	buildVersion       string
	buildGitCommitHash string
	buildTime          string

	logger    hclog.Logger
	writer    *tabwriter.Writer
	rootCmd   *cobra.Command
	configErr error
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
		Use:   "pvtr",
		Short: "Run security and compliance checks with plugins",
		Long: `pvtr is a validation framework for security and compliance checks.
It runs plugins against your targets and writes the results to files.

Get started:
  pvtr list --installable   see which plugins you can install
  pvtr install <plugin>     install one, e.g. openssf/github-repo
  pvtr verify               check installed plugin digests
  pvtr outdated             see which installed plugins have updates
  pvtr update               install the newest release of installed plugins
  pvtr uninstall <plugin>   remove an installed plugin
  pvtr doctor               check that pvtr is set up to install and run plugins
  pvtr info <plugin>        show a plugin's grc.store releases and signer
  pvtr init                 write a starter config.yml
  pvtr config validate      check the config for problems
  pvtr run -c config.yml    run the plugins listed in your config`,
		PersistentPreRun: c.persistentPreRun,
		SilenceErrors:    true,
		SilenceUsage:     true,
	}
	// Conventional `pvtr --version`; the version subcommand keeps the detailed
	// output. Cobra handles the flag before PersistentPreRun, so it works even
	// when no config can be loaded.
	c.rootCmd.Version = version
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
	c.addSearchCmd()
	c.addConfigCmd()
	c.addGenPluginCmd()
	c.addInstallCmd()
	c.addUninstallCmd()
	c.addVerifyCmd()
	c.addOutdatedCmd()
	c.addUpdateCmd()
	c.addInfoCmd()
	c.addPublishCmd()
	c.addResultsCmd()
	c.addLoginCmds()
	c.addBenchmarkCmd()
	c.addDoctorCmd()
	c.rootCmd.InitDefaultHelpCmd()
	c.rootCmd.InitDefaultCompletionCmd()
	c.addValueCompletions()
	checkHelpAndCompletionArgs(c.rootCmd)
	wrapCommandArgs(c.rootCmd)

	return c
}

// Root returns the root command with every subcommand registered, for tools
// that read the command tree, such as the CLI reference generator.
func (c *CLI) Root() *cobra.Command {
	return c.rootCmd
}

// signalContext returns a context cancelled on SIGINT/SIGTERM and restores
// default OS signal handling on the first signal so a second signal terminates
// the process immediately.
func signalContext() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	stopAfter := context.AfterFunc(ctx, stop)
	return ctx, func() {
		stopAfter()
		stop()
	}
}

// Execute runs the root command with a signal-cancelled context and exits with the resulting status code.
// This is called by main.main().
func (c *CLI) Execute() {
	if code := c.execute(); code != 0 {
		os.Exit(code)
	}
}

func (c *CLI) execute() int {
	return c.executeWithArgs(os.Args[1:])
}

func (c *CLI) shouldUseSignalContext(args []string) bool {
	// Skip NotifyContext for `benchmark` until the SDK threads ctx through it;
	// otherwise the first Ctrl-C cancels a context benchmark never reads.
	resolved, _, err := c.rootCmd.Find(args)
	return err != nil || resolved == nil || resolved.Name() != "benchmark"
}

func (c *CLI) executeWithArgs(args []string) int {
	if !c.shouldUseSignalContext(args) {
		return c.executeWithContext(context.Background())
	}
	ctx, stop := signalContext()
	defer stop()
	return c.executeWithContext(ctx)
}

func (c *CLI) executeWithContext(ctx context.Context) int {
	executedCmd, err := c.rootCmd.ExecuteContextC(ctx)
	if errors.Is(ctx.Err(), context.Canceled) {
		return int(command.Aborted)
	}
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
		printUsage = code == int(command.BadUsage) && !silent && !exitErr.hideUsage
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

// checkHelpAndCompletionArgs makes cobra's help and completion commands
// reject what they cannot handle, so that, once wrapCommandArgs wraps them,
// `pvtr help <unknown>` and `pvtr completion <unknown shell>` exit with
// command.BadUsage like any other command given an argument it does not take.
//
// cobra's help command prints "Unknown help topic" for a command it cannot
// find and returns no error, and shows the closest command's help when the
// path goes on past it. Here every word must name a command, and anything else
// gets the error cobra gives a command line. Its completion command has no
// Run, and cobra
// prints the help of a command that cannot run without checking its
// arguments, so an unsupported shell printed the help to stdout and exited 0.
// A RunE that prints the help, as pvtr config has, lets cobra check them.
func checkHelpAndCompletionArgs(root *cobra.Command) {
	for _, sub := range root.Commands() {
		switch sub.Name() {
		case "help":
			sub.Args = func(cmd *cobra.Command, args []string) error {
				found, rest, err := cmd.Root().Find(args)
				if err != nil {
					return err
				}
				if found == nil {
					return fmt.Errorf("unknown help topic %q", strings.Join(args, " "))
				}
				if len(rest) > 0 {
					return fmt.Errorf("unknown command %q for %q", rest[0], found.CommandPath())
				}
				return nil
			}
		case "completion":
			if !sub.Runnable() {
				sub.RunE = func(cmd *cobra.Command, _ []string) error {
					return cmd.Help()
				}
			}
		}
	}
}

// isRootLookupError reports whether err came from Cobra failing to match a
// subcommand on the non-runnable root command (e.g. `pvtr foo`).
func isRootLookupError(executedCmd, rootCmd *cobra.Command) bool {
	return executedCmd == rootCmd && !rootCmd.Runnable()
}

// setupCloseHandler creates a signal listener on a new goroutine which will notify
// the program if it receives an interrupt from the OS (SIGINT or SIGTERM).
// It returns a cleanup function that stops signal notifications and terminates
// the listener goroutine.
// Shared across subcommands that perform long-running or interruptible work.
func (c *CLI) setupCloseHandler() func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-ch:
			c.logger.Error("Execution was aborted by user")
			os.Exit(int(command.Aborted))
		case <-done:
		}
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			signal.Stop(ch)
			close(done)
		})
	}
}

// persistentPreRun initializes the logger and writer for use by all commands.
func (c *CLI) persistentPreRun(cmd *cobra.Command, args []string) {
	command.ReadConfig()
	c.configErr = checkConfigRead()

	loglevel := viper.GetString("loglevel")
	if loglevel == "" {
		loglevel = "Error"
	}
	// pvtr logs to stderr only, and does not get its logger from
	// config.NewConfig: on a run scoped to one target, that opens and
	// truncates the target's log file, <write-directory>/<target>/<target>.log,
	// which the plugin then opens and truncates for itself. pvtr went on
	// writing at its own offset in it, over the plugin's lines.
	c.logger = hclog.New(&hclog.LoggerOptions{
		Level: hclog.LevelFromString(loglevel),
		// A run logs as JSON when its results are JSON, as before.
		JSONFormat: cmd != nil && cmd.Name() == "run" && runOutputIsJSON(),
		Output:     os.Stderr,
	})
	log.SetOutput(c.logger.StandardWriter(&hclog.StandardLoggerOptions{
		InferLevels:              false,
		InferLevelsWithTimestamp: false,
	}))

	if cmd != nil {
		c.writer = tabwriter.NewWriter(cmd.OutOrStdout(), 1, 1, 1, ' ', 0)
	} else if c.writer == nil {
		c.writer = tabwriter.NewWriter(os.Stdout, 1, 1, 1, ' ', 0)
	}
}

// runOutputIsJSON reports whether a run writes its results as JSON, the case
// in which config.NewConfig, which pvtr run used to get its logger from, sets
// the logger to JSON.
func runOutputIsJSON() bool {
	return strings.ToLower(strings.TrimSpace(viper.GetString("output"))) == "json"
}

// checkConfigRead checks Viper's active config source after command.ReadConfig()
// because the SDK logs and swallows read/parse errors. Missing default config
// files (when --config is omitted) are ignored; explicit --config errors and
// parse errors are returned so `run` can fail fast with BadUsage.
func checkConfigRead() error {
	if err := viper.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if errors.As(err, &notFound) && viper.GetString("config") == "" {
			return nil
		}
		if cfgFile := viper.ConfigFileUsed(); cfgFile != "" && !strings.Contains(err.Error(), cfgFile) {
			return fmt.Errorf("%s: %w", cfgFile, err)
		}
		return err
	}
	return nil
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
