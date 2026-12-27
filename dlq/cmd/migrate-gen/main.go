// Command migrate-gen generates PostgreSQL SQL migration files for the
// dead-letter queue schema.
//
// Usage:
//
//	go run eventsalsa.dev/dlq/cmd/migrate-gen -output migrations -filename init_dlq.sql
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"eventsalsa.dev/dlq/migrations"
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
	entriesTable := flags.String("entries-table", config.EntriesTable, "Name of active DLQ entries table")
	archiveTable := flags.String("archive-table", config.ArchiveTable, "Name of terminal DLQ archive table")
	partitionStrategy := flags.String(
		"partition-strategy",
		string(config.Partitioning.Strategy),
		"Archive partition strategy: none, native, partman",
	)
	partitionInterval := flags.String(
		"partition-interval",
		string(config.Partitioning.Interval),
		"Archive partition interval: \"1 day\", \"1 week\", \"1 month\"",
	)
	initialPartitions := flags.Int(
		"initial-partitions",
		config.Partitioning.InitialPartitions,
		"Number of initial archive partitions to generate or premake",
	)
	partmanSchema := flags.String(
		"partman-schema",
		config.Partitioning.PartmanSchema,
		"Schema where pg_partman is installed",
	)
	partmanMaintenance := flags.String(
		"partman-maintenance",
		string(config.Partitioning.PartmanMaintenance),
		"pg_partman maintenance mode: none, bgw, pg_cron",
	)
	retention := flags.String(
		"retention",
		config.Partitioning.Retention,
		"Optional pg_partman retention interval (e.g. \"90 days\")",
	)

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		return writeError(stderr, fmt.Errorf("unexpected positional arguments: %s", strings.Join(flags.Args(), " ")))
	}

	filenameSet := false
	retentionSet := false
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "filename":
			filenameSet = true
		case "retention":
			retentionSet = true
		}
	})

	if err := validateNonEmptyFlags(*outputFolder, *outputFilename, filenameSet, *entriesTable, *archiveTable, *partmanSchema); err != nil {
		return writeError(stderr, err)
	}
	if err := validatePartitionFlags(*partitionStrategy, *partitionInterval, *partmanMaintenance, *initialPartitions, *retention, retentionSet); err != nil {
		return writeError(stderr, err)
	}

	config.OutputFolder = *outputFolder
	config.EntriesTable = *entriesTable
	config.ArchiveTable = *archiveTable
	config.Partitioning.Strategy = migrations.PartitionStrategy(*partitionStrategy)
	config.Partitioning.Interval = migrations.PartitionInterval(*partitionInterval)
	config.Partitioning.InitialPartitions = *initialPartitions
	config.Partitioning.PartmanSchema = *partmanSchema
	config.Partitioning.PartmanMaintenance = migrations.PartmanMaintenance(*partmanMaintenance)
	config.Partitioning.Retention = *retention

	if filenameSet {
		config.OutputFilename = *outputFilename
	}

	if err := migrations.GeneratePostgres(&config); err != nil {
		return writeError(stderr, err)
	}

	if _, err := fmt.Fprintf(stdout, "Generated PostgreSQL migration: %s/%s\n", config.OutputFolder, config.OutputFilename); err != nil {
		return 1
	}
	return 0
}

func validateNonEmptyFlags(outputFolder, outputFilename string, filenameSet bool, entriesTable, archiveTable, partmanSchema string) error {
	if strings.TrimSpace(outputFolder) == "" {
		return errors.New("output folder cannot be empty")
	}
	if filenameSet && strings.TrimSpace(outputFilename) == "" {
		return errors.New("output filename cannot be empty")
	}
	if strings.TrimSpace(entriesTable) == "" {
		return errors.New("entries table cannot be empty")
	}
	if strings.TrimSpace(archiveTable) == "" {
		return errors.New("archive table cannot be empty")
	}
	if strings.TrimSpace(partmanSchema) == "" {
		return errors.New("partman schema cannot be empty")
	}
	return nil
}

func validatePartitionFlags(strategy, interval, maintenance string, initialPartitions int, retention string, retentionSet bool) error {
	if strategy == "" {
		return fmt.Errorf(
			"invalid partition strategy %q: expected %q, %q, or %q",
			strategy,
			migrations.PartitionStrategyNone,
			migrations.PartitionStrategyNative,
			migrations.PartitionStrategyPartman,
		)
	}
	if interval == "" {
		return fmt.Errorf(
			"invalid partition interval %q: expected %q, %q, or %q",
			interval,
			migrations.PartitionIntervalDay,
			migrations.PartitionIntervalWeek,
			migrations.PartitionIntervalMonth,
		)
	}
	if maintenance == "" {
		return fmt.Errorf(
			"invalid partman maintenance mode %q: expected %q, %q, or %q",
			maintenance,
			migrations.PartmanMaintenanceNone,
			migrations.PartmanMaintenanceBGW,
			migrations.PartmanMaintenancePgCron,
		)
	}
	if initialPartitions <= 0 {
		return fmt.Errorf("invalid initial partitions %d: must be greater than 0", initialPartitions)
	}
	if retentionSet && strings.TrimSpace(retention) == "" {
		return errors.New("retention cannot be empty when explicitly set")
	}
	return nil
}

func writeError(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintf(stderr, "Error generating migration: %v\n", err)
	return 1
}
