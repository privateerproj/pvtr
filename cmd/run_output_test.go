package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/spf13/viper"
)

const runOutputTarget = "targets:\n  a:\n    plugin: acme/a\n" + validPolicy

func TestValidateConfig_ChecksExactRunOutputPaths(t *testing.T) {
	for _, tc := range []struct {
		name       string
		format     string
		envFormat  string
		configTail string
		blocked    []string
		want       []string
	}{
		{name: "log and default YAML are both checked", blocked: []string{"a.log", "a.yaml"}, want: []string{"a.log", "a.yaml"}},
		{name: "explicit yaml", format: "yaml", blocked: []string{"a.yaml"}, want: []string{"a.yaml"}},
		{name: "normalized JSON", format: " JSON ", blocked: []string{"a.json", "a.yaml"}, want: []string{"a.json"}},
		{name: "gemara uses yaml path", format: "gemara", blocked: []string{"a.yaml", "a.gemara"}, want: []string{"a.yaml"}},
		{name: "sarif", format: "sarif", blocked: []string{"a.sarif", "a.json"}, want: []string{"a.sarif"}},
		{name: "junit uses XML path", format: "junit", blocked: []string{"a.xml", "a.junit"}, want: []string{"a.xml"}},
		{name: "markdown uses MD path", format: "markdown", blocked: []string{"a.md", "a.markdown"}, want: []string{"a.md"}},
		{name: "environment chooses output", format: "json", envFormat: "sarif", blocked: []string{"a.json", "a.sarif"}, want: []string{"a.sarif"}},
		{name: "other formats are ignored", format: "json", blocked: []string{"a.yaml", "a.sarif"}},
		{name: "write disabled", configTail: "write: false\n", blocked: []string{"a.log", "a.yaml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range tc.blocked {
				mkdirRunOutputTest(t, filepath.Join(dir, "a", name))
			}
			if tc.envFormat != "" {
				t.Setenv("PVTR_OUTPUT", tc.envFormat)
			}
			cfg := fmt.Sprintf("write-directory: %q\noutput: %q\n", dir, tc.format) + tc.configTail + runOutputTarget
			loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
			report := validateConfig("")
			if n := report.count(severityError); n != len(tc.want) {
				t.Fatalf("got %d error(s), want %d\n%s", n, len(tc.want), messages(report))
			}
			for _, filename := range tc.want {
				path := filepath.Join(dir, "a", filename)
				expectFinding(t, report, severityError, "targets.a.write-directory", "pvtr run cannot write output file "+path)
			}
			for _, filename := range tc.blocked {
				path := filepath.Join(dir, "a", filename)
				if info, err := os.Stat(path); err != nil || !info.IsDir() {
					t.Errorf("validation changed %s: %v (%v)", path, info, err)
				}
			}
		})
	}
}

func TestValidateConfig_LeavesExistingAndMissingOutputsAlone(t *testing.T) {
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "a")
	mkdirRunOutputTest(t, targetDir)
	writeRunOutputTest(t, filepath.Join(targetDir, "a.log"), "previous log")
	loadConfig(t, fmt.Sprintf("write-directory: %q\n", dir)+runOutputTarget,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
	expectNoFindings(t, validateConfig(""))
	assertRunOutputTest(t, filepath.Join(targetDir, "a.log"), "previous log")
	if _, err := os.Stat(filepath.Join(targetDir, "a.yaml")); !os.IsNotExist(err) {
		t.Fatalf("validation created a result: %v", err)
	}
}

func TestValidateConfig_ReportsReadOnlyExistingOutput(t *testing.T) {
	if runtime.GOOS != "windows" && os.Geteuid() == 0 {
		t.Skip("root can open the test file")
	}
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "a")
	mkdirRunOutputTest(t, targetDir)
	log := filepath.Join(targetDir, "a.log")
	writeRunOutputTest(t, log, "previous log")
	chmodRunOutputTest(t, log, 0o444)
	loadConfig(t, fmt.Sprintf("write-directory: %q\n", dir)+runOutputTarget,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
	report := validateConfig("")
	expectFinding(t, report, severityError, "targets.a.write-directory", "pvtr run cannot write output file "+log)
	assertRunOutputTest(t, log, "previous log")
}

