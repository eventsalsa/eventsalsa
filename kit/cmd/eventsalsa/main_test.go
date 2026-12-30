package main

import (
	"bytes"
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
	"sync"
	"testing"
	"time"

	"eventsalsa.dev/kit"
	"eventsalsa.dev/kit/bundle"
	"eventsalsa.dev/kit/registry"
)

type fakeArtifact struct {
	archive  []byte
	manifest []byte
	sig      string
	sha256   string
}

type fakeRegistry struct {
	mu     sync.Mutex
	srv    *httptest.Server
	opts   registry.ClientOptions
	styles map[string]map[string]fakeArtifact // name -> version -> artifact
	addons map[string]map[string]fakeArtifact
	priv   ed25519.PrivateKey
	keyID  string
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"cli-test": pub}, Revoked: map[string]bool{}}
	fr := &fakeRegistry{
		styles: make(map[string]map[string]fakeArtifact),
		addons: make(map[string]map[string]fakeArtifact),
		priv:   priv,
		keyID:  "cli-test",
	}
	fr.srv = httptest.NewTLSServer(http.HandlerFunc(fr.handle))
	t.Cleanup(fr.srv.Close)

	u, err := url.Parse(fr.srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	fr.opts = registry.ClientOptions{
		CatalogBaseURL: fr.srv.URL,
		ReleaseBaseURL: fr.srv.URL,
		HTTPClient:     fr.srv.Client(),
		CacheDir:       t.TempDir(),
		KeySet:         &ks,
		AllowedHosts:   []string{u.Hostname()},
	}
	return fr
}

func (fr *fakeRegistry) publish(t *testing.T, kind bundle.Kind, name, version, desc string, skillNames []string) fakeArtifact {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	writeFile(t, filepath.Join(dir, "bundle.json"), `{"schema_version":1,"kind":"`+string(kind)+`","name":"`+name+`","description":"`+desc+`"}`)
	writeFile(t, filepath.Join(dir, "version.txt"), version+"\n")
	if kind == bundle.KindStyle {
		writeFile(t, filepath.Join(dir, "rules", "eventsalsa.md"), "# Rules "+name+" "+version+"\n")
	}
	for _, sk := range skillNames {
		writeFile(t, filepath.Join(dir, "skills", sk, "SKILL.md"), "---\nname: "+sk+"\ndescription: "+sk+" v"+version+"\n---\n\n# "+sk+"\n")
	}
	vb, err := bundle.ValidateDir(dir)
	if err != nil {
		t.Fatalf("ValidateDir: %v", err)
	}
	archName := name + "-" + version + ".tar.gz"
	archPath := filepath.Join(t.TempDir(), archName)
	sha, sizeBytes, err := bundle.PackDir(dir, archPath)
	if err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	archBytes, err := os.ReadFile(archPath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	m := bundle.NewManifest(vb, version, fr.keyID, archName, sha, sizeBytes, time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC))
	manBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	manBytes = append(manBytes, '\n')
	art := fakeArtifact{
		archive:  archBytes,
		manifest: manBytes,
		sig:      bundle.SignManifest(manBytes, fr.priv),
		sha256:   sha,
	}

	fr.mu.Lock()
	defer fr.mu.Unlock()
	bucket := fr.styles
	if kind == bundle.KindAddon {
		bucket = fr.addons
	}
	if bucket[name] == nil {
		bucket[name] = make(map[string]fakeArtifact)
	}
	bucket[name][version] = art
	return art
}

