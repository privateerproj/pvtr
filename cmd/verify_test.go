package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestVerifyCmd_Shape(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addVerifyCmd()

	cmd, _, err := c.rootCmd.Find([]string{"verify"})
	if err != nil {
		t.Fatalf("expected to find verify command: %v", err)
	}
	if !strings.Contains(cmd.Short, "digest") {
		t.Errorf("unexpected short help: %q", cmd.Short)
	}
	if cmd.Flags().Lookup("json") == nil {
		t.Error("expected --json flag")
	}
}

func TestVerifyCmd_EmptyPluginsSucceeds(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	binDir := t.TempDir()
	viper.Set("binaries-path", binDir)
	// Verify loads plugins.json; a missing file is fine (no plugins).
	if _, err := os.Stat(filepath.Join(binDir, pluginManifestFile)); err == nil {
		t.Fatal("expected no plugins.json in the empty binaries-path")
	}

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addVerifyCmd()

	c.rootCmd.SetArgs([]string{"verify"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("verify with no plugins failed: %v\n%s", err, buf.String())
	}
}
