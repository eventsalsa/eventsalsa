package registry_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"eventsalsa.dev/kit/bundle"
	"eventsalsa.dev/kit/registry"
)

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func makeSignedRelease(
	t *testing.T,
	kind bundle.Kind,
	name, version, desc string,
	priv ed25519.PrivateKey,
	keyID string,
) (archiveBytes, manifestBytes []byte, sigText string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	writeTestFile(t, filepath.Join(dir, "bundle.json"), `{
  "schema_version": 1,
  "kind": "`+string(kind)+`",
  "name": "`+name+`",
  "description": "`+desc+`"
}
`)
	writeTestFile(t, filepath.Join(dir, "version.txt"), version+"\n")
	if kind == bundle.KindStyle {
		writeTestFile(t, filepath.Join(dir, "rules", "eventsalsa.md"), "# Rules for "+name+" "+version+"\n")
	}
	writeTestFile(t, filepath.Join(dir, "skills", "eventsalsa-"+name, "SKILL.md"), `---
name: eventsalsa-`+name+`
description: Skill for `+name+` `+version+`
---

# Skill
`)

	vb, err := bundle.ValidateDir(dir)
	if err != nil {
		t.Fatalf("ValidateDir: %v", err)
	}
	archiveName := name + "-" + version + ".tar.gz"
	archivePath := filepath.Join(t.TempDir(), archiveName)
	sha, sizeBytes, err := bundle.PackDir(dir, archivePath)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	archiveBytes, err = os.ReadFile(archivePath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	m := bundle.NewManifest(vb, version, keyID, archiveName, sha, sizeBytes, time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC))
	manifestBytes, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	sigText = bundle.SignManifest(manifestBytes, priv)
	return archiveBytes, manifestBytes, sigText
}

func testHost(t *testing.T, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse url %q: %v", rawURL, err)
	}
	return u.Hostname()
}

func TestParseSelector(t *testing.T) {
	t.Parallel()

	t.Run("valid registry selectors", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			raw     string
			name    string
			pin     registry.PinKind
			major   int
			version string
		}{
			{"timba", "timba", registry.PinLatest, 0, ""},
			{"guided-review", "guided-review", registry.PinLatest, 0, ""},
			{"timba@0", "timba", registry.PinMajor, 0, ""},
			{"timba@2", "timba", registry.PinMajor, 2, ""},
			{"timba@0.0.1", "timba", registry.PinExact, 0, "0.0.1"},
			{"timba@v1.2.3", "timba", registry.PinExact, 0, "1.2.3"},
		}
		for _, tc := range cases {
			sel, err := registry.ParseSelector(tc.raw)
			if err != nil {
				t.Errorf("ParseSelector(%q) unexpected error: %v", tc.raw, err)
				continue
			}
			if sel.Source != registry.SourceRegistry || sel.Name != tc.name || sel.Pin != tc.pin || sel.Major != tc.major || sel.Version != tc.version {
				t.Errorf("ParseSelector(%q) = %+v, want name=%s pin=%d major=%d version=%s", tc.raw, sel, tc.name, tc.pin, tc.major, tc.version)
			}
		}
	})

	t.Run("valid local selectors", func(t *testing.T) {
		t.Parallel()
		for _, raw := range []string{"./timba", "../addons/fx", "/tmp/timba", "~/bundles/timba"} {
			sel, err := registry.ParseSelector(raw)
			if err != nil {
				t.Errorf("ParseSelector(%q) unexpected error: %v", raw, err)
				continue
			}
			if sel.Source != registry.SourceLocal || !filepath.IsAbs(sel.Path) {
				t.Errorf("ParseSelector(%q) = %+v, expected local absolute path", raw, sel)
			}
		}
	})

	t.Run("rejects arbitrary URLs and malformed selectors", func(t *testing.T) {
		t.Parallel()
		for _, bad := range []string{
			"",
			"https://evil.example.com/bundle.tar.gz",
			"http://eventsalsa.dev/styles/timba",
			"file:///tmp/timba",
			"timba@1.2",
			"timba@latest",
			"timba@",
			"timba@0.0.1@extra",
			"foo/bar",
			"Timba",
		} {
			if _, err := registry.ParseSelector(bad); err == nil {
				t.Errorf("ParseSelector(%q) expected error, got nil", bad)
			}
		}
	})
}

