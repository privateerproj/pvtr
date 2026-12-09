package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests run the pvtr binary against fakeHub, a local grc.store hub and
// registry, so they need neither the network nor a templates checkout. They
// cover what pvtr does with the hub's answers: what it lists, which hub URL
// wins, and that every install the hub cannot back with a signed, matching
// index is refused without writing anything.

func TestHub_ListInstallable(t *testing.T) {
	e := newEnv(t)

	t.Run("lists what the hub publishes", func(t *testing.T) {
		h := newFakeHub(t)
		h.publish("acme", "scanner", "1.2.0", h.indexDigest())
		h.publish("acme", "auditor", "0.3.1", h.indexDigest())

		r := e.run(t, nil, "--hub-url", h.URL(), "list", "--installable")
		if r.code != testPass {
			t.Fatalf("list --installable failed:\n%s", r)
		}
		for _, want := range []string{"Plugins that can be installed:", "  - acme/scanner\n", "  - acme/auditor\n"} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("expected %q in:\n%s", want, r)
			}
		}
		if !h.sawPrefix("/v1/plugins") {
			t.Errorf("the hub listing was never requested: %v", h.seen())
		}
	})

	t.Run("skips an entry with no coordinate", func(t *testing.T) {
		h := newFakeHub(t)
		h.publish("acme", "scanner", "1.2.0", h.indexDigest())
		h.listing = append(h.listing, listingItem{LatestVersion: "1.0.0"})

		r := e.run(t, nil, "--hub-url", h.URL(), "list", "--installable")
		if r.code != testPass {
			t.Fatalf("list --installable failed:\n%s", r)
		}
		if strings.Count(r.stdout, "  - ") != 1 || strings.Contains(r.stdout, "  - /") {
			t.Errorf("expected only acme/scanner listed:\n%s", r)
		}
	})

	t.Run("says so when the hub publishes nothing", func(t *testing.T) {
		h := newFakeHub(t)
		r := e.run(t, nil, "--hub-url", h.URL(), "list", "--installable")
		if r.code != testPass {
			t.Fatalf("list --installable failed:\n%s", r)
		}
		if !strings.Contains(r.stdout, "(no plugins published on "+h.URL()+" yet)") {
			t.Errorf("expected the empty-hub message naming the hub:\n%s", r)
		}
	})

	t.Run("fails when the hub returns an error", func(t *testing.T) {
		h := newFakeHub(t)
		h.listingStatus = 500
		r := e.run(t, nil, "--hub-url", h.URL(), "list", "--installable")
		if r.code == testPass {
			t.Fatalf("list --installable passed against a failing hub:\n%s", r)
		}
		if !strings.Contains(r.stderr, "status 500") {
			t.Errorf("expected the hub's status in the error:\n%s", r)
		}
		if strings.Contains(r.stdout, "Plugins that can be installed") {
			t.Errorf("printed a listing it could not load:\n%s", r)
		}
	})

	t.Run("fails when the hub cannot be reached", func(t *testing.T) {
		r := e.run(t, nil, "--hub-url", unreachableHub, "list", "--installable")
		if r.code == testPass {
			t.Fatalf("list --installable passed with no hub:\n%s", r)
		}
		if !strings.Contains(r.stderr, unreachableHub) {
			t.Errorf("expected the error to name the hub it tried:\n%s", r)
		}
	})
}

// TestHub_URLPrecedence checks which hub pvtr talks to when the hub URL is
// set in more than one place: --hub-url, then PVTR_HUB_URL, then hub-url in
// the config file.
func TestHub_URLPrecedence(t *testing.T) {
	e := newEnv(t)
	flagHub, envHub, configHub := newFakeHub(t), newFakeHub(t), newFakeHub(t)
	cfg := filepath.Join(e.work, "hub-config.yml")
	if err := os.WriteFile(cfg, []byte("hub-url: "+configHub.URL()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		env  []string
		args []string
		want *fakeHub
	}{
		{"the config file alone", nil, []string{"-c", cfg}, configHub},
		{"PVTR_HUB_URL over the config file", []string{"PVTR_HUB_URL=" + envHub.URL()}, []string{"-c", cfg}, envHub},
		{"--hub-url over PVTR_HUB_URL and the config file", []string{"PVTR_HUB_URL=" + envHub.URL()}, []string{"-c", cfg, "--hub-url", flagHub.URL()}, flagHub},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[*fakeHub]int{flagHub: len(flagHub.seen()), envHub: len(envHub.seen()), configHub: len(configHub.seen())}
			r := e.run(t, tc.env, append(tc.args, "list", "--installable")...)
			if r.code != testPass {
				t.Fatalf("list --installable failed:\n%s", r)
			}
			for hub, n := range before {
				contacted := len(hub.seen()) > n
				if hub == tc.want && !contacted {
					t.Errorf("expected %s to be contacted", hub.URL())
				}
				if hub != tc.want && contacted {
					t.Errorf("%s was contacted, want only %s", hub.URL(), tc.want.URL())
				}
			}
		})
	}
}
