// Command choreo compiles raw choreography JSONL spans, renders standalone Event Storming
// maps and PR diff viewers, computes semantic diffs, and enforces contract CI checks.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/lsp"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/viewer"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return errors.New("choreo: missing subcommand (compile, render, diff, check, fmt, lint, verify, lsp, mcp, version)")
	}
	switch args[0] {
	case "compile":
		return runCompile(args[1:], stdout)
	case "render":
		return runRender(args[1:], stdout)
	case "diff":
		return runDiff(args[1:], stdout)
	case "check":
		return runCheck(args[1:], stdout)
	case "fmt":
		return runFmt(args[1:], stdout)
	case "lint":
		return runLint(args[1:], stdout)
	case "verify":
		return runVerify(args[1:], stdout)
	case "lsp":
		return runLSP(args[1:], os.Stdin, stdout)
	case "mcp":
		return runMCP(args[1:], os.Stdin, stdout)
	case "version", "-version", "--version":
		return runVersion(args[1:], stdout)
	case "-h", "--help", "help":
		printUsage(stdout)
		return nil
	default:
		return fmt.Errorf(
			"choreo: unknown subcommand %q (want compile, render, diff, check, fmt, lint, verify, lsp, mcp, or version)",
			args[0],
		)
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: choreo <compile|render|diff|check|fmt|lint|verify|lsp|mcp|version> [flags]")
}

func parseSubcommandFlags(
	fs *flag.FlagSet,
	args []string,
	usageLine string,
	stdout io.Writer,
) (helpPrinted bool, err error) {
	fs.SetOutput(io.Discard)
	if parseErr := fs.Parse(args); parseErr != nil {
		if errors.Is(parseErr, flag.ErrHelp) {
			_, _ = fmt.Fprintln(stdout, usageLine)
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			fs.SetOutput(io.Discard)
			return true, nil
		}
		return false, parseErr
	}
	return false, nil
}

func runVersion(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo version", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo version: unexpected arguments %v", fs.Args())
	}
	_, err := fmt.Fprintln(stdout, formatVersion(version, commit, date, readBuildInfo()))
	return err
}

func readBuildInfo() *debug.BuildInfo {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	return info
}

func formatVersion(ver, rev, built string, info *debug.BuildInfo) string {
	v := strings.TrimSpace(ver)
	c := strings.TrimSpace(rev)
	d := strings.TrimSpace(built)
	if info != nil {
		if (v == "" || v == "dev") && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = strings.TrimPrefix(info.Main.Version, "v")
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if c == "" {
					c = s.Value
				}
			case "vcs.time":
				if d == "" {
					d = s.Value
				}
			}
		}
	}
	if v == "" {
		v = "dev"
	}
	var meta []string
	if c != "" {
		meta = append(meta, "commit "+c)
	}
	if d != "" {
		meta = append(meta, "built "+d)
	}
	if len(meta) == 0 {
		return fmt.Sprintf("choreo version %s", v)
	}
	return fmt.Sprintf("choreo version %s (%s)", v, strings.Join(meta, ", "))
}

func runLSP(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("lsp", flag.ContinueOnError)
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo lsp", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo lsp: unexpected arguments %v", fs.Args())
	}
	return lsp.NewServer(stdin, stdout).Run(context.Background())
}

func runCompile(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compile", flag.ContinueOnError)
	rawDir := fs.String("raw-dir", "", "Directory containing *.jsonl raw trace files")
	output := fs.String("output", "choreography-trace.json", "Canonical snapshot output path")
	liveTS := fs.Bool("live-timestamps", false, "Preserve recorded wall-clock timestamps")
	pruneRetries := fs.Bool("prune-retries", false, "Collapse superseded and duplicate all-rejected retry subtrees")
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo compile -raw-dir <dir> [flags]", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo compile: unexpected arguments %v", fs.Args())
	}
	if strings.TrimSpace(*rawDir) == "" {
		return errors.New("choreo compile: -raw-dir is required")
	}

	rawNodes, err := choreo.ReadRawDir(*rawDir)
	if err != nil {
		return err
	}
	var compileOpts []choreo.CompileOption
	if *liveTS {
		compileOpts = append(compileOpts, choreo.WithLiveTimestamps())
	}
	if *pruneRetries {
		compileOpts = append(compileOpts, choreo.WithPruneSupersededRetries())
	}
	snap, err := choreo.Canonicalize(rawNodes, compileOpts...)
	if err != nil {
		return err
	}
	if writeErr := choreo.WriteSnapshotFile(*output, snap); writeErr != nil {
		return writeErr
	}
	_, _ = fmt.Fprintf(stdout, "Compiled %d raw spans -> %d nodes (%s)\n", len(rawNodes), len(snap.Nodes), *output)
	return nil
}