func (fr *fakeRegistry) handle(w http.ResponseWriter, r *http.Request) {
	fr.mu.Lock()
	defer fr.mu.Unlock()

	switch r.URL.Path {
	case "/styles/versions.json":
		writeCatalogJSON(w, bundle.KindStyle, fr.styles)
		return
	case "/addons/versions.json":
		writeCatalogJSON(w, bundle.KindAddon, fr.addons)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 4 {
		http.NotFound(w, r)
		return
	}
	var bucket map[string]map[string]fakeArtifact
	switch parts[0] {
	case "styles":
		bucket = fr.styles
	case "addons":
		bucket = fr.addons
	default:
		http.NotFound(w, r)
		return
	}
	ver := strings.TrimPrefix(parts[2], "v")
	art, ok := bucket[parts[1]][ver]
	if !ok {
		http.NotFound(w, r)
		return
	}
	switch parts[3] {
	case bundle.ManifestFile:
		if _, err := w.Write(art.manifest); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	case bundle.ManifestSigFile:
		if _, err := w.Write([]byte(art.sig)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	case parts[1] + "-" + ver + ".tar.gz":
		if _, err := w.Write(art.archive); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	default:
		http.NotFound(w, r)
	}
}

func writeCatalogJSON(w http.ResponseWriter, kind bundle.Kind, bucket map[string]map[string]fakeArtifact) {
	items := make([]registry.CatalogItem, 0, len(bucket))
	for name, versMap := range bucket {
		vers := make([]string, 0, len(versMap))
		latest := ""
		for v := range versMap {
			vers = append(vers, v)
			if v > latest {
				latest = v
			}
		}
		items = append(items, registry.CatalogItem{
			Name:        name,
			Description: name + " desc",
			Latest:      latest,
			Versions:    vers,
		})
	}
	if err := json.NewEncoder(w).Encode(registry.Catalog{
		SchemaVersion: 1,
		Kind:          kind,
		Items:         items,
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestCLI_Lifecycle_InitAddUpgradeLockedRemoveList(t *testing.T) {
	t.Parallel()

	fr := newFakeRegistry(t)
	fr.publish(t, bundle.KindStyle, "timba", "0.0.1", "Timba style", []string{"eventsalsa-alpha", "eventsalsa-beta"})
	fr.publish(t, bundle.KindAddon, "guided-review", "0.0.1", "Guided review", []string{"eventsalsa-guided-review"})

	dir := t.TempDir()
	execCLI := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runWithOptions(context.Background(), args, &out, &fr.opts)
		return out.String(), err
	}

	// Missing -style must fail.
	if _, err := execCLI("init", "-dir", dir); err == nil || !strings.Contains(err.Error(), "-style is required") {
		t.Fatalf("expected missing -style error, got %v", err)
	}
	// Retired sync subcommand must fail.
	if _, err := execCLI("sync", "-dir", dir); err == nil || !strings.Contains(err.Error(), "unknown subcommand") {
		t.Fatalf("expected unknown subcommand error for sync, got %v", err)
	}

	// list works in text and json modes.
	listText, err := execCLI("list")
	if err != nil || !strings.Contains(listText, "timba") || !strings.Contains(listText, "guided-review") {
		t.Fatalf("list text failed: out=%q err=%v", listText, err)
	}
	listJSON, err := execCLI("list", "-json")
	if err != nil || !strings.Contains(listJSON, `"styles"`) || !strings.Contains(listJSON, `"addons"`) {
		t.Fatalf("list json failed: out=%q err=%v", listJSON, err)
	}

	// init -style timba -targets claude
	if _, err := execCLI("init", "-dir", dir, "-style", "timba", "-targets", "claude"); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if _, err := os.Readlink(filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatalf("expected CLAUDE.md symlink: %v", err)
	}

	// add guided-review
	if _, err := execCLI("add", "-dir", dir, "guided-review"); err != nil {
		t.Fatalf("add guided-review failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents", "skills", "eventsalsa-guided-review", "SKILL.md")); err != nil {
		t.Fatalf("expected guided-review skill installed: %v", err)
	}

	// Publish timba 0.0.2 (drops beta) and 1.0.0 (major jump).
	fr.publish(t, bundle.KindStyle, "timba", "0.0.2", "Timba style v2", []string{"eventsalsa-alpha"})
	fr.publish(t, bundle.KindStyle, "timba", "1.0.0", "Timba major 1", []string{"eventsalsa-alpha"})

	// upgrade -locked -dry-run keeps 0.0.1 unchanged.
	lockedOut, err := execCLI("upgrade", "-dir", dir, "-locked", "-dry-run")
	if err != nil {
		t.Fatalf("upgrade -locked -dry-run failed: %v", err)
	}
	if !strings.Contains(lockedOut, "[dry-run] unchanged") {
		t.Fatalf("expected dry-run unchanged output, got:\n%s", lockedOut)
	}
	lf, err := kit.ReadLockfile(dir)
	if err != nil || lf.Style.Version != "0.0.1" {
		t.Fatalf("locked dry-run must keep 0.0.1, got %+v err=%v", lf, err)
	}

	// upgrade stays within current major (0.0.2, NOT 1.0.0) and prunes beta.
	if _, err := execCLI("upgrade", "-dir", dir); err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	lf, err = kit.ReadLockfile(dir)
	if err != nil || lf.Style.Version != "0.0.2" {
		t.Fatalf("expected upgrade within major 0 to 0.0.2, got %+v err=%v", lf, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".agents", "skills", "eventsalsa-beta")); !os.IsNotExist(err) {
		t.Fatalf("expected stale skill eventsalsa-beta removed, err=%v", err)
	}

	// remove guided-review cleans up skill, symlink, and lockfile entry.
	if _, err := execCLI("remove", "-dir", dir, "guided-review"); err != nil {
		t.Fatalf("remove guided-review failed: %v", err)
	}
	lf, err = kit.ReadLockfile(dir)
	if err != nil || len(lf.Addons) != 0 {
		t.Fatalf("expected empty addons after remove, got %+v err=%v", lf, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".agents", "skills", "eventsalsa-guided-review")); !os.IsNotExist(err) {
		t.Fatalf("expected guided-review skill removed, err=%v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".claude", "skills", "eventsalsa-guided-review")); !os.IsNotExist(err) {
		t.Fatalf("expected guided-review symlink removed, err=%v", err)
	}

	// Tampering lockfile sha256 must make upgrade -locked fail closed.
	lf.Style.SHA256 = strings.Repeat("0", 64)
	raw, err := kit.MarshalLockfile(lf)
	if err != nil {
		t.Fatalf("MarshalLockfile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, kit.LockfileName), raw, 0o600); err != nil {
		t.Fatalf("write tampered lockfile: %v", err)
	}
	if _, err := execCLI("upgrade", "-dir", dir, "-locked"); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected fail-closed sha256 mismatch on upgrade -locked, got %v", err)
	}
}

func TestCLI_LocalBundlePath(t *testing.T) {
	t.Parallel()

	styleDir := filepath.Join(t.TempDir(), "timba")
	writeFile(t, filepath.Join(styleDir, "bundle.json"), `{"schema_version":1,"kind":"style","name":"timba","description":"local"}`)
	writeFile(t, filepath.Join(styleDir, "rules", "eventsalsa.md"), "# Local rules\n")
	writeFile(t, filepath.Join(styleDir, "skills", "eventsalsa-local", "SKILL.md"), "---\nname: eventsalsa-local\ndescription: local skill\n---\n")

	addonDir := filepath.Join(t.TempDir(), "fx")
	writeFile(t, filepath.Join(addonDir, "bundle.json"), `{"schema_version":1,"kind":"addon","name":"fx","description":"local fx"}`)
	writeFile(t, filepath.Join(addonDir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: local fx skill\n---\n")

	dir := t.TempDir()
	var out bytes.Buffer
	err := runWithOptions(context.Background(), []string{
		"init", "-dir", dir, "-style", styleDir, "-addons", addonDir, "-targets", "claude",
	}, &out, &registry.ClientOptions{DisableCache: true})
	if err != nil {
		t.Fatalf("init local failed: %v", err)
	}
	lf, err := kit.ReadLockfile(dir)
	if err != nil {
		t.Fatalf("ReadLockfile: %v", err)
	}
	if lf.Style.Source != kit.SourceLocal || lf.Style.SHA256 != "" || lf.Style.Version != "local" {
		t.Fatalf("unexpected local style lock entry: %+v", lf.Style)
	}
	if len(lf.Addons) != 1 || lf.Addons[0].Source != kit.SourceLocal {
		t.Fatalf("unexpected local addon lock entry: %+v", lf.Addons)
	}
}
