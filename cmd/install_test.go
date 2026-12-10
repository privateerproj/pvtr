package cmd

import (
	"bytes"
	"strings"
	"testing"
)

// routeCobraErrors keeps cobra's failure output out of the test binary's
// stream: the one-line "Error: ..." is echoed into buf (asserted there) and
// the multi-line usage dump is silenced. SilenceErrors stays false so the
// error line still reaches buf for the assertion.
func routeCobraErrors(c *CLI, buf *bytes.Buffer) {
	c.rootCmd.SetOut(buf)
	c.rootCmd.SetErr(buf)
	c.rootCmd.SilenceUsage = true
}

func TestInstallCmd_NoArgsFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInstallCmd()
	routeCobraErrors(c, &buf)

	c.rootCmd.SetArgs([]string{"install"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected install to fail without arguments or flags")
	}
	if !strings.Contains(err.Error(), "a plugin coordinate <namespace>/<plugin_id> is required") {
		t.Errorf("expected error to mention plugin coordinate required, got: %v", err)
	}
	if !strings.Contains(buf.String(), "Error: a plugin coordinate") {
		t.Errorf("expected the error line to be captured in the buffer, got: %q", buf.String())
	}
}

func TestInstallCmd_LocalNonExistentPathFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInstallCmd()
	routeCobraErrors(c, &buf)

	c.rootCmd.SetArgs([]string{"install", "--local", "/nonexistent/path/to/binary"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected install --local with non-existent path to fail")
	}
	if !strings.Contains(err.Error(), "cannot access") {
		t.Errorf("expected error to mention 'cannot access', got: %v", err)
	}
	if !strings.Contains(buf.String(), "Error: cannot access") {
		t.Errorf("expected the error line to be captured in the buffer, got: %q", buf.String())
	}
}