func runRender(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	input := fs.String("input", "choreography-trace.json", "Canonical snapshot JSON or .choreo spec path")
	specPath := fs.String("spec", "", "Optional .choreo spec path to enrich rendered traces with aggregate ownership")
	output := fs.String("output", "choreography-map.html", "Output HTML viewer path")
	title := fs.String("title", "", "Custom HTML page title")
	theme := fs.String("theme", "", "Initial viewer theme (system, stickies-dark, stickies-light)")
	bundle := fs.Bool("bundle-assets", true, "Inline Cytoscape + Dagre JS assets for offline use")
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo render [flags]", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo render: unexpected arguments %v", fs.Args())
	}

	snap, agg, err := loadSnapshotAndAggregates(*input, *specPath)
	if err != nil {
		return err
	}
	if renderErr := viewer.RenderSnapshotFile(*output, snap, viewer.Options{
		Title:        *title,
		Theme:        *theme,
		BundleAssets: *bundle,
		Aggregates:   agg,
	}); renderErr != nil {
		return renderErr
	}
	_, _ = fmt.Fprintf(stdout, "Rendered choreography map (%d nodes) -> %s\n", len(snap.Nodes), *output)
	return nil
}

func runDiff(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	basePath := fs.String("base", "", "Baseline snapshot JSON or .choreo spec path")
	headPath := fs.String("head", "", "Head snapshot JSON or .choreo spec path")
	baseRef := fs.String("base-ref", "base", "Baseline Git ref label")
	headRef := fs.String("head-ref", "head", "Head Git ref label")
	jsonOut := fs.String("json-out", "", "Semantic diff JSON output path")
	htmlOut := fs.String("html-out", "", "Interactive diff HTML output path")
	mdOut := fs.String("md-out", "", "GitHub PR Markdown summary output path")
	theme := fs.String("theme", "", "Initial HTML viewer theme (system, stickies-dark, stickies-light)")
	bundle := fs.Bool("bundle-assets", true, "Inline Cytoscape + Dagre JS assets into HTML output")
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo diff -head <path> [flags]", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo diff: unexpected arguments %v", fs.Args())
	}
	if strings.TrimSpace(*headPath) == "" {
		return errors.New("choreo diff: -head is required")
	}

	var baseSnap *choreo.Snapshot
	if strings.TrimSpace(*basePath) != "" {
		var err error
		baseSnap, err = loadSnapshotOrSpec(*basePath)
		if err != nil {
			return err
		}
	}
	headSnap, err := loadSnapshotOrSpec(*headPath)
	if err != nil {
		return err
	}

	compareOpts := []diff.CompareOption{diff.WithRefs(*baseRef, *headRef)}
	if strings.TrimSpace(*basePath) != "" {
		baseIsSpec, specErr := spec.IsSpecPath(*basePath)
		if specErr != nil {
			return specErr
		}
		headIsSpec, specErr := spec.IsSpecPath(*headPath)
		if specErr != nil {
			return specErr
		}
		if baseIsSpec != headIsSpec {
			compareOpts = append(compareOpts, diff.WithStructural())
		}
	}
	d, err := diff.Compare(baseSnap, headSnap, compareOpts...)
	if err != nil {
		return err
	}
	if writeErr := writeDiffOutputs(d, *jsonOut, *htmlOut, *mdOut, *theme, *bundle); writeErr != nil {
		return writeErr
	}
	_, _ = fmt.Fprintf(
		stdout,
		"Computed choreography diff: +%d / -%d / ~%d nodes, %d touched flows\n",
		d.Summary.AddedNodes,
		d.Summary.RemovedNodes,
		d.Summary.ChangedNodes,
		d.Summary.TouchedFlows,
	)
	return nil
}

