// Package registry discovers, fetches, cryptographically verifies, and caches
// signed Eventsalsa style and add-on bundles over HTTPS with a strict host allowlist.
package registry

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"eventsalsa.dev/kit/bundle"
)

const (
	// DefaultCatalogBaseURL is the base URL for eventsalsa.dev bundle catalogs.
	DefaultCatalogBaseURL = "https://eventsalsa.dev"
	// DefaultReleaseBaseURL is the base URL for GitHub Release downloads.
	DefaultReleaseBaseURL = "https://github.com/eventsalsa/eventsalsa/releases/download"

	defaultHTTPTimeout       = 30 * time.Second
	maxRedirects             = 5
	maxCatalogBytes    int64 = 2 << 20
	maxMetaBytes       int64 = 1 << 20
	maxArchiveBytes    int64 = bundle.MaxArchiveBytes
)

var defaultAllowedHosts = []string{
	"eventsalsa.dev",
	"github.com",
	"release-assets.githubusercontent.com",
	"objects.githubusercontent.com",
}

// DefaultAllowedHosts returns a copy of the hardcoded HTTPS host allowlist.
func DefaultAllowedHosts() []string {
	return append([]string(nil), defaultAllowedHosts...)
}

// DefaultCacheDir returns os.UserCacheDir()/eventsalsa when available.
func DefaultCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("registry: resolve user cache dir: %w", err)
	}
	return filepath.Join(base, "eventsalsa"), nil
}

// ClientOptions configures a registry Client.
// Callers in production should use zero values (hardcoded URLs, host allowlist,
// embedded trust root, and OS cache directory). Fields exist for deterministic
// offline testing against httptest.NewTLSServer.
type ClientOptions struct {
	HTTPClient     *http.Client
	KeySet         *bundle.KeySet
	CatalogBaseURL string
	ReleaseBaseURL string
	CacheDir       string
	AllowedHosts   []string
	DisableCache   bool
}

// Client fetches, verifies, and caches Eventsalsa style and add-on bundles.
type Client struct {
	httpClient     *http.Client
	allowedHosts   map[string]bool
	keySet         bundle.KeySet
	catalogBaseURL string
	releaseBaseURL string
	cacheDir       string
	disableCache   bool
}

// Catalog represents the schema_version 1 JSON returned by /<styles|addons>/versions.json.
type Catalog struct {
	Kind          bundle.Kind   `json:"kind"`
	Items         []CatalogItem `json:"items"`
	SchemaVersion int           `json:"schema_version"`
}

// CatalogItem describes one style or add-on entry in a catalog response.
type CatalogItem struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Latest      string   `json:"latest"`
	Versions    []string `json:"versions"`
}

// ResolvedBundle contains a verified registry bundle or a validated local bundle directory.
type ResolvedBundle struct {
	Source       Source
	Kind         bundle.Kind
	Name         string
	Version      string
	Description  string
	SHA256       string // populated for SourceRegistry
	LocalPath    string // original selector path when SourceLocal
	Dir          string // validated bundle directory when SourceLocal
	Manifest     *bundle.Manifest
	ArchiveBytes []byte // verified tar.gz bytes when SourceRegistry
	FromCache    bool
}

// NewClient constructs a hardened registry Client.
func NewClient(opts *ClientOptions) (*Client, error) {
	if opts == nil {
		opts = &ClientOptions{}
	}
	catalogBase := strings.TrimRight(strings.TrimSpace(opts.CatalogBaseURL), "/")
	if catalogBase == "" {
		catalogBase = DefaultCatalogBaseURL
	}
	releaseBase := strings.TrimRight(strings.TrimSpace(opts.ReleaseBaseURL), "/")
	if releaseBase == "" {
		releaseBase = DefaultReleaseBaseURL
	}

	hostsList := opts.AllowedHosts
	if len(hostsList) == 0 {
		hostsList = defaultAllowedHosts
	}
	allowed := make(map[string]bool, len(hostsList))
	for _, h := range hostsList {
		clean := strings.ToLower(strings.TrimSpace(h))
		if clean != "" {
			allowed[clean] = true
		}
	}

	if err := validateHTTPSURL(catalogBase, allowed); err != nil {
		return nil, fmt.Errorf("registry: invalid catalog base URL: %w", err)
	}
	if err := validateHTTPSURL(releaseBase, allowed); err != nil {
		return nil, fmt.Errorf("registry: invalid release base URL: %w", err)
	}

	cacheDir := strings.TrimSpace(opts.CacheDir)
	if !opts.DisableCache && cacheDir == "" {
		dir, err := DefaultCacheDir()
		if err != nil {
			return nil, err
		}
		cacheDir = dir
	}

	ks := bundle.DefaultKeySet()
	if opts.KeySet != nil {
		ks = *opts.KeySet
	}

	httpClient := buildHardenedHTTPClient(opts.HTTPClient, allowed)

	return &Client{
		catalogBaseURL: catalogBase,
		releaseBaseURL: releaseBase,
		httpClient:     httpClient,
		cacheDir:       cacheDir,
		disableCache:   opts.DisableCache,
		keySet:         ks,
		allowedHosts:   allowed,
	}, nil
}

