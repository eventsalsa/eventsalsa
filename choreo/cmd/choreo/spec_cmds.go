package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/viewer"
)

func loadSnapshotAndAggregates(path, specPath string) (*choreo.Snapshot, *viewer.AggregateLookup, error) {
	isSpec, specErr := spec.IsSpecPath(path)
	if specErr != nil {
		return nil, nil, specErr
	}
	if isSpec {
		ws, err := loadAndValidateSpec(path, nil)
		if err != nil {
			return nil, nil, err
		}
		snap, err := spec.CompilePreviewSnapshot(ws)
		if err != nil {
			return nil, nil, err
		}
		return snap, viewer.NewAggregateLookup(spec.AggregateOwnership(ws)), nil
	}
	snap, err := choreo.ReadSnapshotFile(path)
	if err != nil {
		return nil, nil, err
	}
	var agg *viewer.AggregateLookup
	if strings.TrimSpace(specPath) != "" {
		ws, specErr := loadAndValidateSpec(specPath, nil)
		if specErr != nil {
			return nil, nil, specErr
		}
		agg = viewer.NewAggregateLookup(spec.AggregateOwnership(ws))
	}
	return snap, agg, nil
}

func loadSnapshotOrSpec(path string) (*choreo.Snapshot, error) {
	isSpec, specErr := spec.IsSpecPath(path)
	if specErr != nil {
		return nil, specErr
	}
	if isSpec {
		ws, err := loadAndValidateSpec(path, nil)
		if err != nil {
			return nil, err
		}
		return spec.CompilePreviewSnapshot(ws)
	}
	return choreo.ReadSnapshotFile(path)
}

func loadAndValidateSpec(target string, base *spec.Workspace) (*spec.Workspace, error) {
	ws, parseDiags, err := spec.LoadPath(target)
	if err != nil {
		return nil, err
	}
	all := make([]spec.Diagnostic, 0, len(parseDiags))
	all = append(all, parseDiags...)
	lintDiags, err := lint.Analyze(ws, lint.Config{BaseWorkspace: base})
	if err != nil {
		return nil, err
	}
	all = append(all, lintDiags...)
	for i := range all {
		if all[i].Severity == spec.SeverityError {
			return nil, fmt.Errorf("spec validation failed: %s", all[i].String())
		}
	}
	return ws, nil
}

func runFmt(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("fmt", flag.ContinueOnError)
	writeBack := fs.Bool("w", false, "Write formatted result back to source files")
	checkOnly := fs.Bool("check", false, "Fail if any .choreo file is not canonically formatted")
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo fmt [flags] [paths...]", stdout); err != nil {
		return err
	} else if help {
		return nil
	}

	targets := fs.Args()
	if len(targets) == 0 {
		targets = []string{"."}
	}

	files, err := collectSpecTargets(targets)
	if err != nil {
		return err
	}

	var unformatted []string
	for _, p := range files {
		changed, fmtErr := formatOneSpecFile(p, *writeBack, *checkOnly, stdout)
		if fmtErr != nil {
			return fmtErr
		}
		if *checkOnly && changed {
			unformatted = append(unformatted, filepath.Clean(p))
		}
	}

	if len(unformatted) > 0 {
		return fmt.Errorf("choreo fmt: unformatted file(s): %s", strings.Join(unformatted, ", "))
	}
	return nil
}

func formatOneSpecFile(path string, writeBack, checkOnly bool, stdout io.Writer) (bool, error) {
	clean := filepath.Clean(path)
	// #nosec G304 -- user-supplied .choreo path
	//nolint:gosec // G304: user-supplied .choreo path
	src, rErr := os.ReadFile(clean)
	if rErr != nil {
		return false, fmt.Errorf("choreo fmt read %s: %w", clean, rErr)
	}
	formatted, fErr := spec.FormatSource(clean, src)
	if fErr != nil {
		return false, fErr
	}
	changed := !bytes.Equal(src, formatted)
	if writeBack && changed {
		// #nosec G304,G703 -- user-supplied .choreo path
		//nolint:gosec // G304,G703: user-supplied .choreo path
		if wErr := os.WriteFile(clean, formatted, 0o600); wErr != nil {
			return false, fmt.Errorf("choreo fmt write %s: %w", clean, wErr)
		}
		return true, nil
	}
	if !writeBack && !checkOnly {
		if _, wErr := stdout.Write(formatted); wErr != nil {
			return changed, wErr
		}
	}
	return changed, nil
}

func collectSpecTargets(targets []string) ([]string, error) {
	seen := make(map[string]bool)
	var files []string
	for _, t := range targets {
		paths, _, err := spec.DiscoverFiles(t)
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			if !seen[p] {
				seen[p] = true
				files = append(files, p)
			}
		}
	}
	return files, nil
}

