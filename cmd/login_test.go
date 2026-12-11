package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// The SDK resolves the hub via oci.HubURL(), which only falls back to the
// PVTR_HUB_URL environment variable when the "hub-url" viper key is unset.
// A leaked viper.BindPFlag("hub-url", ...) from another test would make
// hub-url resolve to the default production hub, silently retargeting these
// tests at grc.store (they would then pass or fail depending on network
// state and execution order). Reset viper up front so each test is hermetic
// regardless of ordering, and assert the unreachable URL appears in the
// error so that regression fails loudly without needing network access.

func TestLoginCmd_FailsWithInvalidHub(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("PVTR_HUB_URL", "http://127.0.0.1:0")

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addLoginCmds()

	c.rootCmd.SetArgs([]string{"login"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected login to fail with unreachable hub URL")
	}
	if !strings.Contains(err.Error(), "hub discovery") {
		t.Errorf("expected error to mention 'hub discovery', got: %v", err)
	}
	if !strings.Contains(err.Error(), "127.0.0.1:0") {
		t.Errorf("expected error to target the configured hub, proving PVTR_HUB_URL was honored, got: %v", err)
	}
}

func TestLogoutCmd_FailsWithInvalidHub(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("PVTR_HUB_URL", "http://127.0.0.1:0")

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addLoginCmds()

	c.rootCmd.SetArgs([]string{"logout"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected logout to fail with unreachable hub URL")
	}
	if !strings.Contains(err.Error(), "hub discovery") {
		t.Errorf("expected error to mention 'hub discovery', got: %v", err)
	}
	if !strings.Contains(err.Error(), "127.0.0.1:0") {
		t.Errorf("expected error to target the configured hub, proving PVTR_HUB_URL was honored, got: %v", err)
	}
}

func TestLoginCmd_NoArgsRejectsPositionalArgs(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addLoginCmds()

	c.rootCmd.SetArgs([]string{"login", "unexpected-arg"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected login command with extra positional arguments to fail")
	}
	if !strings.Contains(err.Error(), `unknown command "unexpected-arg" for "pvtr login"`) {
		t.Errorf("expected error message to indicate unknown command violation, got: %v", err)
	}
}

func TestLogoutCmd_NoArgsRejectsPositionalArgs(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addLoginCmds()

	c.rootCmd.SetArgs([]string{"logout", "unexpected-arg"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected logout command with extra positional arguments to fail")
	}
	if !strings.Contains(err.Error(), `unknown command "unexpected-arg" for "pvtr logout"`) {
		t.Errorf("expected error message to indicate unknown command violation, got: %v", err)
	}
}