func TestValidateConfig_ExistingOutputsDoNotRequireDirectoryWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not prevent creating files here")
	}
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "a")
	mkdirRunOutputTest(t, targetDir)
	log := filepath.Join(targetDir, "a.log")
	yaml := filepath.Join(targetDir, "a.yaml")
	writeRunOutputTest(t, log, "previous log")
	writeRunOutputTest(t, yaml, "previous results")
	chmodRunOutputTest(t, targetDir, 0o555)
	loadConfig(t, fmt.Sprintf("write-directory: %q\n", dir)+runOutputTarget,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
	expectNoFindings(t, validateConfig(""))
	assertRunOutputTest(t, log, "previous log")
	assertRunOutputTest(t, yaml, "previous results")
}

func TestValidateConfig_ChecksResolvedOutputFileTypes(t *testing.T) {
	for _, targetType := range []string{"file", "directory"} {
		t.Run(targetType, func(t *testing.T) {
			dir := t.TempDir()
			targetDir := filepath.Join(dir, "a")
			mkdirRunOutputTest(t, targetDir)
			realPath := filepath.Join(t.TempDir(), "real")
			if targetType == "file" {
				writeRunOutputTest(t, realPath, "keep")
			} else {
				mkdirRunOutputTest(t, realPath)
			}
			link := filepath.Join(targetDir, "a.yaml")
			if err := os.Symlink(realPath, link); err != nil {
				t.Skipf("cannot create symlink: %v", err)
			}
			loadConfig(t, fmt.Sprintf("write-directory: %q\n", dir)+runOutputTarget,
				pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
			report := validateConfig("")
			if targetType == "file" {
				expectNoFindings(t, report)
				assertRunOutputTest(t, realPath, "keep")
			} else {
				expectFinding(t, report, severityError, "targets.a.write-directory", "is a directory")
			}
			if got, err := os.Readlink(link); err != nil || got != realPath {
				t.Errorf("link changed: %q (%v)", got, err)
			}
		})
	}
}

func TestRunPreflight_RespectsTargetScopeAndCommandFlags(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		want    int
		blocked string
	}{
		{name: "unscoped reports blocker", want: int(command.InternalError), blocked: "b.log"},
		{name: "selected healthy target runs", args: []string{"--target", "A"}},
		{name: "legacy service flag is scoped", args: []string{"-s", "A"}},
		{name: "selected blocked target stops", args: []string{"--target", "B"}, want: int(command.InternalError), blocked: "b.log"},
		{name: "unknown target left to SDK", args: []string{"--target", "unknown"}},
		{name: "write flag bypasses file checks", args: []string{"--write=false"}},
		{name: "write destination flag takes precedence", args: []string{"--write-directory", "<other>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mkdirRunOutputTest(t, filepath.Join(dir, "b", "b.log"))
			configPath := filepath.Join(t.TempDir(), "config.yml")
			cfg := fmt.Sprintf("write-directory: %q\n", dir) + runOutputTarget + "  b:\n    plugin: acme/a\n" + validPolicy
			writeRunOutputTest(t, configPath, cfg)
			args := []string{"run", "-c", configPath}
			for _, arg := range tc.args {
				if arg == "<other>" {
					arg = filepath.Join(t.TempDir(), "fresh")
				}
				args = append(args, arg)
			}
			code, calls, diagnostic := runWithOutputSpy(t, args...)
			if code != tc.want {
				t.Errorf("exit %d, want %d: %s", code, tc.want, diagnostic)
			}
			if tc.blocked != "" {
				if calls != 0 || !strings.Contains(diagnostic, tc.blocked) {
					t.Errorf("blocked run called the harness %d times with stderr %q", calls, diagnostic)
				}
			} else if calls != 1 {
				t.Errorf("eligible run called the harness %d times", calls)
			}
			if _, err := os.Stat(filepath.Join(dir, "a")); !os.IsNotExist(err) {
				t.Errorf("preflight created outputs for other target: %v", err)
			}
		})
	}
}