func writeDiffOutputs(d *diff.ChoreographyDiff, jsonOut, htmlOut, mdOut, theme string, bundle bool) error {
	if strings.TrimSpace(jsonOut) != "" {
		if err := diff.WriteDiffFile(jsonOut, d); err != nil {
			return err
		}
	}
	if strings.TrimSpace(htmlOut) != "" {
		if err := viewer.RenderDiffFile(htmlOut, d, viewer.Options{Theme: theme, BundleAssets: bundle}); err != nil {
			return err
		}
	}
	if strings.TrimSpace(mdOut) != "" {
		clean := filepath.Clean(mdOut)
		// #nosec G703 -- caller-supplied markdown artifact path
		//nolint:gosec // G703: caller-supplied markdown artifact path
		if mkErr := os.MkdirAll(filepath.Dir(clean), 0o750); mkErr != nil {
			return fmt.Errorf("create markdown output dir: %w", mkErr)
		}
		md, mdErr := diff.RenderMarkdown(d)
		if mdErr != nil {
			return mdErr
		}
		// #nosec G304,G703 -- caller-supplied markdown artifact path
		//nolint:gosec // G304,G703: caller-supplied markdown artifact path
		if writeErr := os.WriteFile(clean, []byte(md), 0o600); writeErr != nil {
			return fmt.Errorf("write markdown diff %s: %w", clean, writeErr)
		}
	}
	return nil
}

func runCheck(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	diffPath := fs.String("diff", "choreography-diff.json", "Semantic diff JSON input path generated by `choreo diff -json-out`")
	specPath := fs.String("spec", "", "Optional .choreo spec file or directory allowing deprecated contract tombstones")
	failRemovedContracts := fs.Bool("fail-on-removed-contracts", false, "Fail if any published contract boundary disappeared")
	failRemovedNodes := fs.Bool("fail-on-removed-nodes", false, "Fail if any canonical node disappeared")
	const checkUsage = "Usage: choreo check -diff <diff.json> [-spec <path>] [flags]\n\n" +
		"Two-step workflow: generate diff JSON with `choreo diff -base <base> -head <head> -json-out diff.json`,\n" +
		"then validate it with `choreo check -diff diff.json` (check does not accept -base or -head)."
	if help, err := parseSubcommandFlags(fs, args, checkUsage, stdout); err != nil {
		switch err.Error() {
		case "flag provided but not defined: -base", "flag provided but not defined: -head":
			return fmt.Errorf("%w (hint: run `choreo diff -base <base> -head <head> -json-out diff.json` first, then `choreo check -diff diff.json`)", err)
		}
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo check: unexpected arguments %v (use -diff <path>)", fs.Args())
	}

	d, err := diff.ReadDiffFile(*diffPath)
	if err != nil {
		return err
	}
	var deprecated map[string]bool
	if strings.TrimSpace(*specPath) != "" {
		deprecated, err = loadDeprecatedContracts(*specPath)
		if err != nil {
			return err
		}
	}
	if chkErr := diff.Check(d, diff.CheckConfig{
		DeprecatedContracts:    deprecated,
		FailOnRemovedContracts: *failRemovedContracts,
		FailOnRemovedNodes:     *failRemovedNodes,
	}); chkErr != nil {
		return chkErr
	}
	_, _ = fmt.Fprintf(stdout, "Choreography check passed (%s)\n", *diffPath)
	return nil
}

func loadDeprecatedContracts(specPath string) (map[string]bool, error) {
	ws, parseDiags, err := spec.LoadPath(specPath)
	if err != nil {
		return nil, err
	}
	for i := range parseDiags {
		if parseDiags[i].Severity == spec.SeverityError {
			return nil, fmt.Errorf("spec parse failed: %s", parseDiags[i].String())
		}
	}
	out := make(map[string]bool)
	for _, mc := range ws.Contexts {
		for _, ct := range mc.Contracts {
			if ct.Deprecated && strings.TrimSpace(ct.ID) != "" {
				out[strings.TrimSpace(ct.ID)] = true
			}
		}
	}
	return out, nil
}