func buildHardenedHTTPClient(base *http.Client, allowed map[string]bool) *http.Client {
	var client http.Client
	if base != nil {
		client = *base
	}
	if client.Timeout == 0 {
		client.Timeout = defaultHTTPTimeout
	}
	if client.Transport == nil {
		if baseTr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr := baseTr.Clone()
			if tr.TLSClientConfig == nil {
				tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
			} else {
				cfg := tr.TLSClientConfig.Clone()
				if cfg.MinVersion < tls.VersionTLS12 {
					cfg.MinVersion = tls.VersionTLS12
				}
				tr.TLSClientConfig = cfg
			}
			client.Transport = tr
		}
	} else if tr, ok := client.Transport.(*http.Transport); ok {
		cloned := tr.Clone()
		if cloned.TLSClientConfig == nil {
			cloned.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		} else {
			cfg := cloned.TLSClientConfig.Clone()
			if cfg.MinVersion < tls.VersionTLS12 {
				cfg.MinVersion = tls.VersionTLS12
			}
			cloned.TLSClientConfig = cfg
		}
		client.Transport = cloned
	}

	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("registry: stopped after %d redirects", maxRedirects)
		}
		if err := validateHTTPSURL(req.URL.String(), allowed); err != nil {
			return fmt.Errorf("registry: disallowed redirect target: %w", err)
		}
		return nil
	}
	return &client
}

func validateHTTPSURL(raw string, allowed map[string]bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("scheme %q must be https", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("URL userinfo is not allowed")
	}
	host := strings.ToLower(u.Hostname())
	if !allowed[host] {
		return fmt.Errorf("host %q is not in allowlist", host)
	}
	return nil
}

func rootDirForKind(kind bundle.Kind) (string, error) {
	switch kind {
	case bundle.KindStyle:
		return "styles", nil
	case bundle.KindAddon:
		return "addons", nil
	default:
		return "", fmt.Errorf("registry: unsupported bundle kind %q", kind)
	}
}

// FetchCatalog retrieves and validates /<styles|addons>/versions.json.
func (c *Client) FetchCatalog(ctx context.Context, kind bundle.Kind) (*Catalog, error) {
	rootDir, err := rootDirForKind(kind)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/%s/versions.json", c.catalogBaseURL, rootDir)
	body, err := c.getBytes(ctx, endpoint, maxCatalogBytes)
	if err != nil {
		return nil, fmt.Errorf("registry: fetch %s catalog: %w", rootDir, err)
	}
	var cat Catalog
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cat); err != nil {
		return nil, fmt.Errorf("registry: parse %s catalog: %w", rootDir, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("registry: trailing JSON in %s catalog", rootDir)
	}
	if cat.SchemaVersion != bundle.CurrentSchemaVersion {
		return nil, fmt.Errorf("registry: %s catalog schema_version = %d, want %d", rootDir, cat.SchemaVersion, bundle.CurrentSchemaVersion)
	}
	if cat.Kind != kind {
		return nil, fmt.Errorf("registry: %s catalog kind = %q, want %q", rootDir, cat.Kind, kind)
	}
	return &cat, nil
}

// Resolve resolves a Selector (local path or registry spec) into a validated or cryptographically verified bundle.
func (c *Client) Resolve(ctx context.Context, kind bundle.Kind, sel *Selector) (*ResolvedBundle, error) {
	if sel == nil {
		return nil, fmt.Errorf("registry: nil selector")
	}
	if sel.Source == SourceLocal {
		return resolveLocal(kind, sel)
	}
	version := sel.Version
	if sel.Pin != PinExact {
		cat, err := c.FetchCatalog(ctx, kind)
		if err != nil {
			return nil, err
		}
		item, ok := findCatalogItem(cat, sel.Name)
		if !ok {
			return nil, fmt.Errorf("registry: %s %q not found in catalog", kind, sel.Name)
		}
		var majorFilter *int
		if sel.Pin == PinMajor {
			m := sel.Major
			majorFilter = &m
		}
		candidates := append([]string(nil), item.Versions...)
		if strings.TrimSpace(item.Latest) != "" && sel.Pin == PinLatest {
			candidates = append(candidates, item.Latest)
		}
		resolved, err := pickHighestVersion(candidates, majorFilter)
		if err != nil {
			return nil, fmt.Errorf("registry: resolve %s %q: %w", kind, sel.Name, err)
		}
		version = resolved
	}
	return c.FetchVerified(ctx, kind, sel.Name, version)
}

