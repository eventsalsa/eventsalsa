// Command migrate-gen generates SQL migration files for the PostgreSQL keystore.
//
// Usage:
//
//	go run eventsalsa.dev/encryption/cmd/migrate-gen -output migrations
//
// Or print the SQL directly:
//
//	go run eventsalsa.dev/encryption/cmd/migrate-gen -stdout
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"eventsalsa.dev/encryption/postgres/migrations"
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
	schema := flags.String("schema", config.Postgres.Schema, "Schema name for encryption keys")
	table := flags.String("table", config.Postgres.Table, "Table name for encryption keys")
	stdoutMode := flags.Bool("stdout", false, "Print the migration to stdout instead of writing a file")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	filenameSet, err := validateVisitedFlags(flags)
	if err != nil {
		return reportError(stderr, err)
	}

	config.OutputFolder = *outputFolder
	config.Postgres.Schema = *schema
	config.Postgres.Table = *table
	if filenameSet {
		config.OutputFilename = *outputFilename
	}

	if *stdoutMode {
		sql, err := migrations.SQL(config.Postgres)
		if err != nil {
			return reportError(stderr, err)
		}
		if _, err := fmt.Fprint(stdout, sql); err != nil {
			return 1
		}
		return 0
	}

	if err := migrations.GeneratePostgres(&config); err != nil {
		return reportError(stderr, err)
	}

	if _, err := fmt.Fprintf(stdout, "Generated PostgreSQL migration: %s\n", filepath.Join(config.OutputFolder, config.OutputFilename)); err != nil {
		return 1
	}
	return 0
}

func validateVisitedFlags(flags *flag.FlagSet) (filenameSet bool, err error) {
	var blankFlag string
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "filename":
			filenameSet = true
			if blankFlag == "" && strings.TrimSpace(f.Value.String()) == "" {
				blankFlag = f.Name
			}
		case "output", "schema", "table":
			if blankFlag == "" && strings.TrimSpace(f.Value.String()) == "" {
				blankFlag = f.Name
			}
		}
	})
	if blankFlag != "" {
		return false, fmt.Errorf("-%s cannot be empty", blankFlag)
	}
	return filenameSet, nil
}

func reportError(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintf(stderr, "Error generating migration: %v\n", err)
	return 1
}
