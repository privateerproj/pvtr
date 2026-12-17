package cmd

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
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

func setupIsolatedInstallEnv(t *testing.T) string {
	t.Helper()
	tmpHome := t.TempDir()
	workDir := t.TempDir()
	t.Chdir(workDir)
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Setenv("PVTR_CONFIG", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })
	return workDir
}

func TestInstallCmd_FromConfigErrors(t *testing.T) {

	tests := []struct {
		name           string
		setup          func(t *testing.T, workDir string) []string
		wantCode       int
		wantErrContain []string
	}{
		{
			name: "no config file anywhere returns BadUsage",
			setup: func(*testing.T, string) []string {
				return []string{"install", "--from-config"}
			},
			wantCode:       int(command.BadUsage),
			wantErrContain: []string{noConfigFileMessage, "pvtr init"},
		},
		{
			name: "missing --config file returns BadUsage",
			setup: func(t *testing.T, workDir string) []string {
				missing := filepath.Join(workDir, "missing.yml")
				return []string{"install", "--from-config", "-c", missing}
			},
			wantCode:       int(command.BadUsage),
			wantErrContain: []string{"missing.yml"},
		},
		{
			name: "directory passed to --config returns BadUsage",
			setup: func(t *testing.T, workDir string) []string {
				dirCfg := filepath.Join(workDir, "dir.yml")
				if err := os.Mkdir(dirCfg, 0o750); err != nil {
					t.Fatalf("failed to create config dir: %v", err)
				}
				return []string{"install", "--from-config", "-c", dirCfg}
			},
			wantCode: int(command.BadUsage),
		},
		{
			name: "malformed YAML via --config returns BadUsage",
			setup: func(t *testing.T, workDir string) []string {
				broken := filepath.Join(workDir, "broken.yml")
				if err := os.WriteFile(broken, []byte("targets: [\n"), 0o600); err != nil {
					t.Fatalf("failed to write broken config: %v", err)
				}
				return []string{"install", "--from-config", "-c", broken}
			},
			wantCode:       int(command.BadUsage),
			wantErrContain: []string{"While parsing config"},
		},
		{
			name: "malformed ./config.yml returns BadUsage",
			setup: func(t *testing.T, workDir string) []string {
				localCfg := filepath.Join(workDir, "config.yml")
				if err := os.WriteFile(localCfg, []byte("targets: [\n"), 0o600); err != nil {
					t.Fatalf("failed to write ./config.yml: %v", err)
				}
				return []string{"install", "--from-config"}
			},
			wantCode:       int(command.BadUsage),
			wantErrContain: []string{"While parsing config"},
		},
		{
			name: "valid empty config succeeds",
			setup: func(t *testing.T, workDir string) []string {
				valid := filepath.Join(workDir, "valid.yml")
				if err := os.WriteFile(valid, []byte("targets: {}\n"), 0o600); err != nil {
					t.Fatalf("failed to write valid config: %v", err)
				}
				return []string{"install", "--from-config", "-c", valid}
			},
			wantCode: int(command.TestPass),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workDir := setupIsolatedInstallEnv(t)
			args := tc.setup(t, workDir)

			var outBuf, errBuf bytes.Buffer
			c := NewCLI("1.0.0", "hash", "date")
			c.rootCmd.SetOut(&outBuf)
			c.rootCmd.SetErr(&errBuf)
			c.rootCmd.SetArgs(args)

			if got := c.execute(); got != tc.wantCode {
				t.Errorf("execute() = %d, want %d (out=%q, err=%q)", got, tc.wantCode, outBuf.String(), errBuf.String())
			}
			for _, want := range tc.wantErrContain {
				if !strings.Contains(errBuf.String(), want) {
					t.Errorf("expected stderr to contain %q, got: %q", want, errBuf.String())
				}
			}
			if tc.wantCode == int(command.TestPass) && errBuf.Len() != 0 {
				t.Errorf("expected empty stderr on success, got: %q", errBuf.String())
			}
			if strings.Contains(outBuf.String(), "Usage:") || strings.Contains(errBuf.String(), "Usage:") {
				t.Errorf("expected no usage dump, got out=%q err=%q", outBuf.String(), errBuf.String())
			}
		})
	}
}

func TestInstallCmd_RunEDirectWithoutPersistentPreRun(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInstallCmd()

	cmd, _, err := c.rootCmd.Find([]string{"install"})
	if err != nil {
		t.Fatalf("expected to find install command: %v", err)
	}

	// Nil sdkRunE with --from-config=false should succeed cleanly.
	called := false
	wrappedNil := c.installRunE(nil)
	if err := wrappedNil(cmd, nil); err != nil {
		t.Fatalf("expected nil error when --from-config is false and sdkRunE is nil, got: %v", err)
	}

	if err := cmd.Flags().Set("from-config", "true"); err != nil {
		t.Fatalf("failed to set --from-config: %v", err)
	}
	wrappedStub := c.installRunE(func(*cobra.Command, []string) error {
		called = true
		return nil
	})
	err = wrappedStub(cmd, nil)
	if err == nil || !strings.Contains(err.Error(), noConfigFileMessage) {
		t.Fatalf("expected noConfigFileMessage error without PersistentPreRun, got: %v", err)
	}
	if called {
		t.Fatal("sdkRunE should not be called when no config file is loaded")
	}

	useRunConfig(t)
	if err := wrappedStub(cmd, nil); err != nil {
		t.Fatalf("expected nil error once config file is loaded, got: %v", err)
	}
	if !called {
		t.Fatal("expected sdkRunE to be called once config file is loaded")
	}
}

func TestInstallCmd_LocalDoesNotRequireConfig(t *testing.T) {
	workDir := setupIsolatedInstallEnv(t)

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"install", "--local", filepath.Join(workDir, "missing-plugin")})

	code := c.execute()
	if code == int(command.TestPass) {
		t.Fatalf("expected non-zero exit code for missing local plugin, got %d", code)
	}
	if strings.Contains(errBuf.String(), noConfigFileMessage) {
		t.Errorf("install --local should not require a config file, got stderr: %q", errBuf.String())
	}
}
