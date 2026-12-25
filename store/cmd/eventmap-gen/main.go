// Command eventmap-gen generates mapping code between domain events and event sourcing types.
//
// Usage:
//
//	go run eventsalsa.dev/store/cmd/eventmap-gen \
//	  -input internal/core/component/user/domain/user/events \
//	  -output internal/infrastructure/component/user/persistence/es/generated
//
// The tool discovers domain event structs in the input directory and generates
// strongly-typed mapping functions for converting between domain events and
// eventsalsa types (store.Event and store.PersistedEvent).
//
// # Versioned Events
//
// The tool supports event versioning through directory structure. Subdirectories
// named v1, v2, v3, etc. indicate the event version:
//
//	events/
//	  v1/
//	    user_registered.go
//	    user_email_changed.go
//	  v2/
//	    user_registered.go  // New version with different schema
//
// If no version directory exists, the default version is 1.
//
// # Generated Code
//
// The tool generates:
//   - EventTypeOf(e any) - Resolves event type string from domain event
//   - ToESEvents(streamType, streamID, events, opts...) - Converts domain events to store.Event
//   - FromESEvents[T](events) - Converts store.PersistedEvent to domain events (using generics)
//   - Type-safe helpers per event (ToUserRegisteredV1, FromUserRegisteredV1, etc.)
//
// # Clean Architecture
//
// This tool maintains clean architecture boundaries:
//   - Domain events remain pure (no dependency on eventsalsa)
//   - Generated code lives in the infrastructure layer
//   - Generated code may depend on eventsalsa
//   - No runtime reflection or magic
//   - All mapping is explicit and inspectable
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"eventsalsa.dev/store/eventmap"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("eventmap-gen", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		inputDir     = fs.String("input", "", "Input directory containing domain events (required)")
		outputDir    = fs.String("output", "", "Output directory for generated code (required)")
		outputFile   = fs.String("filename", "event_mapping.gen.go", "Output filename")
		packageName  = fs.String("package", "generated", "Package name for generated code")
		modulePath   = fs.String("module", "", "Go module path for import generation (auto-detected if empty)")
		customFields = fs.String("custom", "", "Comma-separated custom-encoded fields (Event.Field or Event.vN.Field)")
		upcasts      = fs.String("upcast", "", "Comma-separated upcast declarations (Event or Event.vM->vN)")
	)

	if err := fs.Parse(args); err != nil {
		return err
	}

	// Validate required flags
	if *inputDir == "" {
		fs.Usage()
		return fmt.Errorf("-input flag is required")
	}

	if *outputDir == "" {
		fs.Usage()
		return fmt.Errorf("-output flag is required")
	}

	customSpecs, err := eventmap.ParseCustomFieldSpecs(*customFields)
	if err != nil {
		return err
	}

	upcastSpecs, err := eventmap.ParseUpcastSpecs(*upcasts)
	if err != nil {
		return err
	}

	// Convert to absolute paths
	absInputDir, err := filepath.Abs(*inputDir)
	if err != nil {
		return fmt.Errorf("invalid input directory: %w", err)
	}

	absOutputDir, err := filepath.Abs(*outputDir)
	if err != nil {
		return fmt.Errorf("invalid output directory: %w", err)
	}

	// Auto-detect module path if not provided
	detectedModulePath := *modulePath
	if detectedModulePath == "" {
		detectedModulePath, err = detectModulePath(absInputDir)
		if err != nil {
			return fmt.Errorf("could not auto-detect module path (pass -module explicitly): %w", err)
		}
	}

	// Configure generator
	config := eventmap.Config{
		InputDir:     absInputDir,
		OutputDir:    absOutputDir,
		OutputFile:   *outputFile,
		PackageName:  *packageName,
		ModulePath:   detectedModulePath,
		CustomFields: customSpecs,
		Upcasts:      upcastSpecs,
	}

	// Create generator
	generator := eventmap.NewGenerator(&config)

	// Discover domain events
	fmt.Fprintf(stdout, "Discovering events in %s...\n", absInputDir)
	if err := generator.Discover(); err != nil {
		return fmt.Errorf("discovering events: %w", err)
	}

	// Generate code
	fmt.Fprintf(stdout, "Generating mapping code...\n")
	if err := generator.Generate(); err != nil {
		return fmt.Errorf("generating code: %w", err)
	}

	outputPath := filepath.Join(absOutputDir, *outputFile)
	fmt.Fprintf(stdout, "Successfully generated: %s\n", outputPath)
	return nil
}

