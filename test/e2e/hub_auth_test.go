package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	authHubIssuer   = "https://auth.example.test/realms/hub"
	authOtherIssuer = "https://auth.example.test/realms/other"
)

// seedAuthCredentials writes a pvtr credential store under a temporary
// XDG_DATA_HOME containing one entry per issuer, and returns both the
// XDG_DATA_HOME directory and the credentials.json path.
func seedAuthCredentials(t *testing.T, issuers ...string) (string, string) {
	t.Helper()
	xdgDir := filepath.Join(t.TempDir(), "xdg")
	credPath := filepath.Join(xdgDir, "pvtr", "credentials.json")
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	entries := make([]string, 0, len(issuers))
	for _, iss := range issuers {
		entries = append(entries, fmt.Sprintf(
			`%q:{"issuer":%q,"access_token":"a","refresh_token":"r","expires_at":"2099-01-01T00:00:00Z"}`,
			iss, iss,
		))
	}
	data := `{"version":1,"credentials":{` + strings.Join(entries, ",") + `}}`
	if err := os.WriteFile(credPath, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return xdgDir, credPath
}

// newOIDCHub starts a local server serving /.well-known/grc-store-configuration
// with the given OIDC fields (empty strings are omitted from the JSON).
func newOIDCHub(t *testing.T, issuer, clientID string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/grc-store-configuration" {
			http.NotFound(w, r)
			return
		}
		baseURL := "http://" + r.Host
		doc := map[string]string{
			"hub_url":      baseURL,
			"registry_url": baseURL,
			"api_version":  "v1",
		}
		if issuer != "" {
			doc["oidc_issuer"] = issuer
		}
		if clientID != "" {
			doc["oidc_cli_client_id"] = clientID
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHub_LoginFailurePaths(t *testing.T) {
	e := newEnv(t)

	t.Run("unreachable hub fails cleanly without usage", func(t *testing.T) {
		r := e.run(t, nil, "--hub-url", unreachableHub, "login")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on login failure:\n%s", r)
		}
		for _, want := range []string{"Error:", "hub discovery", unreachableHub} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on runtime error:\n%s", r)
		}
	})

	t.Run("hub advertising no OIDC issuer fails cleanly", func(t *testing.T) {
		h := newFakeHub(t)
		r := e.run(t, nil, "--hub-url", h.URL(), "login")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on login failure:\n%s", r)
		}
		if !h.sawPrefix("/.well-known/grc-store-configuration") {
			t.Errorf("expected hub discovery request, saw %v", h.seen())
		}
		for _, want := range []string{"Error:", "does not advertise an OIDC issuer", h.URL()} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on runtime error:\n%s", r)
		}
	})

	t.Run("hub advertising issuer without client ID fails cleanly", func(t *testing.T) {
		srv := newOIDCHub(t, authHubIssuer, "")
		r := e.run(t, nil, "--hub-url", srv.URL, "login")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on login failure:\n%s", r)
		}
		for _, want := range []string{"Error:", "oidc_cli_client_id"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on runtime error:\n%s", r)
		}
	})

	t.Run("invalid hub URL fails without usage", func(t *testing.T) {
		r := e.run(t, nil, "--hub-url", "ftp://invalid.example", "login")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on invalid hub URL:\n%s", r)
		}
		for _, want := range []string{"Error:", "hub-url must start with http:// or https://"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on invalid hub URL:\n%s", r)
		}
	})

	t.Run("malformed config refuses login without contacting the hub", func(t *testing.T) {
		h := newFakeHub(t)
		cfg := filepath.Join(t.TempDir(), "broken.yml")
		if err := os.WriteFile(cfg, []byte("targets: [\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		r := e.run(t, nil, "-c", cfg, "--hub-url", h.URL(), "login")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on config error:\n%s", r)
		}
		if len(h.seen()) != 0 {
			t.Errorf("login contacted hub despite malformed config: %v", h.seen())
		}
		for _, want := range []string{"Error:", cfg, "could not be read"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on config error:\n%s", r)
		}
	})

	t.Run("bad usage exits 4 with usage text", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			args    []string
			wantErr string
		}{
			{"unknown flag", []string{"login", "--unknown-flag"}, "unknown flag: --unknown-flag"},
			{"unexpected positional arg", []string{"login", "extra"}, `unknown command "extra" for "pvtr login"`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := e.run(t, nil, tc.args...)
				if r.code != badUsage {
					t.Fatalf("exit %d, want %d:\n%s", r.code, badUsage, r)
				}
				if r.stdout != "" {
					t.Errorf("expected empty stdout on usage error:\n%s", r)
				}
				for _, want := range []string{"Error:", tc.wantErr, "Usage:", "pvtr login [flags]"} {
					if !strings.Contains(r.stderr, want) {
						t.Errorf("stderr missing %q:\n%s", want, r)
					}
				}
			})
		}
	})
}

