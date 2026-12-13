package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestUninstallCmd_Shape(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addUninstallCmd()

	cmd, _, err := c.rootCmd.Find([]string{"uninstall"})
	if err != nil {
		t.Fatalf("expected to find uninstall command: %v", err)
	}
	if !strings.Contains(cmd.Short, "Remove") {
		t.Errorf("unexpected short help: %q", cmd.Short)
	}
	if cmd.Flags().Lookup("all") == nil {
		t.Error("expected --all flag")
	}
	if cmd.Flags().Lookup("dry-run") == nil {
		t.Error("expected --dry-run flag")
	}
}

func TestUninstallCmd_NoArgsFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addUninstallCmd()

	c.rootCmd.SetArgs([]string{"uninstall"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected uninstall to fail without arguments")
	}
}
