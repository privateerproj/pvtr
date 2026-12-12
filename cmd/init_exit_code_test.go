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

			var outBuf, errBuf bytes.Buffer
			c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
			c.rootCmd.SetOut(&outBuf)
			c.rootCmd.SetErr(&errBuf)
			c.rootCmd.SetArgs(tc.args)

			if got := c.execute(); got != int(command.BadUsage) {
				t.Errorf("execute() = %d, want %d (out: %q, err: %q)", got, int(command.BadUsage), outBuf.String(), errBuf.String())
			}
			if !strings.Contains(errBuf.String(), tc.wantErrContain) {
				t.Errorf("expected stderr to contain %q, got %q", tc.wantErrContain, errBuf.String())
			}
			if !strings.Contains(outBuf.String(), "Usage:") {
				t.Errorf("expected stdout to contain usage output, got %q", outBuf.String())
			}
		})
	}
}

func TestInitCmd_UsageVsRuntimeErrorClassification(t *testing.T) {
	t.Run("unsupported extension wraps BadUsage", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		_, _, err := runInit(t, t.TempDir(), path, "-p", "a/x")
		var exitErr *exitCodeError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(command.BadUsage) {
			t.Fatalf("expected BadUsage exit code, got: %v", err)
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