// TestHub_LoginURLPrecedence verifies that pvtr login resolves the hub URL in
// the same order as other hub commands: --hub-url, then PVTR_HUB_URL, then
// hub-url in the config file.
func TestHub_LoginURLPrecedence(t *testing.T) {
	e := newEnv(t)
	flagHub, envHub, configHub := newFakeHub(t), newFakeHub(t), newFakeHub(t)
	cfg := filepath.Join(e.work, "login-hub-config.yml")
	if err := os.WriteFile(cfg, []byte("hub-url: "+configHub.URL()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		env  []string
		args []string
		want *fakeHub
	}{
		{"config file alone", nil, []string{"-c", cfg}, configHub},
		{"PVTR_HUB_URL over config file", []string{"PVTR_HUB_URL=" + envHub.URL()}, []string{"-c", cfg}, envHub},
		{"--hub-url over PVTR_HUB_URL and config file", []string{"PVTR_HUB_URL=" + envHub.URL()}, []string{"-c", cfg, "--hub-url", flagHub.URL()}, flagHub},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[*fakeHub]int{
				flagHub:   len(flagHub.seen()),
				envHub:    len(envHub.seen()),
				configHub: len(configHub.seen()),
			}
			r := e.run(t, tc.env, append(tc.args, "login")...)
			if r.code != testFail {
				t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
			}
			if r.stdout != "" {
				t.Errorf("expected empty stdout on login failure:\n%s", r)
			}
			for _, want := range []string{"Error:", "does not advertise an OIDC issuer", tc.want.URL()} {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("stderr missing %q:\n%s", want, r)
				}
			}
			if strings.Contains(r.stderr, "Usage:") {
				t.Errorf("expected usage text to be suppressed:\n%s", r)
			}
			for hub, n := range before {
				reqs := hub.seen()[n:]
				contacted := len(reqs) > 0
				if hub == tc.want && !contacted {
					t.Errorf("expected %s to be contacted", hub.URL())
				}
				if hub != tc.want && contacted {
					t.Errorf("%s was contacted (%v), want only %s", hub.URL(), reqs, tc.want.URL())
				}
			}
		})
	}
}

