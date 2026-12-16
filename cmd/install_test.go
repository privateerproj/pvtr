package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestInstallCmd_NoArgsFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInstallCmd()

	c.rootCmd.SetArgs([]string{"install"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected install to fail without arguments or flags")
	}
	if !strings.Contains(err.Error(), "a plugin coordinate <namespace>/<plugin_id> is required") {
		t.Errorf("expected error to mention plugin coordinate required, got: %v", err)
	}
}

func TestInstallCmd_LocalNonExistentPathFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInstallCmd()

	c.rootCmd.SetArgs([]string{"install", "--local", "/nonexistent/path/to/binary"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected install --local with non-existent path to fail")
	}
	if !strings.Contains(err.Error(), "cannot access") {
		t.Errorf("expected error to mention 'cannot access', got: %v", err)
	}
}

// TestInstallArgs checks that install takes one source, as the SDK's install
// uses only the first of --local, --from-config and a coordinate.
func TestInstallArgs(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		local      string
		fromConfig bool
		wantErr    string
	}{
		{name: "coordinate", args: []string{"acme/scanner"}},
		{name: "local", local: "./scanner"},
		{name: "from-config", fromConfig: true},
		{name: "nothing is left to the SDK's own message"},
		{name: "coordinate and local", args: []string{"acme/scanner"}, local: "./scanner", wantErr: "a plugin coordinate cannot be used with --local or --from-config"},
		{name: "coordinate and from-config", args: []string{"acme/scanner"}, fromConfig: true, wantErr: "a plugin coordinate cannot be used with --local or --from-config"},
		{name: "local and from-config", local: "./scanner", fromConfig: true, wantErr: "--local and --from-config cannot be used together"},
		{name: "all three", args: []string{"acme/scanner"}, local: "./scanner", fromConfig: true, wantErr: "--local and --from-config cannot be used together"},
		{name: "too many coordinates keeps the SDK's check", args: []string{"a", "b"}, wantErr: "accepts at most 1 arg(s), received 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			c := newTestCLI(&buf, "1.0.0", "hash", "date")
			c.addInstallCmd()
			cmd, _, err := c.rootCmd.Find([]string{"install"})
			if err != nil {
				t.Fatal(err)
			}
			if tc.local != "" {
				if err := cmd.Flags().Set("local", tc.local); err != nil {
					t.Fatal(err)
				}
			}
			if tc.fromConfig {
				if err := cmd.Flags().Set("from-config", "true"); err != nil {
					t.Fatal(err)
				}
			}
			err = cmd.Args(cmd, tc.args)
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("want no error, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
