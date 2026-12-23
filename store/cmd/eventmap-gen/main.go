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
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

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
			fmt.Fprintf(stderr, "Warning: could not auto-detect module path: %v\n", err)
			fmt.Fprintf(stderr, "Using relative import paths. Consider using -module flag.\n")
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

// detectModulePath attempts to detect the Go module path from go.mod file.
func detectModulePath(startDir string) (string, error) {
	dir := startDir
	for {
		content, err := readGoModInDir(dir)
		if err == nil {
			// Extract module path from first line
			lines := string(content)
			if len(lines) > 7 && lines[:7] == "module " {
				endIdx := 7
				for endIdx < len(lines) && lines[endIdx] != '\n' && lines[endIdx] != '\r' {
					endIdx++
				}
				modulePath := lines[7:endIdx]

				// Build import path relative to module root
				relPath, relErr := filepath.Rel(dir, startDir)
				if relErr != nil {
					return modulePath, nil
				}

				if relPath == "." {
					return modulePath, nil
				}

				return filepath.Join(modulePath, filepath.ToSlash(relPath)), nil
			}

			return "", fmt.Errorf("invalid go.mod format")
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

func readGoModInDir(dir string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() {
		//nolint:errcheck // best-effort close on read-only directory root
		_ = root.Close()
	}()

	return root.ReadFile("go.mod")
}
