package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
)

const (
	renderURIPrefix      = "choreo://renders/"
	maxStoredRenders     = 8
	maxStoredRenderBytes = 16 << 20 // 16 MiB total across retained HTML renders
)

type storedRender struct {
	uri   string
	name  string
	title string
	html  []byte
}

// RenderStore retains a bounded set of recently rendered HTML artifacts for resources/read.
type RenderStore struct {
	byURI      map[string]*storedRender
	latestURI  string
	latestRes  *renderResult
	order      []string
	totalBytes int
	mu         sync.Mutex
}

// NewRenderStore constructs an empty bounded RenderStore.
func NewRenderStore() *RenderStore {
	return &RenderStore{
		byURI: make(map[string]*storedRender),
	}
}

// Put stores html under a deterministic URI derived from its content and title, returning (uri, name, stored).
// Artifacts exceeding maxStoredRenderBytes are skipped rather than evicting all smaller renders.
func (s *RenderStore) Put(html []byte, title string) (uri, name string, stored bool) {
	return s.putWithResult(html, title, nil)
}

func (s *RenderStore) putWithResult(html []byte, title string, res *renderResult) (uri, name string, stored bool) {
	h := sha256.New()
	_, _ = h.Write(html)
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(title))
	id := hex.EncodeToString(h.Sum(nil)[:8])
	name = id + ".html"
	uri = renderURIPrefix + name
	if len(html) > maxStoredRenderBytes {
		return uri, name, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if res != nil {
		copiedRes := *res
		s.latestRes = &copiedRes
		s.latestURI = uri
	}

	if _, exists := s.byURI[uri]; exists {
		s.touchOrder(uri)
		return uri, name, true
	}

	for len(s.order) > 0 && (len(s.order) >= maxStoredRenders || s.totalBytes+len(html) > maxStoredRenderBytes) {
		oldestURI := s.order[0]
		s.order = s.order[1:]
		if entry, ok := s.byURI[oldestURI]; ok {
			s.totalBytes -= len(entry.html)
			delete(s.byURI, oldestURI)
		}
	}

	copied := make([]byte, len(html))
	copy(copied, html)
	s.byURI[uri] = &storedRender{
		uri:   uri,
		name:  name,
		title: title,
		html:  copied,
	}
	s.order = append(s.order, uri)
	s.totalBytes += len(copied)
	return uri, name, true
}

func (s *RenderStore) touchOrder(uri string) {
	idx := slices.Index(s.order, uri)
	if idx < 0 || idx == len(s.order)-1 {
		return
	}
	copy(s.order[idx:], s.order[idx+1:])
	s.order[len(s.order)-1] = uri
}

func (s *RenderStore) latest() (res renderResult, uri, name string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.latestRes == nil {
		return renderResult{}, "", "", false
	}
	entryName := ""
	if s.latestURI != "" {
		if entry, exists := s.byURI[s.latestURI]; exists {
			entryName = entry.name
		}
	}
	return *s.latestRes, s.latestURI, entryName, true
}

// Get returns a copy of the stored HTML artifact for uri, if still retained.
func (s *RenderStore) Get(uri string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.byURI[uri]
	if !ok {
		return nil, false
	}
	out := make([]byte, len(entry.html))
	copy(out, entry.html)
	return out, true
}

// List returns Resource descriptors for currently retained HTML renders from least to most recently used.
func (s *RenderStore) List() []Resource {
	s.mu.Lock()
	defer s.mu.Unlock()

	res := make([]Resource, 0, len(s.order))
	for _, uri := range s.order {
		entry, ok := s.byURI[uri]
		if !ok {
			continue
		}
		sz := int64(len(entry.html))
		desc := "Rendered choreography HTML map"
		if entry.title != "" {
			desc = "Rendered choreography HTML map: " + entry.title
		}
		res = append(res, Resource{
			URI:         entry.uri,
			Name:        entry.name,
			Description: desc,
			MIMEType:    "text/html",
			Size:        &sz,
		})
	}
	return res
}