func TestRunPreflight_UsesEffectiveOutputFormat(t *testing.T) {
	for _, tc := range []struct {
		name, format string
		flags        []string
		envOutput    string
		blocked      string
		wantFailure  bool
	}{
		{name: "config JSON", format: "json", blocked: "a.json", wantFailure: true},
		{name: "flag overrides config", format: "yaml", flags: []string{"-o", "sarif"}, blocked: "a.sarif", wantFailure: true},
		{name: "flag ignores unused format", format: "yaml", flags: []string{"-o", "sarif"}, blocked: "a.yaml"},
		{name: "gemara follows YAML disk convention", flags: []string{"-o", "gemara"}, blocked: "a.yaml", wantFailure: true},
		{name: "junit follows XML disk convention", flags: []string{"-o", "junit"}, blocked: "a.xml", wantFailure: true},
		{name: "markdown follows MD disk convention", flags: []string{"-o", "markdown"}, blocked: "a.md", wantFailure: true},
		{name: "environment overrides config", format: "yaml", envOutput: "json", blocked: "a.json", wantFailure: true},
		{name: "flag overrides environment too", format: "yaml", envOutput: "json", flags: []string{"-o", "sarif"}, blocked: "a.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mkdirRunOutputTest(t, filepath.Join(dir, "a", tc.blocked))
			configPath := filepath.Join(t.TempDir(), "config.yml")
			writeRunOutputTest(t, configPath, fmt.Sprintf("write-directory: %q\noutput: %q\n", dir, tc.format)+runOutputTarget)
			if tc.envOutput != "" {
				t.Setenv("PVTR_OUTPUT", tc.envOutput)
			}
			code, calls, stderr := runWithOutputSpy(t, append([]string{"run", "-c", configPath}, tc.flags...)...)
			if tc.wantFailure {
				if code != int(command.InternalError) || calls != 0 || !strings.Contains(stderr, tc.blocked) {
					t.Errorf("expected a preflight error before running, got exit %d, %d run calls and %q", code, calls, stderr)
				}
			} else if code != 0 || calls != 1 {
				t.Errorf("expected the run to start, got exit %d, %d run calls and %q", code, calls, stderr)
			}
		})
	}
}

func runWithOutputSpy(t *testing.T, args ...string) (int, int, string) {
	t.Helper()
	viper.Reset()
	previousLog := log.Writer()
	t.Cleanup(func() {
		viper.Reset()
		config.BindTargetFlags(nil)
		log.SetOutput(previousLog)
	})
	previous := runFn
	t.Cleanup(func() { runFn = previous })
	calls := 0
	runFn = func(context.Context, *CLI) int {
		calls++
		return int(command.TestPass)
	}
	cli := NewCLI("test", "", "")
	var stdout, stderr bytes.Buffer
	cli.Root().SetOut(&stdout)
	cli.Root().SetErr(&stderr)
	cli.Root().SetArgs(args)
	code := cli.executeWithContext(t.Context())
	return code, calls, stderr.String()
}

func mkdirRunOutputTest(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeRunOutputTest(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertRunOutputTest(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Errorf("%s = %q (%v), want %q", path, data, err, want)
	}
}

func chmodRunOutputTest(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, info.Mode().Perm()) })
}

