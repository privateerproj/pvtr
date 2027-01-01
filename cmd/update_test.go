package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestUpdateCmd_Shape(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addUpdateCmd()

	cmd, _, err := c.rootCmd.Find([]string{"update"})
	if err != nil {
		t.Fatalf("expected to find update command: %v", err)
	}
	if !strings.Contains(cmd.Short, "newest") {
		t.Errorf("unexpected short help: %q", cmd.Short)
	}
	for _, name := range []string{"dry-run", "prune", "json"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected --%s flag", name)
		}
	}
}

func TestUpdateCmd_EmptyPluginsSucceeds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantJSON string
	}{
		{name: "plain", args: []string{"update"}},
		{name: "dry-run and prune", args: []string{"update", "--dry-run", "--prune"}},
		{name: "json", args: []string{"update", "--json"}, wantJSON: "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			binDir := t.TempDir()
			viper.Set("binaries-path", binDir)

			var buf bytes.Buffer
			c := newTestCLI(&buf, "1.0.0", "hash", "date")
			c.addUpdateCmd()

			c.rootCmd.SetArgs(tc.args)
			if err := c.rootCmd.Execute(); err != nil {
				t.Fatalf("%v with no plugins failed: %v\n%s", tc.args, err, buf.String())
			}
			if tc.wantJSON != "" && strings.TrimSpace(buf.String()) != tc.wantJSON {
				t.Errorf("stdout = %q, want %q", buf.String(), tc.wantJSON)
			}
			if _, err := os.Stat(filepath.Join(binDir, pluginManifestFile)); err == nil {
				t.Error("update with no plugins should not create plugins.json")
			}
		})
	}
}
