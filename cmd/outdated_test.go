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
	for _, tc := range []struct {
		name     string
		args     []string
		wantJSON string
	}{
		{name: "plain", args: []string{"outdated"}},
		{name: "exit-code", args: []string{"outdated", "--exit-code"}},
		{name: "json", args: []string{"outdated", "--json"}, wantJSON: "[]"},
		{name: "json and exit-code", args: []string{"outdated", "--json", "--exit-code"}, wantJSON: "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			binDir := t.TempDir()
			viper.Set("binaries-path", binDir)

			var buf bytes.Buffer
			c := newTestCLI(&buf, "1.0.0", "hash", "date")
			c.addOutdatedCmd()

			c.rootCmd.SetArgs(tc.args)
			if err := c.rootCmd.Execute(); err != nil {
				t.Fatalf("%v with no plugins failed: %v\n%s", tc.args, err, buf.String())
			}
			if tc.wantJSON != "" && strings.TrimSpace(buf.String()) != tc.wantJSON {
				t.Errorf("stdout = %q, want %q", buf.String(), tc.wantJSON)
			}
			if _, err := os.Stat(filepath.Join(binDir, pluginManifestFile)); err == nil {
				t.Error("outdated with no plugins should not create plugins.json")
			}
		})
	}
}
