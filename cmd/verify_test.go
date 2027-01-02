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
	for _, tc := range []struct {
		name     string
		args     []string
		wantJSON string
	}{
		{name: "plain", args: []string{"verify"}},
		{name: "json", args: []string{"verify", "--json"}, wantJSON: "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			binDir := t.TempDir()
			viper.Set("binaries-path", binDir)

			var buf bytes.Buffer
			c := newTestCLI(&buf, "1.0.0", "hash", "date")
			c.addVerifyCmd()

			c.rootCmd.SetArgs(tc.args)
			if err := c.rootCmd.Execute(); err != nil {
				t.Fatalf("%v with no plugins failed: %v\n%s", tc.args, err, buf.String())
			}
			if tc.wantJSON != "" && strings.TrimSpace(buf.String()) != tc.wantJSON {
				t.Errorf("stdout = %q, want %q", buf.String(), tc.wantJSON)
			}
			if _, err := os.Stat(filepath.Join(binDir, pluginManifestFile)); err == nil {
				t.Error("verify with no plugins should not create plugins.json")
			}
		})
	}
}