func runLint(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("lint", flag.ContinueOnError)
	basePath := fs.String("base", "", "Optional baseline .choreo spec path or directory for version checks")
	strict := fs.Bool("strict", false, "Treat warnings as errors")
	jsonOut := fs.Bool("json", false, "Emit diagnostics as JSON")
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo lint [flags] [path]", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("choreo lint: unexpected arguments %v (accepts at most one path)", fs.Args()[1:])
	}

	target := "."
	if fs.NArg() > 0 {
		target = fs.Arg(0)
	}

	baseWS, err := loadLintBase(*basePath)
	if err != nil {
		return err
	}

	ws, parseDiags, err := spec.LoadPath(target)
	if err != nil {
		return err
	}
	all := make([]spec.Diagnostic, 0, len(parseDiags))
	all = append(all, parseDiags...)
	lintDiags, err := lint.Analyze(ws, lint.Config{BaseWorkspace: baseWS})
	if err != nil {
		return err
	}
	all = append(all, lintDiags...)

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if eErr := enc.Encode(all); eErr != nil {
			return eErr
		}
	} else {
		for i := range all {
			if _, pErr := fmt.Fprintln(stdout, all[i].String()); pErr != nil {
				return pErr
			}
		}
	}

	if hasDiagSeverity(all, *strict) {
		return fmt.Errorf("choreo lint: found %d diagnostic(s)", len(all))
	}
	if !*jsonOut && len(all) == 0 {
		_, _ = fmt.Fprintf(stdout, "Choreography spec lint passed (%d context(s), %d scenario(s))\n",
			len(ws.Contexts), len(ws.Scenarios))
	}
	return nil
}

func loadLintBase(basePath string) (*spec.Workspace, error) {
	if strings.TrimSpace(basePath) == "" {
		return nil, nil
	}
	baseWS, baseDiags, err := spec.LoadPath(basePath)
	if err != nil {
		return nil, err
	}
	if hasDiagSeverity(baseDiags, true) {
		return nil, fmt.Errorf("choreo lint: baseline spec has parse errors: %s", baseDiags[0].String())
	}
	return baseWS, nil
}

func hasDiagSeverity(diags []spec.Diagnostic, strict bool) bool {
	for i := range diags {
		if diags[i].Severity == spec.SeverityError || (strict && diags[i].Severity == spec.SeverityWarning) {
			return true
		}
	}
	return false
}

func runVerify(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	specPath := fs.String("spec", "", "Path to .choreo specification file or directory")
	tracePath := fs.String("trace", "", "Path to live choreography-trace.json snapshot")
	baseSpec := fs.String("base", "", "Optional baseline .choreo specification for version checks")
	allowUnexercised := fs.Bool("allow-unexercised", false, "Allow declared elements absent from live snapshot")
	jsonOut := fs.Bool("json", false, "Emit verification report as JSON")
	if help, err := parseSubcommandFlags(fs, args, "Usage: choreo verify -spec <path> -trace <path> [flags]", stdout); err != nil {
		return err
	} else if help {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("choreo verify: unexpected arguments %v", fs.Args())
	}
	if strings.TrimSpace(*specPath) == "" || strings.TrimSpace(*tracePath) == "" {
		return errors.New("choreo verify: both -spec and -trace are required")
	}

	ws, err := loadVerifySpec(*specPath, *baseSpec)
	if err != nil {
		return err
	}
	live, err := choreo.ReadSnapshotFile(*tracePath)
	if err != nil {
		return err
	}

	report, err := spec.Verify(ws, live, spec.VerifyConfig{
		AllowUnexercised: *allowUnexercised,
	})
	if err != nil {
		return err
	}

	if report.OK {
		if err := applyCompiledParity(ws, live, report, *allowUnexercised); err != nil {
			return err
		}
	}
	if err := writeVerifyReport(stdout, report, *jsonOut); err != nil {
		return err
	}
	if !report.OK {
		return fmt.Errorf("choreo verify failed: %d structural mismatch(es)", len(report.Mismatches))
	}
	if !*jsonOut {
		_, _ = fmt.Fprintf(stdout, "Choreography verification passed (%d context(s), %d trace node(s))\n",
			len(ws.Contexts), len(live.Nodes))
	}
	return nil
}

func loadVerifySpec(specPath, baseSpec string) (*spec.Workspace, error) {
	var baseWS *spec.Workspace
	if strings.TrimSpace(baseSpec) != "" {
		var err error
		baseWS, err = loadAndValidateSpec(baseSpec, nil)
		if err != nil {
			return nil, err
		}
	}
	return loadAndValidateSpec(specPath, baseWS)
}

func writeVerifyReport(stdout io.Writer, report *spec.VerifyReport, jsonOut bool) error {
	if jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}
	for _, mm := range report.Mismatches {
		_, _ = fmt.Fprintf(stdout, "[%s] %s: %s\n", mm.Kind, mm.Element, mm.Detail)
	}
	return nil
}

func applyCompiledParity(ws *spec.Workspace, live *choreo.Snapshot, report *spec.VerifyReport, allowUnexercised bool) error {
	if allowUnexercised {
		return nil
	}
	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		return err
	}
	d, err := diff.Compare(compiled, live, diff.WithStructural())
	if err != nil {
		return err
	}
	s := d.Summary
	if s.AddedNodes+s.RemovedNodes+s.ChangedNodes+s.AddedEdges+s.RemovedEdges > 0 {
		report.OK = false
		report.Mismatches = append(report.Mismatches, spec.Mismatch{
			Kind:    "parity-mismatch",
			Element: "spec/trace structural diff",
			Detail:  fmt.Sprintf("spec/trace diff is not empty (+%d / -%d / ~%d nodes, +%d / -%d edges)", s.AddedNodes, s.RemovedNodes, s.ChangedNodes, s.AddedEdges, s.RemovedEdges),
		})
	}
	return nil
}
