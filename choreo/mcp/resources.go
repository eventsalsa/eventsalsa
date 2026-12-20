package mcp

import (
	"fmt"
	"strings"

	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/viewer"
)

const grammarResourceURI = "choreo://grammar"

func (s *Server) viewerResourceURI() string {
	if s.cfg.CDNAssets {
		return viewer.AppResourceURI + "?cdn=1"
	}
	return viewer.AppResourceURI
}

func (s *Server) viewerResourceMeta() map[string]any {
	if !s.cfg.CDNAssets {
		return nil
	}
	return map[string]any{
		"ui": UIMeta{
			CSP: &UICSP{
				ResourceDomains: []string{viewer.CDNOrigin},
			},
		},
	}
}

func (s *Server) listResources() ListResourcesResult {
	grammarText := spec.GrammarReference()
	grammarSize := int64(len(grammarText))
	rendered := s.renders.List()
	resources := make([]Resource, 0, 2+len(rendered))
	resources = append(resources,
		Resource{
			URI:         grammarResourceURI,
			Name:        "choreo-grammar",
			Description: "Concise .choreo DSL syntax and diagnostic code reference",
			MIMEType:    "text/markdown",
			Size:        &grammarSize,
		},
		Resource{
			URI:         s.viewerResourceURI(),
			Name:        "choreo-viewer",
			Description: "Interactive Event Storming choreography map viewer (MCP Apps UI shell)",
			MIMEType:    viewer.AppMIMEType,
			Meta:        s.viewerResourceMeta(),
		},
	)
	resources = append(resources, rendered...)
	return ListResourcesResult{Resources: resources}
}

func (s *Server) readResource(uri string) (ReadResourceResult, *ResponseError) {
	trimmed := strings.TrimSpace(uri)
	switch {
	case trimmed == grammarResourceURI:
		return ReadResourceResult{
			Contents: []ResourceContents{{
				URI:      grammarResourceURI,
				MIMEType: "text/markdown",
				Text:     spec.GrammarReference(),
			}},
		}, nil
	case trimmed == s.viewerResourceURI():
		shell, err := viewer.RenderAppShell(viewer.Options{
			BundleAssets: !s.cfg.CDNAssets,
		})
		if err != nil {
			return ReadResourceResult{}, &ResponseError{
				Code:    errInternal,
				Message: fmt.Sprintf("render viewer shell: %v", err),
			}
		}
		return ReadResourceResult{
			Contents: []ResourceContents{{
				URI:      trimmed,
				MIMEType: viewer.AppMIMEType,
				Text:     string(shell),
				Meta:     s.viewerResourceMeta(),
			}},
		}, nil
	case strings.HasPrefix(trimmed, renderURIPrefix):
		htmlBytes, ok := s.renders.Get(trimmed)
		if !ok {
			return ReadResourceResult{}, &ResponseError{
				Code:    errResourceNotFound,
				Message: fmt.Sprintf("render resource %q not found or evicted", trimmed),
			}
		}
		return ReadResourceResult{
			Contents: []ResourceContents{{
				URI:      trimmed,
				MIMEType: "text/html",
				Text:     string(htmlBytes),
			}},
		}, nil
	default:
		return ReadResourceResult{}, &ResponseError{
			Code:    errResourceNotFound,
			Message: fmt.Sprintf("unknown resource %q", trimmed),
		}
	}
}
