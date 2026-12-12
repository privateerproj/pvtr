package e2e

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withPluginDir returns a copy of e with its own empty plugin directory, so a
// test can check exactly what one command wrote there.
func (e *env) withPluginDir(t *testing.T) *env {
	t.Helper()
	c := *e
	c.bin = filepath.Join(t.TempDir(), "plugins")
	return &c
}

// snapshot reads every file under dir, keyed by its path relative to dir. A
// missing dir is an empty snapshot.
func snapshot(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && path == dir {
				return filepath.SkipDir
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		files[rel] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// assertUnchanged fails if the plugin directory differs from before.
func assertUnchanged(t *testing.T, dir string, before map[string][]byte) {
	t.Helper()
	after := snapshot(t, dir)
	for name, data := range after {
		if old, ok := before[name]; !ok {
			t.Errorf("a refused install wrote %s", name)
		} else if !bytes.Equal(old, data) {
			t.Errorf("a refused install changed %s:\n%s", name, data)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			t.Errorf("a refused install removed %s", name)
		}
	}
}

// seedManifest writes an empty plugins.json, so a refused install can be seen
// to leave an existing manifest byte for byte as it was.
func seedManifest(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins.json"), []byte("{\"plugins\":{}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestHub_InstallRefusals runs installs the hub cannot back and checks each is
// refused for the right reason, with the plugin directory and its manifest
// left exactly as they were.
func TestHub_InstallRefusals(t *testing.T) {
	e := newEnv(t)

	for _, tc := range []struct {
		name  string
		setup func(h *fakeHub)
		arg   string
		want  string
		// offline is set when the coordinate is refused before any request.
		offline bool
	}{
		{
			name: "a plugin the hub does not have",
			arg:  "acme/missing",
			want: "plugin not found on grc.store: acme/missing",
		},
		{
			name:  "a version the hub does not have",
			setup: func(h *fakeHub) { h.publish("acme", "scanner", "1.2.0", h.indexDigest()) },
			arg:   "acme/scanner@9.9.9",
			want:  `has no version "9.9.9" (latest is 1.2.0)`,
		},
		{
			name: "a hub that advertises no registry",
			setup: func(h *fakeHub) {
				h.publish("acme", "scanner", "1.2.0", h.indexDigest())
				h.setNoRegistry(true)
			},
			arg:  "acme/scanner",
			want: "did not advertise registry_url",
		},
		{
			name:  "a registry index that differs from the one the hub recorded",
			setup: func(h *fakeHub) { h.publish("acme", "scanner", "1.2.0", "sha256:"+strings.Repeat("0", 64)) },
			arg:   "acme/scanner",
			want:  "registry diverged from hub",
		},
		{
			name:  "an index with no signature",
			setup: func(h *fakeHub) { h.publish("acme", "scanner", "1.2.0", h.indexDigest()) },
			arg:   "acme/scanner",
			want:  "plugin index is not signed",
		},
		{
			name: "a first install with no signer identity",
			setup: func(h *fakeHub) {
				h.setPlugin("acme/scanner", pluginRecord{
					Namespace: "acme", PluginID: "scanner", LatestVersion: "1.2.0",
					Releases: []pluginRelease{{Version: "1.2.0", IndexDigest: h.indexDigest()}},
				})
			},
			arg:  "acme/scanner",
			want: "hub did not declare a signer identity",
		},
		{
			// The record names the reserved local namespace, so installing it
			// would write into the tree --local installs use. pvtr refuses any
			// record that is not for the plugin it asked about.
			name: "a hub record for a different plugin",
			setup: func(h *fakeHub) {
				h.setPlugin("acme/scanner", pluginRecord{
					Namespace: "local", PluginID: "scanner", LatestVersion: "1.2.0",
					Releases: []pluginRelease{{Version: "1.2.0", IndexDigest: h.indexDigest()}},
				})
			},
			arg:  "acme/scanner",
			want: `grc.store answered for a different plugin: requested acme/scanner, got "local/scanner"`,
		},
		{
			name:    "a coordinate in a reserved namespace",
			arg:     "local/scanner",
			want:    `namespace "local" is reserved`,
			offline: true,
		},
		{
			name:    "a coordinate that is not valid",
			arg:     "Not A/plugin",
			want:    `invalid namespace "Not A"`,
			offline: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHub(t)
			if tc.setup != nil {
				tc.setup(h)
			}
			pe := e.withPluginDir(t)
			seedManifest(t, pe.bin)
			before := snapshot(t, pe.bin)

			r := pe.run(t, nil, "--hub-url", h.URL(), "install", tc.arg)
			if r.code == testPass {
				t.Fatalf("install %s succeeded:\n%s", tc.arg, r)
			}
			if !strings.Contains(r.stderr, tc.want) {
				t.Errorf("expected %q in the error:\n%s", tc.want, r)
			}
			if strings.Contains(r.stdout, "Successfully installed") {
				t.Errorf("reported an install it refused:\n%s", r)
			}
			if tc.offline && len(h.seen()) > 0 {
				t.Errorf("an invalid coordinate reached the hub: %v", h.seen())
			}
			assertUnchanged(t, pe.bin, before)
		})
	}
}

// An unsigned index is refused only after pvtr has really pulled it from the
// registry the hub advertised, so the refusal comes from verification and not
// from an earlier step.
func TestHub_InstallPullsFromAdvertisedRegistry(t *testing.T) {
	e := newEnv(t)
	h := newFakeHub(t)
	h.publish("acme", "scanner", "1.2.0", h.indexDigest())

	r := e.withPluginDir(t).run(t, nil, "--hub-url", h.URL(), "install", "acme/scanner")
	if r.code == testPass {
		t.Fatalf("install of an unsigned plugin succeeded:\n%s", r)
	}
	for _, prefix := range []string{
		"/v1/plugins/acme/scanner",
		"/.well-known/grc-store-configuration",
		"/v2/acme/plugins/scanner/manifests/1.2.0",
		"/v2/acme/plugins/scanner/referrers/",
	} {
		if !h.sawPrefix(prefix) {
			t.Errorf("expected a request to %s, saw %v", prefix, h.seen())
		}
	}
	if !strings.Contains(r.stdout, "Pulling acme/scanner:1.2.0 from "+strings.TrimPrefix(h.URL(), "http://")) {
		t.Errorf("expected the pull from the advertised registry to be reported:\n%s", r)
	}
}
