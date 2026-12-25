// Command migrate-gen generates SQL migration files for stream snapshots.
//
// Usage:
//
//	go run eventsalsa.dev/snapshot/cmd/migrate-gen -output migrations -filename init.sql
//
// Or with go generate:
//
//	//go:generate go run eventsalsa.dev/snapshot/cmd/migrate-gen -output migrations
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"eventsalsa.dev/snapshot/migrations"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	config := migrations.DefaultConfig()

	flags := flag.NewFlagSet("migrate-gen", flag.ContinueOnError)
	flags.SetOutput(stderr)

	outputFolder := flags.String("output", config.OutputFolder, "Output folder for migration file")
	outputFilename := flags.String("filename", "", "Output filename (default: timestamp-based)")
	snapshotsTable := flags.String("snapshots-table", config.SnapshotsTable, "Name of snapshots table")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	filenameSet := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "filename" {
			filenameSet = true
		}
	})

	if strings.TrimSpace(*outputFolder) == "" {
		return reportError(stderr, errors.New("output folder cannot be empty"))
	}
	if strings.TrimSpace(*snapshotsTable) == "" {
		return reportError(stderr, errors.New("snapshots table cannot be empty"))
	}
	if filenameSet && strings.TrimSpace(*outputFilename) == "" {
		return reportError(stderr, errors.New("output filename cannot be empty"))
	}

	config.OutputFolder = *outputFolder
	config.SnapshotsTable = *snapshotsTable
	if filenameSet {
		config.OutputFilename = *outputFilename
	}

	if err := migrations.GeneratePostgres(&config); err != nil {
		return reportError(stderr, err)
	}

	if _, err := fmt.Fprintf(stdout, "Generated PostgreSQL migration: %s\n", filepath.Join(config.OutputFolder, config.OutputFilename)); err != nil {
		return 1
	}
	return 0
}

func reportError(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintf(stderr, "Error generating migration: %v\n", err)
	return 1
}
