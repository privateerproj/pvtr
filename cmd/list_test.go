package cmd

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

func runListCLI(t *testing.T, hubURL, binDir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Cleanup(viper.Reset)
	viper.Reset()

	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	for _, key := range []string{
		"PVTR_HUB_URL",
		"PVTR_CONFIG",
		"PVTR_BINARIES_PATH",
		"PVTR_LOGLEVEL",
	} {
		t.Setenv(key, "")
	}
	t.Chdir(t.TempDir())

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)

	fullArgs := append([]string{"--hub-url", hubURL, "--binaries-path", binDir, "list"}, args...)
	c.rootCmd.SetArgs(fullArgs)
	code = c.executeWithArgs(fullArgs)
	return code, outBuf.String(), errBuf.String()
}

func TestListCmd(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", t.TempDir())
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addListCmd()

	cmd, _, err := c.rootCmd.Find([]string{"list"})
	if err != nil {
		t.Fatalf("expected to find list command: %v", err)
	}
	if err := cmd.RunE(cmd, []string{}); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("| Plugin")) {
		t.Errorf("expected plugin table header in output, got:\n%s", buf.String())
	}
}

func TestListCmd_NoArgsRejectsPositionalArgs(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addListCmd()

	c.rootCmd.SetArgs([]string{"list", "unexpected-arg"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected list command with extra positional arguments to fail")
	}
	if !strings.Contains(err.Error(), `unknown command "unexpected-arg" for "pvtr list"`) {
		t.Errorf("expected error message to indicate unknown command violation, got: %v", err)
	}
}

func TestListCmd_BadUsage(t *testing.T) {
	hub := newSearchTestHub(t, http.StatusOK, nil)
	binDir := filepath.Join(t.TempDir(), "bin")

	code, _, stderr := runListCLI(t, hub.URL, binDir, "unexpected-arg")
	if code != int(command.BadUsage) {
		t.Fatalf("exit code = %d, want %d (BadUsage); stderr = %s", code, command.BadUsage, stderr)
	}
}

func TestListCmd_Installed(t *testing.T) {
	hub := newSearchTestHub(t, http.StatusOK, nil)
	binDir := filepath.Join(t.TempDir(), "bin")
	doctorInstall(t, binDir, []manifestPlugin{
		doctorGrcPlugin("acme/scanner", "1.2.0"),
		doctorGrcPlugin("acme/auditor", "0.3.1"),
	})

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "default", args: nil},
		{name: "explicit --installed", args: []string{"--installed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runListCLI(t, hub.URL, binDir, tc.args...)
			if code != int(command.TestPass) {
				t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
			}
			for _, want := range []string{"acme/scanner", "1.2.0", "acme/auditor", "0.3.1"} {
				if !strings.Contains(stdout, want) {
					t.Errorf("expected %q in output:\n%s", want, stdout)
				}
			}
		})
	}
}

func TestListCmd_All(t *testing.T) {
	hub := newSearchTestHub(t, http.StatusOK, nil)
	binDir := filepath.Join(t.TempDir(), "bin")
	doctorInstall(t, binDir, []manifestPlugin{
		doctorGrcPlugin("acme/scanner", "1.2.0"),
	})

	cfgPath := filepath.Join(t.TempDir(), "config.yml")
	cfg := "targets:\n  req:\n    plugin: acme/requested\n    policy:\n      catalogs: [osps-baseline]\n      applicability: [maturity-1]\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runListCLI(t, hub.URL, binDir, "--all", "-c", cfgPath)
	if code != int(command.TestPass) {
		t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
	}
	for _, want := range []string{"acme/scanner", "1.2.0", "acme/requested"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("expected %q in output:\n%s", want, stdout)
		}
	}
}

func TestListCmd_Installable(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")

	t.Run("lists published plugins", func(t *testing.T) {
		hub := newSearchTestHub(t, http.StatusOK, []searchHubItem{
			{Namespace: "acme", PluginID: "scanner", LatestVersion: "1.2.0", Signed: true},
			{Namespace: "acme", PluginID: "auditor", LatestVersion: "0.3.1", Signed: true},
		})
		code, stdout, stderr := runListCLI(t, hub.URL, binDir, "--installable")
		if code != int(command.TestPass) {
			t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
		}
		for _, want := range []string{"Plugins that can be installed:", "acme/scanner", "acme/auditor"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("expected %q in output:\n%s", want, stdout)
			}
		}
	})

	t.Run("empty hub listing", func(t *testing.T) {
		hub := newSearchTestHub(t, http.StatusOK, nil)
		code, stdout, stderr := runListCLI(t, hub.URL, binDir, "--installable")
		if code != int(command.TestPass) {
			t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
		}
		if !strings.Contains(stdout, "(no plugins published on "+hub.URL+" yet)") {
			t.Errorf("expected empty-hub message in output:\n%s", stdout)
		}
	})

	t.Run("hub returns 500", func(t *testing.T) {
		hub := newSearchTestHub(t, http.StatusInternalServerError, nil)
		code, _, stderr := runListCLI(t, hub.URL, binDir, "--installable")
		if code != int(command.InternalError) {
			t.Fatalf("exit code = %d, want %d (InternalError); stderr = %s", code, command.InternalError, stderr)
		}
	})

	t.Run("hub unreachable", func(t *testing.T) {
		hub := newSearchTestHub(t, http.StatusOK, nil)
		hub.Close()
		code, _, stderr := runListCLI(t, hub.URL, binDir, "--installable")
		if code != int(command.InternalError) {
			t.Fatalf("exit code = %d, want %d (InternalError); stderr = %s", code, command.InternalError, stderr)
		}
	})
}
