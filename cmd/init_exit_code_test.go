package cmd

import (
	"bytes"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/spf13/viper"
)

func TestInitCmd_InvalidUsageReturnsBadUsageExitCode(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		setupManifest  string
		wantErrContain string
	}{
		{
			name:           "unsupported output extension",
			args:           []string{"init", "config.json"},
			wantErrContain: "use a .yml or .yaml filename",
		},
		{
			name:           "invalid plugin value with whitespace",
			args:           []string{"init", "-", "-p", "a b"},
			wantErrContain: "invalid --plugin value",
		},
		{
			name:           "non-coordinate plugin value",
			args:           []string{"init", "-", "-p", "foo"},
			wantErrContain: "is not a grc.store coordinate",
		},
		{
			name:           "installed local plugin with mismatched version pin",
			args:           []string{"init", "-", "-p", "local/mine@v1.0.0"},
			setupManifest:  `{"plugins":{"local/mine@local":{"name":"local/mine","version":"local","binaryPath":"local/mine"}}}`,
			wantErrContain: "is installed at version local, not v1.0.0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpHome := t.TempDir()
			t.Setenv("HOME", tmpHome)
			t.Setenv("USERPROFILE", tmpHome)
			t.Setenv("PVTR_LOGLEVEL", "")
			t.Cleanup(viper.Reset)
			origLogWriter := log.Writer()
			t.Cleanup(func() { log.SetOutput(origLogWriter) })

			args := tc.args
			if tc.setupManifest != "" {
				binDir := t.TempDir()
				writeManifest(t, binDir, tc.setupManifest)
				args = append([]string{"-b", binDir}, args...)
			}

			var outBuf, errBuf bytes.Buffer
			c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
			c.rootCmd.SetOut(&outBuf)
			c.rootCmd.SetErr(&errBuf)
			c.rootCmd.SetArgs(args)

			if got := c.execute(); got != int(command.BadUsage) {
				t.Errorf("execute() = %d, want %d (out: %q, err: %q)", got, int(command.BadUsage), outBuf.String(), errBuf.String())
			}
			if !strings.Contains(errBuf.String(), tc.wantErrContain) {
				t.Errorf("expected stderr to contain %q, got %q", tc.wantErrContain, errBuf.String())
			}
			if strings.Contains(outBuf.String(), "Usage:") || strings.Contains(errBuf.String(), "Usage:") {
				t.Errorf("expected no usage output, got out=%q err=%q", outBuf.String(), errBuf.String())
			}
		})
	}
}

func TestInitCmd_UsageVsRuntimeErrorClassification(t *testing.T) {
	t.Run("unsupported extension wraps BadUsage without usage", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		_, _, err := runInit(t, t.TempDir(), path, "-p", "a/x")
		var exitErr *exitCodeError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(command.BadUsage) || !exitErr.hideUsage {
			t.Fatalf("expected BadUsage exit code with hideUsage, got: %v", err)
		}
	})

	t.Run("malformed manifest is not BadUsage", func(t *testing.T) {
		dir := t.TempDir()
		writeManifest(t, dir, `not json`)
		_, _, err := runInit(t, dir, "-")
		if err == nil {
			t.Fatal("expected error for malformed manifest")
		}
		var exitErr *exitCodeError
		if errors.As(err, &exitErr) {
			t.Errorf("expected plain runtime error, got exitCodeError(%d): %v", exitErr.ExitCode(), err)
		}
	})
}
