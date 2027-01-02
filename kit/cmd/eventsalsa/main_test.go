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
	"sync/atomic"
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
	mu       sync.Mutex
	requests atomic.Int64
	srv      *httptest.Server
	opts     registry.ClientOptions
	styles   map[string]map[string]fakeArtifact // name -> version -> artifact
	addons   map[string]map[string]fakeArtifact
	priv     ed25519.PrivateKey
	keyID    string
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

func (fr *fakeRegistry) publishWithWorkflow(
	t *testing.T,
	kind bundle.Kind,
	name, version, desc string,
	skillNames []string,
	workflow map[bundle.WorkflowStage]string,
) fakeArtifact {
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
	for stage, body := range workflow {
		writeFile(t, filepath.Join(dir, "workflow", string(stage)+".md"), body+"\n")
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

func (fr *fakeRegistry) publish(t *testing.T, kind bundle.Kind, name, version, desc string, skillNames []string) fakeArtifact {
	t.Helper()
	return fr.publishWithWorkflow(t, kind, name, version, desc, skillNames, nil)
}

func (fr *fakeRegistry) handle(w http.ResponseWriter, r *http.Request) {
	fr.requests.Add(1)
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
	// Missing lockfile for sync must fail cleanly.
	if _, err := execCLI("sync", "-dir", dir); err == nil || !strings.Contains(err.Error(), kit.LockfileName) {
		t.Fatalf("expected missing lockfile error for sync, got %v", err)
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

func TestCLI_SyncAndManifestIntegrity(t *testing.T) {
	t.Parallel()

	t.Run("C-H1 C-H2 C-H3 C-H4 C-H6 C-H7 C-F3 sync lifecycle, cache hit/miss, add/remove hooks, profile preserved", func(t *testing.T) {
		t.Parallel()
		fr := newFakeRegistry(t)
		fr.publishWithWorkflow(t, bundle.KindStyle, "timba", "0.0.1", "Timba", []string{"eventsalsa-alpha"}, map[bundle.WorkflowStage]string{
			bundle.WorkflowGate1: "- STYLE_GATE1_V1",
		})
		fr.publishWithWorkflow(t, bundle.KindAddon, "fx", "0.0.1", "Fx", []string{"eventsalsa-fx"}, map[bundle.WorkflowStage]string{
			bundle.WorkflowGate3Audit: "- FX_ORACLE_AUDIT_V1",
		})
		dir := t.TempDir()
		execCLI := func(args ...string) (string, error) {
			var out bytes.Buffer
			err := runWithOptions(context.Background(), args, &out, &fr.opts)
			return out.String(), err
		}

		if _, err := execCLI("init", "-dir", dir, "-style", "timba", "-targets", "claude"); err != nil {
			t.Fatalf("init: %v", err)
		}
		// Add unmanaged header and footer prose + custom user skill (C-F3).
		agentsPath := filepath.Join(dir, "AGENTS.md")
		origAgents, err := os.ReadFile(agentsPath)
		if err != nil {
			t.Fatalf("read AGENTS.md: %v", err)
		}
		topNote := "# Top Profile\n\nKeep top.\n\n"
		botNote := "\n\n# Bottom Profile\n\nKeep bottom.\n"
		if err := os.WriteFile(agentsPath, append(append([]byte(topNote), origAgents...), []byte(botNote)...), 0o600); err != nil {
			t.Fatalf("write AGENTS.md: %v", err)
		}
		customSkill := filepath.Join(dir, ".agents", "skills", "my-custom", "SKILL.md")
		writeFile(t, customSkill, "# Custom Skill\n")

		// Publish newer 0.0.2; sync must stay pinned on 0.0.1.
		fr.publishWithWorkflow(t, bundle.KindStyle, "timba", "0.0.2", "Timba v2", []string{"eventsalsa-alpha"}, map[bundle.WorkflowStage]string{
			bundle.WorkflowGate1: "- STYLE_GATE1_V2",
		})

		// Delete eventsalsa-sdd and edit managed header inside AGENTS.md while keeping managedHeader marker.
		sddPath := filepath.Join(dir, ".agents", "skills", "eventsalsa-sdd", "SKILL.md")
		if err := os.Remove(sddPath); err != nil {
			t.Fatalf("remove sdd: %v", err)
		}
		// Edit configure keeping managed header so sync updates it cleanly.
		cfgPath := filepath.Join(dir, ".agents", "skills", "eventsalsa-configure", "SKILL.md")
		writeFile(t, cfgPath, "<!-- managed-by: eventsalsa.dev/kit -->\n# drifted\n")

		// C-H2 dry-run previews without modifying disk.
		fr.requests.Store(0)
		dryOut, err := execCLI("sync", "-dir", dir, "-dry-run")
		if err != nil {
			t.Fatalf("sync -dry-run: %v", err)
		}
		if !strings.Contains(dryOut, "[dry-run] created") || !strings.Contains(dryOut, "[dry-run] updated") {
			t.Fatalf("unexpected sync dry-run output:\n%s", dryOut)
		}
		if _, err := os.Lstat(sddPath); !os.IsNotExist(err) {
			t.Fatal("sync -dry-run must not recreate eventsalsa-sdd")
		}
		// C-H3 offline cache hit makes zero HTTP requests.
		if got := fr.requests.Load(); got != 0 {
			t.Fatalf("expected 0 HTTP requests on cached sync, got %d", got)
		}

		// C-H1 sync restores managed files strictly from 0.0.1.
		fr.requests.Store(0)
		if _, err := execCLI("sync", "-dir", dir); err != nil {
			t.Fatalf("sync: %v", err)
		}
		if got := fr.requests.Load(); got != 0 {
			t.Fatalf("expected 0 HTTP requests on cached sync, got %d", got)
		}
		sddBytes, err := os.ReadFile(sddPath)
		if err != nil || !strings.Contains(string(sddBytes), "STYLE_GATE1_V1") || strings.Contains(string(sddBytes), "STYLE_GATE1_V2") {
			t.Fatalf("sync did not restore pinned 0.0.1 sdd: err=%v body=%s", err, sddBytes)
		}
		lf, err := kit.ReadLockfile(dir)
		if err != nil || lf.Style.Version != "0.0.1" {
			t.Fatalf("sync must preserve lockfile version 0.0.1, got %+v err=%v", lf, err)
		}
		syncedAgents, rErr := os.ReadFile(agentsPath)
		if rErr != nil {
			t.Fatalf("read synced AGENTS.md: %v", rErr)
		}
		if !strings.HasPrefix(string(syncedAgents), topNote) || !strings.HasSuffix(string(syncedAgents), botNote) {
			t.Fatalf("sync altered unmanaged AGENTS.md profile:\n%s", syncedAgents)
		}
		if got, cErr := os.ReadFile(customSkill); cErr != nil || string(got) != "# Custom Skill\n" {
			t.Fatalf("sync altered custom user skill: got=%q err=%v", got, cErr)
		}

		// C-H4 cache miss refetches exact pinned 0.0.1 and verifies SHA-256.
		if err := os.RemoveAll(fr.opts.CacheDir); err != nil {
			t.Fatalf("clear cache: %v", err)
		}
		fr.requests.Store(0)
		if _, err := execCLI("sync", "-dir", dir); err != nil {
			t.Fatalf("sync after cache clear: %v", err)
		}
		if fr.requests.Load() == 0 {
			t.Fatal("expected HTTP requests after clearing cache")
		}

		// C-H6 add/remove recompile canonical workflow skills.
		if _, err := execCLI("add", "-dir", dir, "fx"); err != nil {
			t.Fatalf("add fx: %v", err)
		}
		oraclePath := filepath.Join(dir, ".agents", "skills", "eventsalsa-oracle", "SKILL.md")
		if got, oErr := os.ReadFile(oraclePath); oErr != nil || !strings.Contains(string(got), "FX_ORACLE_AUDIT_V1") {
			t.Fatalf("expected add fx to inject hook into oracle: err=%v body=%s", oErr, got)
		}
		if _, err := execCLI("remove", "-dir", dir, "fx"); err != nil {
			t.Fatalf("remove fx: %v", err)
		}
		if got, oErr := os.ReadFile(oraclePath); oErr != nil || strings.Contains(string(got), "FX_ORACLE_AUDIT_V1") {
			t.Fatalf("expected remove fx to strip hook from oracle: err=%v body=%s", oErr, got)
		}

		// C-H7 upgrade -locked matches sync.
		if _, err := execCLI("upgrade", "-dir", dir, "-locked"); err != nil {
			t.Fatalf("upgrade -locked: %v", err)
		}
	})

	t.Run("C-H5 sync with local bundle picks up edited workflow hooks", func(t *testing.T) {
		t.Parallel()
		styleDir := filepath.Join(t.TempDir(), "timba")
		writeFile(t, filepath.Join(styleDir, "bundle.json"), `{"schema_version":1,"kind":"style","name":"timba","description":"local"}`)
		writeFile(t, filepath.Join(styleDir, "rules", "eventsalsa.md"), "# Local rules\n")
		writeFile(t, filepath.Join(styleDir, "skills", "eventsalsa-local", "SKILL.md"), "---\nname: eventsalsa-local\ndescription: local skill\n---\n")
		writeFile(t, filepath.Join(styleDir, "workflow", "gate1.md"), "- LOCAL_HOOK_V1\n")

		dir := t.TempDir()
		var out bytes.Buffer
		if err := runWithOptions(context.Background(), []string{"init", "-dir", dir, "-style", styleDir}, &out, &registry.ClientOptions{DisableCache: true}); err != nil {
			t.Fatalf("init local: %v", err)
		}
		writeFile(t, filepath.Join(styleDir, "workflow", "gate1.md"), "- LOCAL_HOOK_V2\n")
		out.Reset()
		if err := runWithOptions(context.Background(), []string{"sync", "-dir", dir}, &out, &registry.ClientOptions{DisableCache: true}); err != nil {
			t.Fatalf("sync local: %v", err)
		}
		sdd, err := os.ReadFile(filepath.Join(dir, ".agents", "skills", "eventsalsa-sdd", "SKILL.md"))
		if err != nil || !strings.Contains(string(sdd), "LOCAL_HOOK_V2") {
			t.Fatalf("expected updated local hook after sync, got err=%v body=%s", err, sdd)
		}
	})

	t.Run("C-F1 C-F2 missing/malformed lockfile and invalid args/flags", func(t *testing.T) {
		t.Parallel()
		fr := newFakeRegistry(t)
		execCLI := func(args ...string) error {
			var out bytes.Buffer
			return runWithOptions(context.Background(), args, &out, &fr.opts)
		}
		emptyDir := t.TempDir()
		if err := execCLI("sync", "-dir", emptyDir); err == nil {
			t.Fatal("expected error for missing lockfile")
		}
		malDir := t.TempDir()
		writeFile(t, filepath.Join(malDir, kit.LockfileName), `{"schema_version":1,"extra":true}`)
		if err := execCLI("sync", "-dir", malDir); err == nil {
			t.Fatal("expected error for unknown-field lockfile")
		}
		if err := execCLI("sync", "-dir", malDir, "extra-arg"); err == nil || !strings.Contains(err.Error(), "unexpected positional") {
			t.Fatalf("expected positional arg error, got %v", err)
		}
		if err := execCLI("sync", "-bogus"); err == nil {
			t.Fatal("expected unknown flag error")
		}
	})

	t.Run("C-S1 C-S2 C-S3 C-S4 sync security checks", func(t *testing.T) {
		t.Parallel()
		fr := newFakeRegistry(t)
		fr.publish(t, bundle.KindStyle, "timba", "0.0.1", "Timba", []string{"eventsalsa-alpha"})
		execCLI := func(args ...string) error {
			var out bytes.Buffer
			return runWithOptions(context.Background(), args, &out, &fr.opts)
		}

		// C-S1 symlinked .eventsalsa
		symDir := t.TempDir()
		outside := filepath.Join(t.TempDir(), ".eventsalsa")
		writeFile(t, outside, `{}`)
		if err := os.Symlink(outside, filepath.Join(symDir, kit.LockfileName)); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if err := execCLI("sync", "-dir", symDir); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("C-S1 expected symlink rejection, got %v", err)
		}

		// Seed valid project for C-S2, C-S3, C-S4.
		dir := t.TempDir()
		if err := execCLI("init", "-dir", dir, "-style", "timba"); err != nil {
			t.Fatalf("init: %v", err)
		}

		// C-S4 unmanaged file replacing managed canonical skill fails closed with zero writes.
		sddPath := filepath.Join(dir, ".agents", "skills", "eventsalsa-sdd", "SKILL.md")
		writeFile(t, sddPath, "# User replaced without header\n")
		if err := execCLI("sync", "-dir", dir); err == nil || !strings.Contains(err.Error(), "unmanaged file") {
			t.Fatalf("C-S4 expected unmanaged file rejection, got %v", err)
		}
		if got, rErr := os.ReadFile(sddPath); rErr != nil || string(got) != "# User replaced without header\n" {
			t.Fatalf("C-S4 modified user-replaced file: got=%q err=%v", got, rErr)
		}
		// Restore symlink test on C-S4.
		if err := os.Remove(sddPath); err != nil {
			t.Fatalf("rm: %v", err)
		}
		if err := os.Symlink(outside, sddPath); err != nil {
			t.Fatalf("symlink sdd: %v", err)
		}
		if err := execCLI("sync", "-dir", dir); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("C-S4 expected symlink rejection, got %v", err)
		}
		_ = os.Remove(sddPath)

		// C-S3 tampered cache entries fail closed.
		cacheEntryDir := filepath.Join(fr.opts.CacheDir, "styles", "timba", "0.0.1")
		for _, fname := range []string{bundle.ManifestFile, bundle.ManifestSigFile, "timba-0.0.1.tar.gz"} {
			p := filepath.Join(cacheEntryDir, fname)
			orig, rErr := os.ReadFile(p)
			if rErr != nil {
				t.Fatalf("read cache %s: %v", fname, rErr)
			}
			tampered := append([]byte(nil), orig...)
			tampered[0] ^= 0xff
			if wErr := os.WriteFile(p, tampered, 0o600); wErr != nil {
				t.Fatalf("write tampered cache %s: %v", fname, wErr)
			}
			if err := execCLI("sync", "-dir", dir); err == nil {
				t.Fatalf("C-S3 expected verification failure for tampered cache %s", fname)
			}
			if wErr := os.WriteFile(p, orig, 0o600); wErr != nil {
				t.Fatalf("restore cache %s: %v", fname, wErr)
			}
		}

		// C-S2 tampered lockfile SHA-256 fails closed.
		lf, err := kit.ReadLockfile(dir)
		if err != nil {
			t.Fatalf("ReadLockfile: %v", err)
		}
		lf.Style.SHA256 = strings.Repeat("f", 64)
		raw, err := kit.MarshalLockfile(lf)
		if err != nil {
			t.Fatalf("MarshalLockfile: %v", err)
		}
		writeFile(t, filepath.Join(dir, kit.LockfileName), string(raw))
		if err := execCLI("sync", "-dir", dir); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
			t.Fatalf("C-S2 expected locked sha256 mismatch, got %v", err)
		}
	})

	t.Run("C-S5 manifest-vs-archive mismatch rejected", func(t *testing.T) {
		t.Parallel()
		fr := newFakeRegistry(t)
		// Build a valid archive containing workflow/gate1.md, but sign a manifest omitting workflow.
		bDir := filepath.Join(t.TempDir(), "timba")
		writeFile(t, filepath.Join(bDir, "bundle.json"), `{"schema_version":1,"kind":"style","name":"timba","description":"t"}`)
		writeFile(t, filepath.Join(bDir, "rules", "eventsalsa.md"), "# Rules\n")
		writeFile(t, filepath.Join(bDir, "skills", "eventsalsa-alpha", "SKILL.md"), "---\nname: eventsalsa-alpha\ndescription: a\n---\n")
		writeFile(t, filepath.Join(bDir, "workflow", "gate1.md"), "- Sneaky unmanifested hook\n")
		archPath := filepath.Join(t.TempDir(), "timba-0.0.1.tar.gz")
		sha, sz, err := bundle.PackDir(bDir, archPath)
		if err != nil {
			t.Fatalf("PackDir: %v", err)
		}
		archBytes, err := os.ReadFile(archPath)
		if err != nil {
			t.Fatalf("read archive: %v", err)
		}
		m := bundle.Manifest{
			SchemaVersion: bundle.CurrentSchemaVersion,
			Kind:          bundle.KindStyle,
			Name:          "timba",
			Version:       "0.0.1",
			KeyID:         fr.keyID,
			IssuedAt:      time.Now().UTC().Format(time.RFC3339),
			Archive:       "timba-0.0.1.tar.gz",
			SHA256:        sha,
			SizeBytes:     sz,
			Description:   "t",
			Rules:         []string{"rules/eventsalsa.md"},
			Skills:        []string{"eventsalsa-alpha"},
			Workflow:      nil, // disagrees with archive!
		}
		manBytes, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal manifest: %v", err)
		}
		fr.mu.Lock()
		fr.styles["timba"] = map[string]fakeArtifact{
			"0.0.1": {archive: archBytes, manifest: manBytes, sig: bundle.SignManifest(manBytes, fr.priv), sha256: sha},
		}
		fr.mu.Unlock()

		var out bytes.Buffer
		err = runWithOptions(context.Background(), []string{"init", "-dir", t.TempDir(), "-style", "timba@0.0.1"}, &out, &fr.opts)
		if err == nil || !strings.Contains(err.Error(), "do not match verified manifest") {
			t.Fatalf("C-S5 expected manifest workflow mismatch error, got %v", err)
		}

		// Also mismatch Skills list.
		m.Workflow = []string{"workflow/gate1.md"}
		m.Skills = []string{"eventsalsa-other"}
		manBytes2, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal manifest 2: %v", err)
		}
		fr.mu.Lock()
		fr.styles["timba"]["0.0.1"] = fakeArtifact{archive: archBytes, manifest: manBytes2, sig: bundle.SignManifest(manBytes2, fr.priv), sha256: sha}
		fr.mu.Unlock()
		fr.opts.CacheDir = t.TempDir()
		err = runWithOptions(context.Background(), []string{"init", "-dir", t.TempDir(), "-style", "timba@0.0.1"}, &out, &fr.opts)
		if err == nil || !strings.Contains(err.Error(), "do not match verified manifest") {
			t.Fatalf("C-S5 expected manifest skills mismatch error, got %v", err)
		}
	})
}
