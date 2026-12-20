package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"eventsalsa.dev/choreo/mcp"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return fmt.Errorf("root path cannot be empty")
	}
	*s = append(*s, trimmed)
	return nil
}

func runMCP(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	var roots stringSliceFlag
	fs.Var(&roots, "root", "Allowed workspace directory for file reads and HTML output writes (repeatable)")
	cdnAssets := fs.Bool("cdn-assets", false, "Load Cytoscape/Dagre from pinned jsDelivr URLs in ui://choreo/viewer")
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo mcp [flags]", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo mcp: unexpected arguments %v", fs.Args())
	}
	srv, err := mcp.NewServer(stdin, stdout, mcp.Config{
		Roots:     roots,
		CDNAssets: *cdnAssets,
		Version:   version,
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = srv.Close()
	}()
	return srv.Run(context.Background())
}
