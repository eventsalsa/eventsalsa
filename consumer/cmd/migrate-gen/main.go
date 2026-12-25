// Command migrate-gen generates SQL migration files for consumer infrastructure.
//
// Usage:
//
//	go run eventsalsa.dev/consumer/cmd/migrate-gen -output migrations -filename init_consumer.sql
//
// Or with go generate:
//
//	//go:generate go run eventsalsa.dev/consumer/cmd/migrate-gen -output migrations
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"eventsalsa.dev/consumer/migrations"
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
	instancesTable := flags.String("instances-table", config.InstancesTable, "Name of consumer instances table")
	assignmentsTable := flags.String("assignments-table", config.AssignmentsTable, "Name of handler assignments table")
	checkpointsTable := flags.String("checkpoints-table", config.CheckpointsTable, "Name of handler checkpoints table")
	leaderLeasesTable := flags.String("leader-leases-table", config.LeaderLeasesTable, "Name of leader lease table")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}

		return 2
	}

	config.OutputFolder = *outputFolder
	config.InstancesTable = *instancesTable
	config.AssignmentsTable = *assignmentsTable
	config.CheckpointsTable = *checkpointsTable
	config.LeaderLeasesTable = *leaderLeasesTable

	filenameSet := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "filename" {
			filenameSet = true
		}
	})
	if filenameSet {
		config.OutputFilename = *outputFilename
	}

	if err := migrations.GeneratePostgres(&config); err != nil {
		if _, writeErr := fmt.Fprintf(stderr, "Error generating migration: %v\n", err); writeErr != nil {
			return 1
		}
		return 1
	}

	if _, err := fmt.Fprintf(stdout, "Generated PostgreSQL migration: %s\n", filepath.Join(config.OutputFolder, config.OutputFilename)); err != nil {
		return 1
	}
	return 0
}