func TestValidateConfig_BrokenSymlinkWriteDirectory(t *testing.T) {
	t.Run("broken symlink at write-directory fails validate and preflight", func(t *testing.T) {
		base := t.TempDir()
		broken := filepath.Join(base, "bad-out")
		if err := os.Symlink(filepath.Join(base, "missing"), broken); err != nil {
			t.Skipf("symlink: %v", err)
		}
		cfg := fmt.Sprintf("write-directory: %q\n", broken) + runOutputTarget
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
		report := validateConfig("")
		expectFinding(t, report, severityError, "write-directory", broken+" is a broken symlink")
		if err := preflightRunOutputs(); err == nil || !strings.Contains(err.Error(), "is a broken symlink") {
			t.Errorf("preflightRunOutputs() = %v, want broken symlink error", err)
		}
	})

	t.Run("broken symlink at target directory fails validate and preflight", func(t *testing.T) {
		dir := t.TempDir()
		brokenTarget := filepath.Join(dir, "a")
		if err := os.Symlink(filepath.Join(dir, "missing"), brokenTarget); err != nil {
			t.Skipf("symlink: %v", err)
		}
		cfg := fmt.Sprintf("write-directory: %q\n", dir) + runOutputTarget
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.a.write-directory", brokenTarget+" is a broken symlink")
		if err := preflightRunOutputs(); err == nil || !strings.Contains(err.Error(), "is a broken symlink") {
			t.Errorf("preflightRunOutputs() = %v, want broken symlink error", err)
		}
	})

	t.Run("valid symlink write-directory passes validate and preflight", func(t *testing.T) {
		base := t.TempDir()
		realDir := filepath.Join(base, "real-out")
		mkdirRunOutputTest(t, realDir)
		link := filepath.Join(base, "good-out")
		if err := os.Symlink(realDir, link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		cfg := fmt.Sprintf("write-directory: %q\n", link) + runOutputTarget
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
		expectNoFindings(t, validateConfig(""))
		if err := preflightRunOutputs(); err != nil {
			t.Errorf("preflightRunOutputs() = %v, want nil", err)
		}
	})
}

func TestValidateConfig_BrokenSymlinkOutputFile(t *testing.T) {
	t.Run("broken symlink at log or result output fails validate, preflight, and doctor", func(t *testing.T) {
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "a")
		mkdirRunOutputTest(t, targetDir)

		brokenLog := filepath.Join(targetDir, "a.log")
		if err := os.Symlink(filepath.Join(dir, "missing-dir", "a.log"), brokenLog); err != nil {
			t.Skipf("symlink: %v", err)
		}
		brokenResult := filepath.Join(targetDir, "a.yaml")
		if err := os.Symlink(filepath.Join(dir, "missing-dir", "a.yaml"), brokenResult); err != nil {
			t.Skipf("symlink: %v", err)
		}

		// Confirm the SDK's os.OpenFile mode actually fails on the broken symlink.
		if f, err := os.OpenFile(brokenLog, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640); err == nil {
			_ = f.Close()
			t.Fatal("expected os.OpenFile to fail on broken symlink with missing parent")
		}

		cfg := fmt.Sprintf("write-directory: %q\n", dir) + runOutputTarget
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.a.write-directory", "pvtr run cannot write output file "+brokenLog+": is a broken symlink")
		expectFinding(t, report, severityError, "targets.a.write-directory", "pvtr run cannot write output file "+brokenResult+": is a broken symlink")

		if err := preflightRunOutputs(); err == nil || !strings.Contains(err.Error(), "is a broken symlink") {
			t.Errorf("preflightRunOutputs() = %v, want broken symlink error", err)
		}

		check := doctorCheckWriteDirectory()
		if check.Status != doctorFail || !strings.Contains(strings.Join(check.Findings, "\n")+check.Detail, "is a broken symlink") {
			t.Errorf("doctorCheckWriteDirectory() = %+v, want fail reporting broken symlink", check)
		}
	})

	t.Run("dangling symlink to not-yet-created file in existing writable dir passes", func(t *testing.T) {
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "a")
		mkdirRunOutputTest(t, targetDir)

		otherWritable := filepath.Join(dir, "logs")
		mkdirRunOutputTest(t, otherWritable)
		danglingLog := filepath.Join(targetDir, "a.log")
		if err := os.Symlink(filepath.Join(otherWritable, "new.log"), danglingLog); err != nil {
			t.Skipf("symlink: %v", err)
		}
		danglingResult := filepath.Join(targetDir, "a.yaml")
		if err := os.Symlink("new-result.yaml", danglingResult); err != nil {
			t.Skipf("symlink: %v", err)
		}

		cfg := fmt.Sprintf("write-directory: %q\n", dir) + runOutputTarget
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
		expectNoFindings(t, validateConfig(""))
		if err := preflightRunOutputs(); err != nil {
			t.Errorf("preflightRunOutputs() = %v, want nil", err)
		}
		check := doctorCheckWriteDirectory()
		if check.Status != doctorOK {
			t.Errorf("doctorCheckWriteDirectory() = %+v, want ok", check)
		}

		// Confirm O_CREATE actually writes through both dangling symlinks.
		for _, p := range []string{danglingLog, danglingResult} {
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
			if err != nil {
				t.Fatalf("os.OpenFile(%s): %v", p, err)
			}
			_ = f.Close()
		}
	})

	t.Run("dangling symlink under read-only parent fails validate, preflight, and doctor", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not prevent creating files here")
		}
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "a")
		mkdirRunOutputTest(t, targetDir)

		roDir := filepath.Join(dir, "readonly")
		mkdirRunOutputTest(t, roDir)
		danglingLog := filepath.Join(targetDir, "a.log")
		if err := os.Symlink(filepath.Join(roDir, "new.log"), danglingLog); err != nil {
			t.Skipf("symlink: %v", err)
		}
		chmodRunOutputTest(t, roDir, 0o555)

		cfg := fmt.Sprintf("write-directory: %q\n", dir) + runOutputTarget
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.a.write-directory", "is not writable")
		if err := preflightRunOutputs(); err == nil || !strings.Contains(err.Error(), "is not writable") {
			t.Errorf("preflightRunOutputs() = %v, want not writable error", err)
		}
		check := doctorCheckWriteDirectory()
		if check.Status != doctorFail || !strings.Contains(strings.Join(check.Findings, "\n")+check.Detail, "is not writable") {
			t.Errorf("doctorCheckWriteDirectory() = %+v, want fail reporting not writable", check)
		}
	})

	t.Run("valid symlink to existing writable output file passes validate and preflight", func(t *testing.T) {
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "a")
		mkdirRunOutputTest(t, targetDir)

		realLog := filepath.Join(dir, "real.log")
		writeRunOutputTest(t, realLog, "previous log")
		goodLog := filepath.Join(targetDir, "a.log")
		if err := os.Symlink(realLog, goodLog); err != nil {
			t.Skipf("symlink: %v", err)
		}

		cfg := fmt.Sprintf("write-directory: %q\n", dir) + runOutputTarget
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
		expectNoFindings(t, validateConfig(""))
		if err := preflightRunOutputs(); err != nil {
			t.Errorf("preflightRunOutputs() = %v, want nil", err)
		}
	})
}

