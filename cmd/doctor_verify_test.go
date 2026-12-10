package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

// doctorBinaryDigest is the digest doctorInstall's placeholder binary hashes to.
func doctorBinaryDigest() string {
	sum := sha256.Sum256([]byte("#!/bin/sh\n"))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// doctorRecorded is a grc.store plugin whose install recorded its binary digest.
func doctorRecorded(coord, version string) manifestPlugin {
	p := doctorGrcPlugin(coord, version)
	p.BinaryDigest = doctorBinaryDigest()
	return p
}

func checkPluginBinaries(t *testing.T, binDir string) doctorCheck {
	t.Helper()
	manifest, err := loadManifestPlugins(binDir)
	return doctorCheckPluginBinaries(manifest, err)
}

func TestDoctorCheckPluginBinaries(t *testing.T) {
	t.Run("nothing installed", func(t *testing.T) {
		binDir := doctorEnv(t)
		expectDoctorCheck(t, checkPluginBinaries(t, binDir), doctorSkip, "no plugins installed")
	})

	t.Run("plugins.json does not parse", func(t *testing.T) {
		binDir := doctorEnv(t)
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		writeManifest(t, binDir, "not json")
		expectDoctorCheck(t, checkPluginBinaries(t, binDir), doctorSkip, "does not parse")
	})

	t.Run("every binary matches", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{
			doctorRecorded("acme/a", "1.0.0"),
			doctorRecorded("acme/b", "2.0.0"),
		})
		check := checkPluginBinaries(t, binDir)
		expectDoctorCheck(t, check, doctorOK, "2 binaries checked, all match plugins.json")
		if len(check.Findings) != 0 {
			t.Errorf("unexpected findings %q", check.Findings)
		}
	})

	t.Run("modified binary fails", func(t *testing.T) {
		binDir := doctorEnv(t)
		modified := doctorRecorded("acme/b", "2.0.0")
		doctorInstall(t, binDir, []manifestPlugin{doctorRecorded("acme/a", "1.0.0"), modified})
		if err := os.WriteFile(filepath.Join(binDir, modified.BinaryPath), []byte("#!/bin/sh\necho changed\n"), 0o755); err != nil {
			t.Fatalf("rewrite binary: %v", err)
		}
		check := checkPluginBinaries(t, binDir)
		expectDoctorCheck(t, check, doctorFail, "1 of 2 binaries failed verification")
		expectDoctorFinding(t, check, "acme/b@2.0.0: modified")
		if check.Fix == "" {
			t.Error("a failed check has no fix")
		}
	})

	t.Run("missing binary fails", func(t *testing.T) {
		binDir := doctorEnv(t)
		gone := doctorRecorded("acme/a", "1.0.0")
		doctorInstall(t, binDir, []manifestPlugin{gone}, gone.BinaryPath)
		check := checkPluginBinaries(t, binDir)
		expectDoctorCheck(t, check, doctorFail, "1 of 1 binary failed verification")
		expectDoctorFinding(t, check, "acme/a@1.0.0: missing")
	})

	t.Run("no recorded digest warns", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{
			doctorRecorded("acme/a", "1.0.0"),
			doctorGrcPlugin("acme/old", "0.9.0"),
		})
		check := checkPluginBinaries(t, binDir)
		expectDoctorCheck(t, check, doctorWarn, "1 of 2 binaries installed without a recorded digest")
		expectDoctorFinding(t, check, "acme/old@0.9.0: unrecorded")
	})

	t.Run("require-signed-plugins refuses unsigned entries", func(t *testing.T) {
		binDir := doctorEnv(t)
		viper.Set("require-signed-plugins", true)
		doctorInstall(t, binDir, []manifestPlugin{doctorRecorded("acme/a", "1.0.0")})
		check := checkPluginBinaries(t, binDir)
		expectDoctorCheck(t, check, doctorFail, "failed verification")
		expectDoctorFinding(t, check, "acme/a@1.0.0: refused")
	})
}

// TestRunDoctor_PluginBinariesFailMakesUnhealthy checks a tampered binary
// turns the whole report unhealthy, so pvtr doctor exits 1 in CI.
func TestRunDoctor_PluginBinariesFailMakesUnhealthy(t *testing.T) {
	binDir := doctorEnv(t)
	p := doctorRecorded("acme/a", "1.0.0")
	doctorInstall(t, binDir, []manifestPlugin{p})
	if err := os.WriteFile(filepath.Join(binDir, p.BinaryPath), []byte("tampered"), 0o755); err != nil {
		t.Fatalf("rewrite binary: %v", err)
	}
	c := newTestCLI(nil, "", "", "")
	report := c.runDoctor(t.Context(), true)
	if report.Healthy {
		t.Fatal("report is healthy with a tampered binary")
	}
	for _, check := range report.Checks {
		if check.Name == "plugin-binaries" {
			expectDoctorCheck(t, check, doctorFail, "failed verification")
			return
		}
	}
	t.Fatal("no plugin-binaries check in the report")
}