func resolveLocal(kind bundle.Kind, sel *Selector) (*ResolvedBundle, error) {
	vb, err := bundle.ValidateDir(sel.Path)
	if err != nil {
		return nil, fmt.Errorf("registry: validate local %s %q: %w", kind, sel.Raw, err)
	}
	if vb.Config.Kind != kind {
		return nil, fmt.Errorf("registry: local bundle %q has kind %q, want %q", sel.Raw, vb.Config.Kind, kind)
	}
	ver := vb.Version
	if ver == "" {
		ver = "local"
	}
	return &ResolvedBundle{
		Source:      SourceLocal,
		Kind:        vb.Config.Kind,
		Name:        vb.Config.Name,
		Version:     ver,
		Description: vb.Config.Description,
		LocalPath:   sel.Raw,
		Dir:         vb.Dir,
	}, nil
}

func findCatalogItem(cat *Catalog, name string) (CatalogItem, bool) {
	for _, item := range cat.Items {
		if item.Name == name {
			return item, true
		}
	}
	return CatalogItem{}, false
}

// FetchVerified loads an exact (kind, name, version) bundle from the verified local cache
// or downloads it from GitHub Releases. Every cache hit is re-verified against KeySet and
// the tarball SHA-256 (failing closed on any tampering or corruption).
func (c *Client) FetchVerified(ctx context.Context, kind bundle.Kind, name, version string) (*ResolvedBundle, error) {
	rootDir, err := rootDirForKind(kind)
	if err != nil {
		return nil, err
	}
	if !kebabNamePattern.MatchString(name) {
		return nil, fmt.Errorf("registry: invalid bundle name %q", name)
	}
	if vErr := bundle.ValidateSemver(version); vErr != nil {
		return nil, fmt.Errorf("registry: %w", vErr)
	}
	archiveName := fmt.Sprintf("%s-%s.tar.gz", name, version)

	if !c.disableCache {
		if rb, hit, cErr := c.readFromCache(kind, rootDir, name, version, archiveName); cErr != nil {
			return nil, cErr
		} else if hit {
			return rb, nil
		}
	}

	baseURL := fmt.Sprintf("%s/%s/%s/v%s", c.releaseBaseURL, rootDir, name, version)
	manifestBytes, err := c.getBytes(ctx, baseURL+"/"+bundle.ManifestFile, maxMetaBytes)
	if err != nil {
		return nil, fmt.Errorf("registry: download %s/%s@%s %s: %w", rootDir, name, version, bundle.ManifestFile, err)
	}
	sigBytes, err := c.getBytes(ctx, baseURL+"/"+bundle.ManifestSigFile, maxMetaBytes)
	if err != nil {
		return nil, fmt.Errorf("registry: download %s/%s@%s %s: %w", rootDir, name, version, bundle.ManifestSigFile, err)
	}
	archiveBytes, err := c.getBytes(ctx, baseURL+"/"+archiveName, maxArchiveBytes)
	if err != nil {
		return nil, fmt.Errorf("registry: download %s/%s@%s %s: %w", rootDir, name, version, archiveName, err)
	}

	m, err := verifyBundleArtifacts(kind, name, version, archiveName, manifestBytes, sigBytes, archiveBytes, c.keySet)
	if err != nil {
		return nil, err
	}

	if !c.disableCache {
		if wErr := c.writeToCache(rootDir, name, version, archiveName, manifestBytes, sigBytes, archiveBytes); wErr != nil {
			return nil, wErr
		}
	}

	return &ResolvedBundle{
		Source:       SourceRegistry,
		Kind:         m.Kind,
		Name:         m.Name,
		Version:      m.Version,
		Description:  m.Description,
		SHA256:       m.SHA256,
		Manifest:     m,
		ArchiveBytes: archiveBytes,
		FromCache:    false,
	}, nil
}

func verifyBundleArtifacts(
	kind bundle.Kind,
	name, version, archiveName string,
	manifestBytes, sigBytes, archiveBytes []byte,
	ks bundle.KeySet,
) (*bundle.Manifest, error) {
	m, err := bundle.VerifyManifest(manifestBytes, string(sigBytes), ks)
	if err != nil {
		return nil, fmt.Errorf("registry: verify %s@%s manifest: %w", name, version, err)
	}
	if m.Kind != kind || m.Name != name || m.Version != version || m.Archive != archiveName {
		return nil, fmt.Errorf(
			"registry: manifest identity mismatch: got %s/%s@%s (%s), want %s/%s@%s (%s)",
			m.Kind, m.Name, m.Version, m.Archive, kind, name, version, archiveName,
		)
	}
	if int64(len(archiveBytes)) != m.SizeBytes {
		return nil, fmt.Errorf("registry: archive size mismatch for %s@%s: got %d, want %d", name, version, len(archiveBytes), m.SizeBytes)
	}
	sum := sha256.Sum256(archiveBytes)
	gotHex := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(gotHex), []byte(m.SHA256)) != 1 {
		return nil, fmt.Errorf("registry: archive sha256 mismatch for %s@%s: got %s, want %s", name, version, gotHex, m.SHA256)
	}
	return m, nil
}