func mustWrite(t *testing.T, w http.ResponseWriter, b []byte) {
	t.Helper()
	if _, err := w.Write(b); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func TestClient_ResolveLocal(t *testing.T) {
	t.Parallel()

	styleDir := filepath.Join(t.TempDir(), "timba")
	writeTestFile(t, filepath.Join(styleDir, "bundle.json"), `{"schema_version":1,"kind":"style","name":"timba","description":"local style"}`)
	writeTestFile(t, filepath.Join(styleDir, "rules", "eventsalsa.md"), "# Rules\n")
	writeTestFile(t, filepath.Join(styleDir, "skills", "eventsalsa-alpha", "SKILL.md"), "---\nname: eventsalsa-alpha\ndescription: alpha\n---\n")

	client, err := registry.NewClient(&registry.ClientOptions{DisableCache: true})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	sel, err := registry.ParseSelector(styleDir)
	if err != nil {
		t.Fatalf("ParseSelector: %v", err)
	}
	rb, err := client.Resolve(context.Background(), bundle.KindStyle, &sel)
	if err != nil {
		t.Fatalf("Resolve local: %v", err)
	}
	if rb.Source != registry.SourceLocal || rb.Name != "timba" || rb.Version != "local" {
		t.Fatalf("unexpected local ResolvedBundle: %+v", rb)
	}
	if _, err := client.Resolve(context.Background(), bundle.KindAddon, &sel); err == nil {
		t.Fatal("expected kind mismatch error when loading style as addon")
	}
}

func TestClient_ExactPinSkipsCatalogAndUsesCacheOffline(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"test-1": pub}, Revoked: map[string]bool{}}
	archive, manifest, sig := makeSignedRelease(t, bundle.KindStyle, "timba", "0.0.1", "Timba", priv, "test-1")

	var catalogHits atomic.Int32
	var releaseHits atomic.Int32

	catalogSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		catalogHits.Add(1)
		http.Error(w, "catalog should not be hit for exact pin", http.StatusTeapot)
	}))
	defer catalogSrv.Close()

	releaseSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		releaseHits.Add(1)
		switch r.URL.Path {
		case "/styles/timba/v0.0.1/manifest.json":
			mustWrite(t, w, manifest)
		case "/styles/timba/v0.0.1/manifest.json.sig":
			mustWrite(t, w, []byte(sig))
		case "/styles/timba/v0.0.1/timba-0.0.1.tar.gz":
			mustWrite(t, w, archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer releaseSrv.Close()

	cacheDir := t.TempDir()
	client, err := registry.NewClient(&registry.ClientOptions{
		CatalogBaseURL: catalogSrv.URL,
		ReleaseBaseURL: releaseSrv.URL,
		HTTPClient:     releaseSrv.Client(),
		CacheDir:       cacheDir,
		KeySet:         &ks,
		AllowedHosts:   []string{testHost(t, releaseSrv.URL)},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	sel, err := registry.ParseSelector("timba@0.0.1")
	if err != nil {
		t.Fatalf("ParseSelector: %v", err)
	}
	rb1, err := client.Resolve(context.Background(), bundle.KindStyle, &sel)
	if err != nil {
		t.Fatalf("first Resolve: %v", err)
	}
	if rb1.FromCache || rb1.Version != "0.0.1" {
		t.Fatalf("unexpected first Resolve result: fromCache=%v ver=%s", rb1.FromCache, rb1.Version)
	}
	if catalogHits.Load() != 0 {
		t.Fatalf("catalog was hit %d times for exact pin", catalogHits.Load())
	}
	if releaseHits.Load() != 3 {
		t.Fatalf("expected 3 release downloads, got %d", releaseHits.Load())
	}

	// Second call must hit cache offline even with release server closed.
	releaseSrv.Close()
	rb2, err := client.Resolve(context.Background(), bundle.KindStyle, &sel)
	if err != nil {
		t.Fatalf("cached Resolve failed: %v", err)
	}
	if !rb2.FromCache || rb2.SHA256 != rb1.SHA256 {
		t.Fatalf("expected cache hit with matching SHA256, got fromCache=%v", rb2.FromCache)
	}

	// Tampering cached tarball MUST fail closed.
	cachedTar := filepath.Join(cacheDir, "styles", "timba", "0.0.1", "timba-0.0.1.tar.gz")
	data, err := os.ReadFile(cachedTar)
	if err != nil {
		t.Fatalf("read cached tar: %v", err)
	}
	data[0] ^= 0xff
	if err := os.WriteFile(cachedTar, data, 0o600); err != nil {
		t.Fatalf("tamper cached tar: %v", err)
	}
	if _, err := client.Resolve(context.Background(), bundle.KindStyle, &sel); err == nil || !strings.Contains(err.Error(), "cached bundle failed verification") {
		t.Fatalf("expected fail-closed cache verification error, got %v", err)
	}
}

func TestClient_MajorAndBareResolution(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"test-1": pub}, Revoked: map[string]bool{}}

	type rel struct {
		arch, man []byte
		sig       string
	}
	releases := map[string]rel{}
	for _, v := range []string{"0.1.0", "0.2.3", "1.0.0"} {
		a, m, s := makeSignedRelease(t, bundle.KindAddon, "fx", v, "Uber fx", priv, "test-1")
		releases[v] = rel{arch: a, man: m, sig: s}
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/addons/versions.json" {
			mustWrite(t, w, []byte(`{
  "schema_version": 1,
  "kind": "addon",
  "items": [
    {"name": "fx", "description": "Uber fx", "latest": "1.0.0", "versions": ["0.1.0", "1.0.0", "0.2.3"]}
  ]
}`))
			return
		}
		for v, item := range releases {
			prefix := "/addons/fx/v" + v + "/"
			switch r.URL.Path {
			case prefix + "manifest.json":
				mustWrite(t, w, item.man)
				return
			case prefix + "manifest.json.sig":
				mustWrite(t, w, []byte(item.sig))
				return
			case prefix + "fx-" + v + ".tar.gz":
				mustWrite(t, w, item.arch)
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client, err := registry.NewClient(&registry.ClientOptions{
		CatalogBaseURL: srv.URL,
		ReleaseBaseURL: srv.URL,
		HTTPClient:     srv.Client(),
		CacheDir:       t.TempDir(),
		KeySet:         &ks,
		AllowedHosts:   []string{testHost(t, srv.URL)},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	selMajor, err := registry.ParseSelector("fx@0")
	if err != nil {
		t.Fatalf("ParseSelector fx@0: %v", err)
	}
	rbMajor, err := client.Resolve(context.Background(), bundle.KindAddon, &selMajor)
	if err != nil {
		t.Fatalf("Resolve fx@0: %v", err)
	}
	if rbMajor.Version != "0.2.3" {
		t.Fatalf("fx@0 resolved to %s, want 0.2.3", rbMajor.Version)
	}

	selBare, err := registry.ParseSelector("fx")
	if err != nil {
		t.Fatalf("ParseSelector fx: %v", err)
	}
	rbBare, err := client.Resolve(context.Background(), bundle.KindAddon, &selBare)
	if err != nil {
		t.Fatalf("Resolve fx: %v", err)
	}
	if rbBare.Version != "1.0.0" {
		t.Fatalf("fx resolved to %s, want 1.0.0", rbBare.Version)
	}
}

func TestClient_RejectsRevokedWrongSigBadRedirectAndHTTP(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey other: %v", err)
	}
	archive, manifest, sig := makeSignedRelease(t, bundle.KindAddon, "fx", "0.0.1", "Uber fx", priv, "k1")
	_, _, wrongSig := makeSignedRelease(t, bundle.KindAddon, "fx", "0.0.1", "Uber fx", otherPriv, "k1")

	t.Run("rejects revoked key", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/addons/fx/v0.0.1/manifest.json":
				mustWrite(t, w, manifest)
			case "/addons/fx/v0.0.1/manifest.json.sig":
				mustWrite(t, w, []byte(sig))
			case "/addons/fx/v0.0.1/fx-0.0.1.tar.gz":
				mustWrite(t, w, archive)
			}
		}))
		defer srv.Close()

		ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"k1": pub}, Revoked: map[string]bool{"k1": true}}
		client, err := registry.NewClient(&registry.ClientOptions{
			CatalogBaseURL: srv.URL,
			ReleaseBaseURL: srv.URL,
			HTTPClient:     srv.Client(),
			DisableCache:   true,
			KeySet:         &ks,
			AllowedHosts:   []string{testHost(t, srv.URL)},
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		if _, err := client.FetchVerified(context.Background(), bundle.KindAddon, "fx", "0.0.1"); err == nil || !strings.Contains(err.Error(), "revoked") {
			t.Fatalf("expected revoked error, got %v", err)
		}
	})

	t.Run("rejects wrong signature", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/addons/fx/v0.0.1/manifest.json":
				mustWrite(t, w, manifest)
			case "/addons/fx/v0.0.1/manifest.json.sig":
				mustWrite(t, w, []byte(wrongSig))
			case "/addons/fx/v0.0.1/fx-0.0.1.tar.gz":
				mustWrite(t, w, archive)
			}
		}))
		defer srv.Close()

		ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"k1": pub}, Revoked: map[string]bool{}}
		client, err := registry.NewClient(&registry.ClientOptions{
			CatalogBaseURL: srv.URL,
			ReleaseBaseURL: srv.URL,
			HTTPClient:     srv.Client(),
			DisableCache:   true,
			KeySet:         &ks,
			AllowedHosts:   []string{testHost(t, srv.URL)},
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		if _, err := client.FetchVerified(context.Background(), bundle.KindAddon, "fx", "0.0.1"); err == nil || !strings.Contains(err.Error(), "signature verification failed") {
			t.Fatalf("expected signature verification error, got %v", err)
		}
	})

	t.Run("rejects disallowed redirect host", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://evil.example.org/payload", http.StatusFound)
		}))
		defer srv.Close()

		client, err := registry.NewClient(&registry.ClientOptions{
			CatalogBaseURL: srv.URL,
			ReleaseBaseURL: srv.URL,
			HTTPClient:     srv.Client(),
			DisableCache:   true,
			AllowedHosts:   []string{testHost(t, srv.URL)},
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		if _, err := client.FetchCatalog(context.Background(), bundle.KindStyle); err == nil || !strings.Contains(err.Error(), "disallowed redirect") {
			t.Fatalf("expected disallowed redirect error, got %v", err)
		}
	})

	t.Run("rejects non-HTTPS base URL", func(t *testing.T) {
		t.Parallel()
		if _, err := registry.NewClient(&registry.ClientOptions{
			CatalogBaseURL: "http://eventsalsa.dev",
			DisableCache:   true,
		}); err == nil || !strings.Contains(err.Error(), "must be https") {
			t.Fatalf("expected https enforcement error, got %v", err)
		}
	})
}