func TestCheckDanglingOutputSymlink_EdgeCases(t *testing.T) {
	t.Run("symlink loop reports too many levels", func(t *testing.T) {
		dir := t.TempDir()
		a := filepath.Join(dir, "a.log")
		b := filepath.Join(dir, "b.log")
		if err := os.Symlink(b, a); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := os.Symlink(a, b); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := checkDanglingOutputSymlink(a); err == nil || !strings.Contains(err.Error(), "too many levels of symbolic links") {
			t.Errorf("checkDanglingOutputSymlink(loop) = %v, want too many levels error", err)
		}
	})

	t.Run("dangling symlink with file parent reports not a directory", func(t *testing.T) {
		dir := t.TempDir()
		fileParent := filepath.Join(dir, "notadir")
		writeRunOutputTest(t, fileParent, "content")
		link := filepath.Join(dir, "a.log")
		if err := os.Symlink(filepath.Join(fileParent, "child.log"), link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := checkDanglingOutputSymlink(link); err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("checkDanglingOutputSymlink(file parent) = %v, want not a directory error", err)
		}
	})

	t.Run("dangling symlink with missing parent reports broken symlink", func(t *testing.T) {
		dir := t.TempDir()
		link := filepath.Join(dir, "a.log")
		if err := os.Symlink(filepath.Join(dir, "no-such-dir", "child.log"), link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := checkDanglingOutputSymlink(link); err == nil || !strings.Contains(err.Error(), "is a broken symlink") {
			t.Errorf("checkDanglingOutputSymlink(missing parent) = %v, want broken symlink error", err)
		}
	})

	t.Run("dangling symlink into writable existing parent succeeds", func(t *testing.T) {
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "target")
		mkdirRunOutputTest(t, targetDir)
		link := filepath.Join(dir, "a.log")
		if err := os.Symlink(filepath.Join(targetDir, "new.log"), link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := checkDanglingOutputSymlink(link); err != nil {
			t.Errorf("checkDanglingOutputSymlink(writable parent) = %v, want nil", err)
		}
	})
}

func TestValidateDoctorAndPreflight_SanitizesSlashTargetNameWithSafeFileName(t *testing.T) {
	t.Run("owner/repo passes when safe output dir is writable", func(t *testing.T) {
		dir := t.TempDir()
		cfg := fmt.Sprintf("write-directory: %q\ntargets:\n  owner/repo:\n    plugin: acme/a\n%s", dir, validPolicy)
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

		expectNoFindings(t, validateConfig(""))
		if err := preflightRunOutputs(); err != nil {
			t.Errorf("preflightRunOutputs() = %v, want nil", err)
		}
		if check := doctorCheckConfig(); check.Status != doctorOK {
			t.Errorf("doctorCheckConfig() = %+v, want ok", check)
		}
		if check := doctorCheckWriteDirectory(); check.Status != doctorOK {
			t.Errorf("doctorCheckWriteDirectory() = %+v, want ok", check)
		}
	})

	t.Run("owner/repo probes owner_repo output paths", func(t *testing.T) {
		dir := t.TempDir()
		blockedLog := filepath.Join(dir, "owner_repo", "owner_repo.log")
		blockedYAML := filepath.Join(dir, "owner_repo", "owner_repo.yaml")
		mkdirRunOutputTest(t, blockedLog)
		mkdirRunOutputTest(t, blockedYAML)

		cfg := fmt.Sprintf("write-directory: %q\ntargets:\n  owner/repo:\n    plugin: acme/a\n%s", dir, validPolicy)
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

		report := validateConfig("")
		if n := report.count(severityError); n != 2 {
			t.Fatalf("got %d error(s), want 2\n%s", n, messages(report))
		}
		expectFinding(t, report, severityError, "targets.owner/repo.write-directory", "pvtr run cannot write output file "+blockedLog)
		expectFinding(t, report, severityError, "targets.owner/repo.write-directory", "pvtr run cannot write output file "+blockedYAML)

		err := preflightRunOutputs()
		if err == nil || !strings.Contains(err.Error(), blockedLog) || !strings.Contains(err.Error(), blockedYAML) {
			t.Errorf("preflightRunOutputs() = %v, want errors for %s and %s", err, blockedLog, blockedYAML)
		}

		check := doctorCheckWriteDirectory()
		if check.Status != doctorFail || !strings.Contains(strings.Join(check.Findings, "\n"), blockedLog) {
			t.Errorf("doctorCheckWriteDirectory() = %+v, want fail reporting %s", check, blockedLog)
		}
	})
}

func TestNonLocalTargetNamesRejectedByValidateDoctorAndRunPreflight(t *testing.T) {
	nonLocal := []string{"..", "../escape", "/abs"}
	for _, targetName := range nonLocal {
		t.Run(targetName, func(t *testing.T) {
			dir := t.TempDir()
			cfg := fmt.Sprintf("write-directory: %q\ntargets:\n  %q:\n    plugin: acme/a\n%s", dir, targetName, validPolicy)
			loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

			report := validateConfig("")
			if n := report.count(severityError); n != 1 {
				t.Fatalf("validateConfig got %d error(s), want 1\n%s", n, messages(report))
			}
			expectFinding(t, report, severityError, "targets."+targetName, "not a local path")

			cfgCheck := doctorCheckConfig()
			if cfgCheck.Status != doctorFail || !strings.Contains(strings.Join(cfgCheck.Findings, "\n"), "not a local path") {
				t.Errorf("doctorCheckConfig() = %+v, want fail reporting non-local target name", cfgCheck)
			}

			wdCheck := doctorCheckWriteDirectory()
			if wdCheck.Status != doctorFail || !strings.Contains(wdCheck.Detail+strings.Join(wdCheck.Findings, "\n"), "not a local path") {
				t.Errorf("doctorCheckWriteDirectory() = %+v, want fail reporting non-local target name", wdCheck)
			}

			err := preflightRunOutputs()
			if err == nil || !strings.Contains(err.Error(), "not a local path") {
				t.Fatalf("preflightRunOutputs() = %v, want non-local target name error", err)
			}
			var exitErr *exitCodeError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(command.BadUsage) {
				t.Errorf("preflightRunOutputs() exit code = %v, want BadUsage (%d)", err, command.BadUsage)
			}
		})
	}

	t.Run("non-local target name is still rejected when write is false", func(t *testing.T) {
		dir := t.TempDir()
		cfg := fmt.Sprintf("write: false\nwrite-directory: %q\ntargets:\n  ../escape:\n    plugin: acme/a\n%s", dir, validPolicy)
		loadConfig(t, cfg, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.../escape", "not a local path")

		if err := preflightRunOutputs(); err == nil || !strings.Contains(err.Error(), "not a local path") {
			t.Errorf("preflightRunOutputs() with write=false = %v, want non-local target name error", err)
		}
	})
}