func (c *Client) readFromCache(
	kind bundle.Kind,
	rootDir, name, version, archiveName string,
) (*ResolvedBundle, bool, error) {
	cacheRoot, err := os.OpenRoot(c.cacheDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("registry: open cache root %q: %w", c.cacheDir, err)
	}
	defer func() { _ = cacheRoot.Close() }()

	relDir := filepath.Join(rootDir, name, version)
	manifestBytes, errM := cacheRoot.ReadFile(filepath.Join(relDir, bundle.ManifestFile))
	sigBytes, errS := cacheRoot.ReadFile(filepath.Join(relDir, bundle.ManifestSigFile))
	archiveBytes, errA := cacheRoot.ReadFile(filepath.Join(relDir, archiveName))

	missingCount := 0
	for _, e := range []error{errM, errS, errA} {
		if errors.Is(e, os.ErrNotExist) {
			missingCount++
		} else if e != nil {
			return nil, false, fmt.Errorf("registry: read cache for %s/%s@%s: %w", rootDir, name, version, e)
		}
	}
	if missingCount == 3 {
		return nil, false, nil
	}
	if missingCount > 0 {
		return nil, false, fmt.Errorf("registry: incomplete cache entry for %s/%s@%s (remove cache dir %q to refetch)", rootDir, name, version, filepath.Join(c.cacheDir, relDir))
	}

	m, err := verifyBundleArtifacts(kind, name, version, archiveName, manifestBytes, sigBytes, archiveBytes, c.keySet)
	if err != nil {
		return nil, false, fmt.Errorf("registry: cached bundle failed verification: %w", err)
	}
	return &ResolvedBundle{
		Source:       SourceRegistry,
		Kind:         m.Kind,
		Name:         m.Name,
		Version:      m.Version,
		Description:  m.Description,
		SHA256:       m.SHA256,
		Manifest:     m,
		ArchiveBytes: archiveBytes,
		FromCache:    true,
	}, true, nil
}

func (c *Client) writeToCache(
	rootDir, name, version, archiveName string,
	manifestBytes, sigBytes, archiveBytes []byte,
) error {
	if err := os.MkdirAll(c.cacheDir, 0o750); err != nil {
		return fmt.Errorf("registry: create cache dir %q: %w", c.cacheDir, err)
	}
	cacheRoot, err := os.OpenRoot(c.cacheDir)
	if err != nil {
		return fmt.Errorf("registry: open cache root %q: %w", c.cacheDir, err)
	}
	defer func() { _ = cacheRoot.Close() }()

	relDir := filepath.Join(rootDir, name, version)
	if err := cacheRoot.MkdirAll(relDir, 0o750); err != nil {
		return fmt.Errorf("registry: create cache subdir %q: %w", relDir, err)
	}

	files := []struct {
		name string
		data []byte
	}{
		{name: bundle.ManifestFile, data: manifestBytes},
		{name: bundle.ManifestSigFile, data: sigBytes},
		{name: archiveName, data: archiveBytes},
	}
	for _, f := range files {
		if err := atomicWriteInRoot(cacheRoot, relDir, f.name, f.data); err != nil {
			return err
		}
	}
	return nil
}

func atomicWriteInRoot(root *os.Root, relDir, filename string, data []byte) error {
	finalRel := filepath.Join(relDir, filename)
	tmpRel := filepath.Join(relDir, fmt.Sprintf(".%s.tmp.%d", filename, time.Now().UnixNano()))
	if err := root.WriteFile(tmpRel, data, 0o600); err != nil {
		return fmt.Errorf("registry: write cache temp file %q: %w", tmpRel, err)
	}
	if err := root.Rename(tmpRel, finalRel); err != nil {
		if rmErr := root.Remove(tmpRel); rmErr != nil {
			return fmt.Errorf("registry: rename cache file %q: %w (cleanup %q: %v)", finalRel, err, tmpRel, rmErr)
		}
		return fmt.Errorf("registry: rename cache file %q: %w", finalRel, err)
	}
	return nil
}

func (c *Client) getBytes(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	if err := validateHTTPSURL(rawURL, c.allowedHosts); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "eventsalsa-kit")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response from %s exceeds max size (%d bytes)", rawURL, maxBytes)
	}
	return data, nil
}
