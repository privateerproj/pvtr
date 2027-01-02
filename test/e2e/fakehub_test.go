package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeHub is a grc.store hub and the OCI registry it advertises, in one
// local server: the well-known discovery document, the plugin listing, each
// plugin's record, and the registry endpoints an install pulls a plugin's
// index from. Its index is never signed, so pvtr must refuse to install from
// it; tests use that to check every refusal leaves nothing behind.
//
// The fields are read under mu by the handler and may be changed between
// pvtr runs.
type fakeHub struct {
	srv *httptest.Server

	mu sync.Mutex
	// listing is what GET /v1/plugins returns.
	listing []listingItem
	// listingStatus, when set, is returned instead of the listing.
	listingStatus int
	// plugins are the records GET /v1/plugins/<ns>/<id> returns, keyed by
	// "<ns>/<id>". A coordinate not here gets 404.
	plugins map[string]pluginRecord
	// noRegistry leaves registry_url out of the discovery document.
	noRegistry bool
	// index is the OCI index the registry serves for every plugin tag.
	index []byte
	// requests is every request path the server saw, in order.
	requests []string
}

// listingItem is one entry of the hub's plugin listing.
type listingItem struct {
	Namespace     string `json:"namespace"`
	PluginID      string `json:"plugin_id"`
	LatestVersion string `json:"latest_version"`
	Signed        bool   `json:"signed"`
}

// pluginRecord is the hub's record of one plugin.
type pluginRecord struct {
	Namespace      string          `json:"namespace"`
	PluginID       string          `json:"plugin_id"`
	LatestVersion  string          `json:"latest_version"`
	SignerIdentity string          `json:"signer_identity,omitempty"`
	Releases       []pluginRelease `json:"releases"`
}

type pluginRelease struct {
	Version     string `json:"version"`
	IndexDigest string `json:"index_digest,omitempty"`
	Signed      bool   `json:"signed"`
}

const (
	mediaTypeIndex = "application/vnd.oci.image.index.v1+json"
	// fakeSigner is the identity the hub claims for its plugins. Nothing the
	// registry serves is signed by it, or by anyone.
	fakeSigner = "https://github.com/acme/scanner/.github/workflows/release.yml@refs/heads/main"
)

// newFakeHub starts a hub with an empty listing and an unsigned index, and
// stops it when the test ends.
func newFakeHub(t *testing.T) *fakeHub {
	t.Helper()
	h := &fakeHub{
		plugins: map[string]pluginRecord{},
		index:   []byte(`{"schemaVersion":2,"mediaType":"` + mediaTypeIndex + `","manifests":[]}`),
	}
	h.srv = httptest.NewUnstartedServer(http.HandlerFunc(h.serve))
	h.srv.Start()
	t.Cleanup(h.srv.Close)
	return h
}

// URL is the hub's base URL, to pass as --hub-url or PVTR_HUB_URL.
func (h *fakeHub) URL() string { return h.srv.URL }

// indexDigest is the digest of the index the registry serves, the value the
// hub records for a release when hub and registry agree.
func (h *fakeHub) indexDigest() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	sum := sha256.Sum256(h.index)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// publish adds a plugin to the listing and records one release of it. digest
// is the index digest the hub records for that release.
func (h *fakeHub) publish(namespace, id, version, digest string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listing = append(h.listing, listingItem{Namespace: namespace, PluginID: id, LatestVersion: version, Signed: true})
	h.plugins[namespace+"/"+id] = pluginRecord{
		Namespace:      namespace,
		PluginID:       id,
		LatestVersion:  version,
		SignerIdentity: fakeSigner,
		Releases:       []pluginRelease{{Version: version, IndexDigest: digest, Signed: true}},
	}
}

func (h *fakeHub) addListing(item listingItem) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listing = append(h.listing, item)
}

func (h *fakeHub) setListingStatus(status int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listingStatus = status
}

func (h *fakeHub) setNoRegistry(v bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.noRegistry = v
}

func (h *fakeHub) setPlugin(coordinate string, rec pluginRecord) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.plugins[coordinate] = rec
}

// seen returns the request paths so far.
func (h *fakeHub) seen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.requests...)
}

// sawPrefix reports whether any request path starts with prefix.
func (h *fakeHub) sawPrefix(prefix string) bool {
	for _, p := range h.seen() {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func (h *fakeHub) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.requests = append(h.requests, r.URL.Path)
	h.mu.Unlock()

	path := r.URL.Path
	switch {
	case path == "/.well-known/grc-store-configuration":
		h.serveDiscovery(w)
	case path == "/v1/plugins":
		h.serveListing(w)
	case strings.HasPrefix(path, "/v1/plugins/"):
		h.servePlugin(w, strings.TrimPrefix(path, "/v1/plugins/"))
	case path == "/v2/" || path == "/v2":
		w.WriteHeader(http.StatusOK)
	case strings.HasPrefix(path, "/v2/"):
		h.serveRegistry(w, r, strings.TrimPrefix(path, "/v2/"))
	default:
		http.NotFound(w, r)
	}
}

func (h *fakeHub) serveDiscovery(w http.ResponseWriter) {
	h.mu.Lock()
	doc := map[string]string{"hub_url": h.srv.URL, "api_version": "v1"}
	if !h.noRegistry {
		// A plain-http registry_url tells pvtr to pull over plain HTTP.
		doc["registry_url"] = h.srv.URL
	}
	h.mu.Unlock()
	writeJSON(w, doc)
}

func (h *fakeHub) serveListing(w http.ResponseWriter) {
	h.mu.Lock()
	status, items := h.listingStatus, append([]listingItem{}, h.listing...)
	h.mu.Unlock()
	if status != 0 {
		http.Error(w, http.StatusText(status), status)
		return
	}
	writeJSON(w, map[string]any{"items": items})
}

func (h *fakeHub) servePlugin(w http.ResponseWriter, coordinate string) {
	h.mu.Lock()
	rec, ok := h.plugins[coordinate]
	h.mu.Unlock()
	if !ok {
		http.Error(w, `{"error":"not_found"}`, http.StatusNotFound)
		return
	}
	writeJSON(w, rec)
}

// serveRegistry answers the OCI distribution calls an install makes: the
// index manifest by tag or digest, and the referrers lookup for its
// signature, which is always empty.
func (h *fakeHub) serveRegistry(w http.ResponseWriter, r *http.Request, rest string) {
	h.mu.Lock()
	index := h.index
	h.mu.Unlock()
	sum := sha256.Sum256(index)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	switch {
	case strings.Contains(rest, "/manifests/"):
		w.Header().Set("Content-Type", mediaTypeIndex)
		w.Header().Set("Docker-Content-Digest", digest)
		w.Header().Set("Content-Length", fmt.Sprint(len(index)))
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(index)
	case strings.Contains(rest, "/referrers/"):
		w.Header().Set("Content-Type", mediaTypeIndex)
		_, _ = w.Write([]byte(`{"schemaVersion":2,"mediaType":"` + mediaTypeIndex + `","manifests":[]}`))
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