func TestHub_Logout(t *testing.T) {
	e := newEnv(t)

	t.Run("unreachable hub fails cleanly without modifying credentials", func(t *testing.T) {
		xdg, credPath := seedAuthCredentials(t, authHubIssuer, authOtherIssuer)
		before, err := os.ReadFile(credPath)
		if err != nil {
			t.Fatal(err)
		}

		r := e.run(t, []string{"XDG_DATA_HOME=" + xdg}, "--hub-url", unreachableHub, "logout")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on logout failure:\n%s", r)
		}
		for _, want := range []string{"Error:", "hub discovery", "pvtr logout --all"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on runtime error:\n%s", r)
		}
		after, err := os.ReadFile(credPath)
		if err != nil {
			t.Fatalf("expected credentials store to remain intact: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("credentials store changed after failed logout:\n%s", after)
		}
	})

	t.Run("hub advertising no OIDC issuer fails without modifying credentials", func(t *testing.T) {
		h := newFakeHub(t)
		xdg, credPath := seedAuthCredentials(t, authHubIssuer, authOtherIssuer)
		before, err := os.ReadFile(credPath)
		if err != nil {
			t.Fatal(err)
		}

		r := e.run(t, []string{"XDG_DATA_HOME=" + xdg}, "--hub-url", h.URL(), "logout")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on logout failure:\n%s", r)
		}
		if !h.sawPrefix("/.well-known/grc-store-configuration") {
			t.Errorf("expected hub discovery request, saw %v", h.seen())
		}
		for _, want := range []string{"Error:", "does not advertise an OIDC issuer", "pvtr logout --all"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on runtime error:\n%s", r)
		}
		after, err := os.ReadFile(credPath)
		if err != nil {
			t.Fatalf("expected credentials store to remain intact: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("credentials store changed after failed logout:\n%s", after)
		}
	})

	t.Run("hub advertising an OIDC issuer forgets only that issuer", func(t *testing.T) {
		srv := newOIDCHub(t, authHubIssuer, "pvtr-cli")
		xdg, credPath := seedAuthCredentials(t, authHubIssuer, authOtherIssuer)

		r := e.run(t, []string{"XDG_DATA_HOME=" + xdg}, "--hub-url", srv.URL, "logout")
		if r.code != testPass {
			t.Fatalf("logout failed:\n%s", r)
		}
		if r.stdout != "Logged out.\n" {
			t.Errorf("stdout = %q, want %q", r.stdout, "Logged out.\n")
		}
		if r.stderr != "" {
			t.Errorf("expected empty stderr on logout:\n%s", r)
		}
		data, err := os.ReadFile(credPath)
		if err != nil {
			t.Fatalf("expected other issuer's credentials to remain: %v", err)
		}
		if strings.Contains(string(data), authHubIssuer) || !strings.Contains(string(data), authOtherIssuer) {
			t.Errorf("expected only %s to be removed, store now holds:\n%s", authHubIssuer, data)
		}
	})

	t.Run("logout --all succeeds offline with empty credentials store", func(t *testing.T) {
		h := newFakeHub(t)
		xdg := t.TempDir()

		r := e.run(t, []string{"XDG_DATA_HOME=" + xdg}, "--hub-url", h.URL(), "logout", "--all")
		if r.code != testPass {
			t.Fatalf("logout --all failed:\n%s", r)
		}
		if r.stderr != "" {
			t.Errorf("expected empty stderr on logout --all:\n%s", r)
		}
		for _, want := range []string{"Forgot every stored pvtr credential", "Logged out."} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("stdout missing %q:\n%s", want, r)
			}
		}
		if len(h.seen()) != 0 {
			t.Errorf("logout --all contacted the hub: %v", h.seen())
		}
	})

	t.Run("logout --all removes stored credentials without contacting the hub", func(t *testing.T) {
		h := newFakeHub(t)
		xdg, credPath := seedAuthCredentials(t, authHubIssuer, authOtherIssuer)

		r := e.run(t, []string{"XDG_DATA_HOME=" + xdg}, "--hub-url", h.URL(), "logout", "--all")
		if r.code != testPass {
			t.Fatalf("logout --all failed:\n%s", r)
		}
		if r.stderr != "" {
			t.Errorf("expected empty stderr on logout --all:\n%s", r)
		}
		for _, want := range []string{"Forgot every stored pvtr credential", credPath, "Logged out."} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("stdout missing %q:\n%s", want, r)
			}
		}
		if len(h.seen()) != 0 {
			t.Errorf("logout --all contacted the hub: %v", h.seen())
		}
		if _, err := os.Stat(credPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected credential store %s to be removed, stat err = %v", credPath, err)
		}
	})

	t.Run("malformed config refuses logout without contacting the hub or modifying credentials", func(t *testing.T) {
		h := newFakeHub(t)
		xdg, credPath := seedAuthCredentials(t, authHubIssuer, authOtherIssuer)
		before, err := os.ReadFile(credPath)
		if err != nil {
			t.Fatal(err)
		}
		cfg := filepath.Join(t.TempDir(), "broken.yml")
		if err := os.WriteFile(cfg, []byte("targets: [\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		r := e.run(t, []string{"XDG_DATA_HOME=" + xdg}, "-c", cfg, "--hub-url", h.URL(), "logout")
		if r.code != testFail {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testFail, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on config error:\n%s", r)
		}
		if len(h.seen()) != 0 {
			t.Errorf("logout contacted hub despite malformed config: %v", h.seen())
		}
		for _, want := range []string{"Error:", cfg, "could not be read"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, r)
			}
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on config error:\n%s", r)
		}
		after, err := os.ReadFile(credPath)
		if err != nil {
			t.Fatalf("expected credentials store to remain intact: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("credentials store changed after failed logout:\n%s", after)
		}
	})

	t.Run("bad usage exits 4 with usage text", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			args    []string
			wantErr string
		}{
			{"unknown flag", []string{"logout", "--unknown-flag"}, "unknown flag: --unknown-flag"},
			{"unexpected positional arg", []string{"logout", "extra"}, `unknown command "extra" for "pvtr logout"`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := e.run(t, nil, tc.args...)
				if r.code != badUsage {
					t.Fatalf("exit %d, want %d:\n%s", r.code, badUsage, r)
				}
				if r.stdout != "" {
					t.Errorf("expected empty stdout on usage error:\n%s", r)
				}
				for _, want := range []string{"Error:", tc.wantErr, "Usage:", "pvtr logout [flags]"} {
					if !strings.Contains(r.stderr, want) {
						t.Errorf("stderr missing %q:\n%s", want, r)
					}
				}
			})
		}
	})
}
