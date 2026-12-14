package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/command/harness"
)

func TestInfoCmd_Shape(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInfoCmd()

	cmd, _, err := c.rootCmd.Find([]string{"info"})
	if err != nil {
		t.Fatalf("expected to find info command: %v", err)
	}
	if cmd.Name() != "info" {
		t.Fatalf("info resolved to %q, want the SDK's info command", cmd.Name())
	}
	if !strings.Contains(cmd.Short, "grc.store") {
		t.Errorf("unexpected short help: %q", cmd.Short)
	}
	if cmd.Flags().Lookup("json") == nil {
		t.Error("expected --json flag")
	}
}

func TestInfoCmd_MissingArgIsBadUsage(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInfoCmd()

	c.rootCmd.SetArgs([]string{"info"})
	err := c.rootCmd.Execute()
	if got := harness.ExitCode(err); got != harness.BadUsage {
		t.Fatalf("exit code = %d, want %d (BadUsage); err = %v", got, harness.BadUsage, err)
	}
}
