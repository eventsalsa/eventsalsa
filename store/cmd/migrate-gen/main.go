// Command migrate-gen generates SQL migration files for event sourcing.
//
// Usage:
//
//	go run eventsalsa.dev/store/cmd/migrate-gen -output migrations -filename init.sql
//
// Run migrate-gen directly when creating a new migration file instead of
// anchoring timestamped migration generation in go:generate.
//
// The CLI validates partitioning enum flags against the documented values and
// rejects non-positive -partition-size and -initial-partitions values.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"eventsalsa.dev/store/migrations"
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
	eventsTable := flags.String("events-table", config.EventsTable, "Name of events table")
	streamHeadsTable := flags.String("stream-heads-table", config.StreamHeadsTable, "Name of stream heads table")
	partitionStrategy := flags.String(
		"partition-strategy",
		string(config.Partitioning.Strategy),
		"Partition strategy: none, native, partman",
	)
	partitionSize := flags.Int64(
		"partition-size",
		config.Partitioning.PartitionSize,
		"Number of global_position IDs per partition",
	)
	initialPartitions := flags.Int(
		"initial-partitions",
		config.Partitioning.InitialPartitions,
		"Number of initial partitions to generate or premake",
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
		return writeError(stderr, errors.New("output folder cannot be empty"))
	}
	if filenameSet && strings.TrimSpace(*outputFilename) == "" {
		return writeError(stderr, errors.New("output filename cannot be empty"))
	}
	if strings.TrimSpace(*eventsTable) == "" {
		return writeError(stderr, errors.New("events table cannot be empty"))
	}
	if strings.TrimSpace(*streamHeadsTable) == "" {
		return writeError(stderr, errors.New("stream heads table cannot be empty"))
	}
	if strings.TrimSpace(*partmanSchema) == "" {
		return writeError(stderr, errors.New("partman schema cannot be empty"))
	}

	if err := validatePartitionFlags(
		*partitionStrategy,
		*partmanMaintenance,
		*partitionSize,
		*initialPartitions,
	); err != nil {
		return writeError(stderr, err)
	}

	config.OutputFolder = *outputFolder
	config.EventsTable = *eventsTable
	config.StreamHeadsTable = *streamHeadsTable
	config.Partitioning.Strategy = migrations.PartitionStrategy(*partitionStrategy)
	config.Partitioning.PartitionSize = *partitionSize
	config.Partitioning.InitialPartitions = *initialPartitions
	config.Partitioning.PartmanSchema = *partmanSchema
	config.Partitioning.PartmanMaintenance = migrations.PartmanMaintenance(*partmanMaintenance)

	if filenameSet {
		config.OutputFilename = *outputFilename
	}

	if err := migrations.GeneratePostgres(&config); err != nil {
		return writeError(stderr, err)
	}

	if _, err := fmt.Fprintf(
		stdout,
		"Generated PostgreSQL migration: %s/%s\n",
		config.OutputFolder,
		config.OutputFilename,
	); err != nil {
		return 1
	}
	return 0
}

func validatePartitionFlags(strategy, maintenance string, partitionSize int64, initialPartitions int) error {
	if strategy == "" {
		return fmt.Errorf(
			"invalid partition strategy %q: expected %q, %q, or %q",
			strategy,
			migrations.PartitionStrategyNone,
			migrations.PartitionStrategyNative,
			migrations.PartitionStrategyPartman,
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
	if partitionSize <= 0 {
		return fmt.Errorf("invalid partition size %d: must be greater than 0", partitionSize)
	}
	if initialPartitions <= 0 {
		return fmt.Errorf("invalid initial partitions %d: must be greater than 0", initialPartitions)
	}
	return nil
}

func writeError(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintf(stderr, "Error generating migration: %v\n", err)
	return 1
}
