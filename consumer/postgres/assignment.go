package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
)

// ErrHandlerAssignmentNotFound indicates that a handler assignment row does not exist.
var ErrHandlerAssignmentNotFound = errors.New("handler assignment not found")

// HandlerAssignment represents a row in the consumer_assignments table.
type HandlerAssignment struct {
	HandlerName string
	InstanceID  uuid.UUID
	Assigned    bool
}

// EnsureHandlersRegistered upserts handler names into the assignment table.
// New handlers get NULL instance_id. Existing assignments are not modified.
func EnsureHandlersRegistered(ctx context.Context, db DB, table string, handlerNames []string) error {
	table, err := validateTableName(table)
	if err != nil {
		return fmt.Errorf("ensure handlers registered: %w", err)
	}

	if len(handlerNames) == 0 {
		return nil
	}

	args := make([]any, 0, len(handlerNames))
	values := make([]string, 0, len(handlerNames))
	for index, handlerName := range handlerNames {
		args = append(args, handlerName)
		values = append(values, fmt.Sprintf("($%d, NULL, NOW(), NOW())", index+1))
	}

	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		INSERT INTO %s (handler_name, instance_id, created_at, updated_at)
		VALUES %s
		ON CONFLICT (handler_name) DO NOTHING
	`, table, strings.Join(values, ", "))

	if _, err := db.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("ensure handlers registered: %w", err)
	}

	return nil
}

// GetAssignments returns all handler assignments.
func GetAssignments(ctx context.Context, db DB, table string) ([]HandlerAssignment, error) {
	table, err := validateTableName(table)
	if err != nil {
		return nil, fmt.Errorf("get assignments: %w", err)
	}

	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		SELECT handler_name, instance_id
		FROM %s
		ORDER BY handler_name ASC
	`, table)

	rows, err := db.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("get assignments: %w", err)
	}
	defer rows.Close()

	assignments := make([]HandlerAssignment, 0)
	for rows.Next() {
		var assignment HandlerAssignment
		var instanceID *uuid.UUID

		if err := rows.Scan(&assignment.HandlerName, &instanceID); err != nil {
			return nil, fmt.Errorf("scan assignment: %w", err)
		}

		if instanceID != nil {
			assignment.InstanceID = *instanceID
			assignment.Assigned = true
		}

		assignments = append(assignments, assignment)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate assignments: %w", err)
	}

	return assignments, nil
}

// SetAssignments atomically updates instance_id for the given handler-to-instance mapping
// in deterministic handler_name order.
// This should be called within a transaction by the leader during rebalancing.
func SetAssignments(ctx context.Context, tx pgx.Tx, table string, assignments map[string]uuid.UUID) error {
	table, err := validateTableName(table)
	if err != nil {
		return fmt.Errorf("set assignments: %w", err)
	}

	if len(assignments) == 0 {
		return nil
	}

	handlerNames := make([]string, 0, len(assignments))
	for handlerName := range assignments {
		handlerNames = append(handlerNames, handlerName)
	}
	sort.Strings(handlerNames)

	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		UPDATE %s
		SET instance_id = $1, updated_at = NOW()
		WHERE handler_name = $2
	`, table)

	for _, handlerName := range handlerNames {
		instanceID := assignments[handlerName]
		cmdTag, err := tx.Exec(ctx, query, pgUUID(instanceID), handlerName)
		if err != nil {
			return fmt.Errorf("set assignment for handler %s: %w", handlerName, err)
		}
		if cmdTag.RowsAffected() == 0 {
			return fmt.Errorf("set assignment for handler %s: %w", handlerName, ErrHandlerAssignmentNotFound)
		}
	}

	return nil
}
