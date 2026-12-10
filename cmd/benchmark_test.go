package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/privateerproj/privateer-sdk/pluginkit"
	"github.com/privateerproj/privateer-sdk/shared"
	"github.com/spf13/viper"
)

func TestMain(m *testing.M) {
	if os.Getenv("PVTR_TEST_BENCHMARK_PLUGIN") == "1" {
		runMockBenchmarkPlugin()
		return
	}
	os.Exit(m.Run())
}

type mockBenchmarkPlugin struct {
	service  string
	writeDir string
}

func (p *mockBenchmarkPlugin) Start() (int, error) {
	dir := filepath.Join(p.writeDir, p.service)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return shared.InternalError, err
	}
	report := pluginkit.BenchmarkReport{
		Schema:          pluginkit.BenchmarkSchema,
		PluginName:      "mock-plugin",
		PluginVersion:   "v0.1.0",
		ServiceName:     p.service,
		TotalDurationNs: 1_000_000,
	}
	data, err := json.Marshal(report)
	if err != nil {
		return shared.InternalError, err
	}
	if err := os.WriteFile(filepath.Join(dir, pluginkit.BenchmarkFileName), data, 0o600); err != nil {
		return shared.InternalError, err
	}
	return shared.TestPass, nil
}

func runMockBenchmarkPlugin() {
	var service, writeDir string
	for _, arg := range os.Args[1:] {
		if v, ok := strings.CutPrefix(arg, "--service="); ok {
			service = v
		} else if v, ok := strings.CutPrefix(arg, "--write-directory="); ok {
			writeDir = v
		}
	}
	shared.Serve("mock-plugin", &shared.ServeOpts{
		Plugin: &mockBenchmarkPlugin{service: service, writeDir: writeDir},
		Logger: hclog.NewNullLogger(),
	})
}

func TestBenchmarkCmd_Flags(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addBenchmarkCmd()

	cmd, _, err := c.rootCmd.Find([]string{"benchmark"})
	if err != nil {
		t.Fatalf("expected to find benchmark command: %v", err)
	}

	tests := []struct {
		name         string
		shorthand    string
		defaultValue string
	}{
		{"service", "s", ""},
		{"target", "", ""},
		{"json", "", "false"},
		{"write-directory", "w", ""},
		{"payload-only", "", "false"},
	}

	for _, tc := range tests {
		flag := cmd.Flags().Lookup(tc.name)
		if flag == nil {
			t.Errorf("expected flag %q to be registered", tc.name)
			continue
		}
		if flag.Shorthand != tc.shorthand {
			t.Errorf("flag %q: expected shorthand %q, got %q", tc.name, tc.shorthand, flag.Shorthand)
		}
		if flag.DefValue != tc.defaultValue {
			t.Errorf("flag %q: expected default value %q, got %q", tc.name, tc.defaultValue, flag.DefValue)
		}
	}
}

func TestBenchmarkCmd_MissingTargetFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addBenchmarkCmd()
	routeCobraErrors(c, &buf)

	c.rootCmd.SetArgs([]string{"benchmark", "dummy-binary"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected benchmark to fail without --target")
	}
	if !strings.Contains(err.Error(), "--target is required") {
		t.Errorf("expected error to mention '--target is required', got: %v", err)
	}
	if !strings.Contains(buf.String(), "Error: --target is required") {
		t.Errorf("expected the error line to be captured in the buffer, got: %q", buf.String())
	}
}

func TestBenchmarkCmd_MissingBinaryFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addBenchmarkCmd()
	routeCobraErrors(c, &buf)

	c.rootCmd.SetArgs([]string{"benchmark"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected benchmark to fail without plugin binary argument")
	}
	if !strings.Contains(err.Error(), "accepts 1 arg(s), received 0") {
		t.Errorf("expected error to mention accepts 1 arg(s), got: %v", err)
	}
	if !strings.Contains(buf.String(), "Error: accepts 1 arg(s)") {
		t.Errorf("expected the error line to be captured in the buffer, got: %q", buf.String())
	}
}

func TestBenchmarkCmd_ExtraArgsFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addBenchmarkCmd()

	c.rootCmd.SetArgs([]string{"benchmark", "bin1", "bin2", "--target", "svc"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected benchmark to reject extra positional arguments")
	}
	if !strings.Contains(err.Error(), "accepts 1 arg(s), received 2") {
		t.Errorf("expected error to mention accepts 1 arg(s), got: %v", err)
	}
}

func TestBenchmarkCmd_ServiceAliasAccepted(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addBenchmarkCmd()

	missing := filepath.Join(t.TempDir(), "missing-plugin")
	c.rootCmd.SetArgs([]string{"benchmark", missing, "-s", "legacy-svc"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected benchmark to fail for nonexistent plugin binary")
	}
	if strings.Contains(err.Error(), "--target is required") {
		t.Errorf("expected -s alias to satisfy target requirement, got: %v", err)
	}
}

func TestBenchmarkCmd_InvalidBinaryPaths(t *testing.T) {
	tmpDir := t.TempDir()
	srcDir := filepath.Join(tmpDir, "plugin-src")
	if err := os.Mkdir(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte("module example.com/p\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		binPath string
		wantErr string
	}{
		{
			name:    "nonexistent binary",
			binPath: filepath.Join(tmpDir, "missing"),
			wantErr: "plugin binary",
		},
		{
			name:    "directory",
			binPath: tmpDir,
			wantErr: "is a directory",
		},
		{
			name:    "plugin source directory",
			binPath: srcDir,
			wantErr: "source directory",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			c := newTestCLI(&buf, "1.0.0", "hash", "date")
			c.addBenchmarkCmd()

			c.rootCmd.SetArgs([]string{"benchmark", tc.binPath, "--target", "svc"})
			err := c.rootCmd.Execute()
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestBenchmarkCmd_RendersReportThroughWriter(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("PVTR_TEST_BENCHMARK_PLUGIN", "1")
	viper.Set("loglevel", "off")

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addBenchmarkCmd()

	writeDir := t.TempDir()
	c.rootCmd.SetArgs([]string{"benchmark", exe, "--target", "demo-svc", "-w", writeDir})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected benchmark error: %v", err)
	}

	output := buf.String()
	for _, want := range []string{"Benchmark: mock-plugin (v0.1.0) service=demo-svc", "SEGMENT", "DURATION"} {
		if !strings.Contains(output, want) {
			t.Errorf("expected rendered benchmark output to contain %q, got:\n%s", want, output)
		}
	}
}

func TestBenchmarkCmd_JSONOutput(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("PVTR_TEST_BENCHMARK_PLUGIN", "1")
	viper.Set("loglevel", "off")

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addBenchmarkCmd()
	c.rootCmd.SetOut(&buf)

	writeDir := t.TempDir()
	c.rootCmd.SetArgs([]string{"benchmark", exe, "-s", "json-svc", "-w", writeDir, "--json"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected benchmark --json error: %v", err)
	}

	var got pluginkit.BenchmarkReport
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("expected valid JSON output, got error %v:\n%s", err, buf.String())
	}
	if got.PluginName != "mock-plugin" || got.ServiceName != "json-svc" {
		t.Errorf("unexpected report metadata: %+v", got)
	}
}
