package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/pluginkit"
	"github.com/privateerproj/privateer-sdk/shared"
)

// These tests run the compiled pvtr binary's `publish` subcommand across CLI
// usage errors, GoReleaser dist loading, binary and publish-manifest checks,
// hub preflight gates, --registry overrides, and hub discovery/auth failures.
// Everything runs inside the sandbox against fakeHub or unreachableHub, so it
// needs no network access, templates checkout, or credentials.

const publishManifestEnv = "E2E_PUBLISH_MANIFEST"

func TestPublish(t *testing.T) {
	e := newEnv(t)

	t.Run("usage errors", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			args    []string
			wantErr string
		}{
			{
				name:    "unknown flag exits BadUsage with usage",
				args:    []string{"publish", "--no-such-flag"},
				wantErr: "unknown flag: --no-such-flag",
			},
			{
				name:    "unexpected positional argument exits BadUsage with usage",
				args:    []string{"publish", "unexpected-arg"},
				wantErr: `unknown command "unexpected-arg" for "pvtr publish"`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := newFakeHub(t)
				r := e.run(t, nil, append([]string{"--hub-url", h.URL()}, tc.args...)...)

				if r.code != badUsage {
					t.Errorf("exit %d, want %d:\n%s", r.code, badUsage, r)
				}
				if r.stdout != "" {
					t.Errorf("expected empty stdout on usage error:\n%s", r)
				}
				for _, want := range []string{"Error:", tc.wantErr, "Usage:", "pvtr publish [flags]"} {
					if !strings.Contains(r.stderr, want) {
						t.Errorf("expected %q in stderr:\n%s", want, r)
					}
				}
				if len(h.seen()) != 0 {
					t.Errorf("usage error should not contact the hub, saw %v", h.seen())
				}
			})
		}
	})

	t.Run("config and dist failures", func(t *testing.T) {
		t.Run("malformed active config fails before reading dist", func(t *testing.T) {
			h := newFakeHub(t)
			cfg := filepath.Join(t.TempDir(), "broken.yml")
			if err := os.WriteFile(cfg, []byte("targets: [\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			r := e.run(t, nil, "-c", cfg, "--hub-url", h.URL(), "publish", "--dist", t.TempDir())

			assertPublishRuntimeFailure(t, r, "could not be read")
			if strings.Contains(r.stderr, "loading GoReleaser build") {
				t.Errorf("malformed config should fail before loading dist:\n%s", r)
			}
			if len(h.seen()) != 0 {
				t.Errorf("malformed config should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("missing default dist directory", func(t *testing.T) {
			h := newFakeHub(t)
			r := e.run(t, nil, "--hub-url", h.URL(), "publish")

			assertPublishRuntimeFailure(t, r, "loading GoReleaser build from dist", "metadata.json")
			if len(h.seen()) != 0 {
				t.Errorf("missing dist should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("empty explicit --dist directory", func(t *testing.T) {
			h := newFakeHub(t)
			distDir := t.TempDir()
			r := e.run(t, nil, "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishRuntimeFailure(t, r, "loading GoReleaser build from "+distDir, "metadata.json")
			if len(h.seen()) != 0 {
				t.Errorf("empty dist should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("metadata.json missing version", func(t *testing.T) {
			h := newFakeHub(t)
			distDir := t.TempDir()
			writeDistFile(t, distDir, "metadata.json", `{"project_name":"demo"}`)
			writeDistFile(t, distDir, "artifacts.json", `[]`)

			r := e.run(t, nil, "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishRuntimeFailure(t, r, "metadata.json has no version")
			if len(h.seen()) != 0 {
				t.Errorf("invalid metadata should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("artifacts.json with no binary entries", func(t *testing.T) {
			h := newFakeHub(t)
			distDir := t.TempDir()
			writeDistFile(t, distDir, "metadata.json", `{"version":"1.2.3","project_name":"demo"}`)
			writeDistFile(t, distDir, "artifacts.json", `[{"name":"checksums.txt","path":"dist/checksums.txt","type":"Checksum"}]`)

			r := e.run(t, nil, "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishRuntimeFailure(t, r, "no binary artifacts found")
			if len(h.seen()) != 0 {
				t.Errorf("empty artifacts should not contact the hub, saw %v", h.seen())
			}
		})
	})

	t.Run("binary and manifest validation", func(t *testing.T) {
		// Compile the real SDK fixture plugin once so binary verification and
		// publish-manifest execution run against a genuine SDK-built binary.
		builtFixture := filepath.Join(t.TempDir(), exe("output-fixture"))
		build := exec.Command("go", "build", "-o", builtFixture, "./test/e2e/testdata/output-plugin")
		build.Dir = e.repo
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("building output-plugin fixture: %v\n%s", err, out)
		}

		t.Run("non-plugin binary is rejected before execution", func(t *testing.T) {
			h := newFakeHub(t)
			stub := filepath.Join(t.TempDir(), exe("not-a-plugin"))
			if err := os.WriteFile(stub, []byte("not a privateer plugin\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			distDir := makeDistDir(t, "1.2.3", runtime.GOOS, runtime.GOARCH, "not-a-plugin", stub)

			r := e.run(t, nil, "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishRuntimeFailure(t, r, "is not a Privateer plugin (missing the go-plugin handshake marker)")
			if len(h.seen()) != 0 {
				t.Errorf("non-plugin binary should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("dist missing host-platform binary fails cleanly", func(t *testing.T) {
			h := newFakeHub(t)
			otherOS, otherArch := "linux", "386"
			if runtime.GOOS == otherOS && runtime.GOARCH == otherArch {
				otherOS, otherArch = "darwin", "arm64"
			}
			distDir := makeDistDir(t, "1.2.3", otherOS, otherArch, "output-fixture", builtFixture)

			r := e.run(t, nil, "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishRuntimeFailure(t, r, "reading publish manifest from the plugin", "no binary for host "+runtime.GOOS+"/"+runtime.GOARCH)
			if len(h.seen()) != 0 {
				t.Errorf("missing host binary should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("SDK plugin without orchestrator.Publisher fails publish-manifest", func(t *testing.T) {
			h := newFakeHub(t)
			distDir := makeDistDir(t, "1.2.3", runtime.GOOS, runtime.GOARCH, "output-fixture", builtFixture)

			r := e.run(t, nil, "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishRuntimeFailure(t, r, "reading publish manifest from the plugin", "Publisher")
			if len(h.seen()) != 0 {
				t.Errorf("manifest failure should not contact the hub, saw %v", h.seen())
			}
		})
	})

	t.Run("preflight, registry override, and hub failures", func(t *testing.T) {
		// Compile a tiny stdlib-only helper binary that embeds the SDK go-plugin
		// handshake cookie and emits the test's PublishManifest JSON from
		// publishManifestEnv when invoked with `publish-manifest`. This lets us
		// exercise post-manifest gates (--registry, preflight, hub discovery, auth)
		// through the real compiled pvtr binary on every OS with zero network access.
		stubBin := buildPublishManifestStub(t)
		distDir := makeDistDir(t, "1.2.3", runtime.GOOS, runtime.GOARCH, "scanner", stubBin)

		validManifest := pluginkit.PublishManifest{
			Coordinate: "acme/scanner",
			License:    "Apache-2.0",
			Evaluates: []pluginkit.EvaluatesDeclaration{
				{
					Catalog:        "acme/baseline",
					CatalogVersion: "1.0.0",
					RequirementIDs: []string{"ACME.C01.TR01"},
				},
			},
		}

		manifestEnv := func(t *testing.T, m pluginkit.PublishManifest) []string {
			t.Helper()
			data, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			return []string{publishManifestEnv + "=" + string(data)}
		}

		t.Run("missing license fails hub preflight before hub contact", func(t *testing.T) {
			h := newFakeHub(t)
			m := validManifest
			m.License = ""

			r := e.run(t, manifestEnv(t, m), "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishFailureNoUsage(t, r, "declared no license")
			if len(h.seen()) != 0 {
				t.Errorf("missing license should fail before hub discovery, saw %v", h.seen())
			}
		})

		t.Run("invalid SPDX license fails before assembly or hub contact", func(t *testing.T) {
			h := newFakeHub(t)
			m := validManifest
			m.License = "Not-A-Valid-SPDX-1.0"

			r := e.run(t, manifestEnv(t, m), "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishFailureNoUsage(t, r, "not a valid SPDX expression")
			if len(h.seen()) != 0 {
				t.Errorf("invalid SPDX license should fail before hub discovery, saw %v", h.seen())
			}
		})

		t.Run("empty evaluates list fails hub preflight before hub contact", func(t *testing.T) {
			h := newFakeHub(t)
			m := validManifest
			m.Evaluates = nil

			r := e.run(t, manifestEnv(t, m), "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishFailureNoUsage(t, r, "plugin is not publishable", "must declare what it evaluates")
			if len(h.seen()) != 0 {
				t.Errorf("empty evaluates should fail before hub discovery, saw %v", h.seen())
			}
		})

		t.Run("--registry without scheme is rejected before hub contact", func(t *testing.T) {
			h := newFakeHub(t)

			r := e.run(t, manifestEnv(t, validManifest), "--hub-url", h.URL(), "publish", "--dist", distDir, "--registry", "localhost:5000")

			assertPublishFailureNoUsage(t, r, "must include a scheme")
			if len(h.seen()) != 0 {
				t.Errorf("invalid --registry should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("--registry with unsupported scheme is rejected before hub contact", func(t *testing.T) {
			h := newFakeHub(t)

			r := e.run(t, manifestEnv(t, validManifest), "--hub-url", h.URL(), "publish", "--dist", distDir, "--registry", "ftp://registry.example")

			assertPublishFailureNoUsage(t, r, "must be http or https")
			if len(h.seen()) != 0 {
				t.Errorf("unsupported --registry scheme should not contact the hub, saw %v", h.seen())
			}
		})

		t.Run("--registry override skips hub and fails cleanly when unreachable", func(t *testing.T) {
			h := newFakeHub(t)

			r := e.run(t, manifestEnv(t, validManifest), "--hub-url", h.URL(), "publish", "--dist", distDir, "--registry", unreachableHub)

			assertPublishFailureNoUsage(t, r, "pushing index:")
			for _, want := range []string{
				"Loaded acme/scanner version 1.2.3",
				"Assembled index sha256:",
				"(--registry override; anonymous, no sync)",
			} {
				if !strings.Contains(r.stdout, want) {
					t.Errorf("expected %q in stdout:\n%s", want, r)
				}
			}
			if len(h.seen()) != 0 {
				t.Errorf("--registry override should skip hub discovery, saw %v", h.seen())
			}
		})

		t.Run("unreachable hub fails at hub discovery after assembling index", func(t *testing.T) {
			r := e.run(t, manifestEnv(t, validManifest), "--hub-url", unreachableHub, "publish", "--dist", distDir)

			assertPublishFailureNoUsage(t, r, "hub discovery:")
			if !strings.Contains(r.stdout, "Assembled index sha256:") {
				t.Errorf("expected index assembly progress on stdout before hub discovery:\n%s", r)
			}
		})

		t.Run("hub discovery without registry_url fails cleanly", func(t *testing.T) {
			h := newFakeHub(t)
			h.setNoRegistry(true)

			r := e.run(t, manifestEnv(t, validManifest), "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishFailureNoUsage(t, r, "hub discovery:", "did not advertise registry_url")
			if !h.sawPrefix("/.well-known/grc-store-configuration") {
				t.Errorf("expected hub discovery request, saw %v", h.seen())
			}
		})

		t.Run("unauthenticated publish fails after hub discovery", func(t *testing.T) {
			h := newFakeHub(t)

			r := e.run(t, manifestEnv(t, validManifest), "--hub-url", h.URL(), "publish", "--dist", distDir)

			assertPublishFailureNoUsage(t, r, "authentication required to publish")
			if !h.sawPrefix("/.well-known/grc-store-configuration") {
				t.Errorf("expected hub discovery request before auth check, saw %v", h.seen())
			}
		})
	})
}

func assertPublishRuntimeFailure(t *testing.T, r result, wantErrs ...string) {
	t.Helper()
	if r.stdout != "" {
		t.Errorf("expected empty stdout on early failure:\n%s", r)
	}
	assertPublishFailureNoUsage(t, r, wantErrs...)
}

func assertPublishFailureNoUsage(t *testing.T, r result, wantErrs ...string) {
	t.Helper()
	if r.code != testFail {
		t.Errorf("exit %d, want %d:\n%s", r.code, testFail, r)
	}
	if !strings.Contains(r.stderr, "Error:") {
		t.Errorf("expected Error: prefix in stderr:\n%s", r)
	}
	for _, want := range wantErrs {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("expected %q in stderr:\n%s", want, r)
		}
	}
	if strings.Contains(r.stdout+r.stderr, "Usage:") {
		t.Errorf("expected usage text to be suppressed on runtime error:\n%s", r)
	}
}

func writeDistFile(t *testing.T, distDir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(distDir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeDistDir(t *testing.T, version, goos, goarch, binaryName, srcBinary string) string {
	t.Helper()
	distDir := t.TempDir()
	binDir := filepath.Join(distDir, fmt.Sprintf("%s_%s_%s", binaryName, goos, goarch))
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	entrypoint := binaryName
	if goos == "windows" {
		entrypoint += ".exe"
	}
	data, err := os.ReadFile(srcBinary)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(binDir, entrypoint)
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}

	meta, err := json.Marshal(map[string]string{
		"version":      version,
		"tag":          "v" + version,
		"project_name": binaryName,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeDistFile(t, distDir, "metadata.json", string(meta))

	relPath := filepath.ToSlash(filepath.Join("dist", filepath.Base(binDir), entrypoint))
	arts, err := json.Marshal([]map[string]any{
		{
			"name":   entrypoint,
			"path":   relPath,
			"goos":   goos,
			"goarch": goarch,
			"type":   "Binary",
			"extra": map[string]any{
				"Binary": entrypoint,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeDistFile(t, distDir, "artifacts.json", string(arts))
	return distDir
}

func buildPublishManifestStub(t *testing.T) string {
	t.Helper()
	hc := shared.GetHandshakeConfig()
	dir := t.TempDir()
	src := fmt.Sprintf(`package main

import (
	"fmt"
	"os"
)

var handshakeMarker = %q + "\x00" + %q

func main() {
	if len(os.Args) > 1 && os.Args[1] == %q {
		fmt.Println(os.Getenv(%q))
		return
	}
	fmt.Fprintln(os.Stderr, handshakeMarker)
}
`, hc.MagicCookieKey, hc.MagicCookieValue, pluginkit.PublishManifestCommand, publishManifestEnv)

	srcPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, exe("publish-stub"))
	cmd := exec.Command("go", "build", "-o", outPath, srcPath)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building publish manifest stub: %v\n%s", err, out)
	}
	return outPath
}