// detectModulePath attempts to detect the Go module path from a go.mod file.
func detectModulePath(startDir string) (string, error) {
	absStart, err := filepath.Abs(startDir)
	if err != nil {
		return "", fmt.Errorf("resolve directory %q: %w", startDir, err)
	}
	dir := absStart
	for {
		content, found, readErr := readGoModInDir(dir)
		if readErr != nil {
			return "", readErr
		}
		if found {
			modulePath, parseErr := parseModulePath(content)
			if parseErr != nil {
				return "", parseErr
			}

			// Build import path relative to module root
			relPath, relErr := filepath.Rel(dir, absStart)
			if relErr != nil {
				return "", fmt.Errorf("compute relative path from %q to %q: %w", dir, absStart, relErr)
			}
			if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("directory %q escapes module root %q", absStart, dir)
			}
			if relPath == "." {
				return modulePath, nil
			}

			return path.Join(modulePath, filepath.ToSlash(relPath)), nil
		}

		// Move up one directory
		parent := filepath.Dir(dir)
		if parent == dir {
			// Reached root
			break
		}
		dir = parent
	}

	return "", fmt.Errorf("go.mod not found")
}

func parseModulePath(content []byte) (string, error) {
	blockDepth := 0
	for line := range strings.SplitSeq(string(content), "\n") {
		code, depthDelta := scanGoModLine(line)
		trimmed := strings.Trim(code, " \t\r")
		if trimmed == "" {
			continue
		}

		if blockDepth == 0 {
			if modPath, matched, err := parseModuleDirective(trimmed); matched {
				return modPath, err
			}
		}

		blockDepth += depthDelta
		if blockDepth < 0 {
			blockDepth = 0
		}
	}

	return "", fmt.Errorf("invalid go.mod format: missing module directive")
}

// scanGoModLine strips any // comment outside quoted strings and reports the
// net parenthesis depth change outside quoted strings.
func scanGoModLine(line string) (code string, depthDelta int) {
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"', '`':
			i = skipQuoted(line, i)
		case '(':
			depthDelta++
		case ')':
			depthDelta--
		case '/':
			if i+1 < len(line) && line[i+1] == '/' {
				return line[:i], depthDelta
			}
		}
	}
	return line, depthDelta
}

// skipQuoted advances from an opening quote index to the matching closing quote,
// or to len(s)-1 if the string is unterminated.
func skipQuoted(s string, start int) int {
	quote := s[start]
	for i := start + 1; i < len(s); i++ {
		if quote == '"' && s[i] == '\\' {
			i++
			continue
		}
		if s[i] == quote {
			return i
		}
	}
	return len(s) - 1
}

func parseModuleDirective(line string) (modPath string, matched bool, err error) {
	if line == "module" {
		return "", true, fmt.Errorf("invalid go.mod format: missing module path")
	}
	if !strings.HasPrefix(line, "module") {
		return "", false, nil
	}
	if line[len("module")] != ' ' && line[len("module")] != '\t' {
		return "", false, nil
	}

	rawPath := strings.TrimLeft(line[len("module"):], " \t")
	modPath, err = parseModulePathToken(rawPath)
	if err != nil {
		return "", true, fmt.Errorf("invalid go.mod format: %w", err)
	}
	return modPath, true, nil
}

func parseModulePathToken(raw string) (string, error) {
	var (
		modPath string
		err     error
	)
	if raw[0] == '"' || raw[0] == '`' {
		modPath, err = strconv.Unquote(raw)
		if err != nil {
			return "", fmt.Errorf("invalid quoted module path: %w", err)
		}
	} else {
		if strings.ContainsAny(raw, " \t\"'`()") {
			return "", fmt.Errorf("invalid module path %q", raw)
		}
		modPath = raw
	}

	if modPath == "" || strings.ContainsAny(modPath, " \t\r\n") {
		return "", fmt.Errorf("invalid module path %q", modPath)
	}
	return modPath, nil
}

func readGoModInDir(dir string) (content []byte, found bool, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false, fmt.Errorf("open directory %q: %w", dir, err)
	}
	defer func() {
		//nolint:errcheck // best-effort close on read-only directory root
		_ = root.Close()
	}()

	content, err = root.ReadFile("go.mod")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read go.mod in %q: %w", dir, err)
	}
	return content, true, nil
}
