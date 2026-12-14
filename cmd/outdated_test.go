package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestOutdatedCmd_Shape(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addOutdatedCmd()

	cmd, _, err := c.rootCmd.Find([]string{"outdated"})
	if err != nil {
		t.Fatalf("expected to find outdated command: %v", err)
	}
	if !strings.Contains(cmd.Short, "newer") {
		t.Errorf("unexpected short help: %q", cmd.Short)
	}
	if cmd.Flags().Lookup("json") == nil {
		t.Error("expected --json flag")
	}
	if cmd.Flags().Lookup("exit-code") == nil {
		t.Error("expected --exit-code flag")
	}
}

func TestOutdatedCmd_EmptyPluginsSucceeds(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	binDir := t.TempDir()
	viper.Set("binaries-path", binDir)
	if _, err := os.Stat(filepath.Join(binDir, pluginManifestFile)); err == nil {
		t.Fatal("expected no plugins.json in the empty binaries-path")
	}

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addOutdatedCmd()

	c.rootCmd.SetArgs([]string{"outdated"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("outdated with no plugins failed: %v\n%s", err, buf.String())
	}
}
