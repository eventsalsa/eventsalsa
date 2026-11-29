package postgres

import (
	"sort"

	"github.com/google/uuid"
)

// ComputeAssignments distributes projections evenly across instances.
// It sorts projections alphabetically and instances by UUID string before assigning in round-robin order.
func ComputeAssignments(handlerNames []string, instanceIDs []uuid.UUID) map[string]uuid.UUID {
	if len(handlerNames) == 0 || len(instanceIDs) == 0 {
		return map[string]uuid.UUID{}
	}

	sortedHandlers := append([]string(nil), handlerNames...)
	sort.Strings(sortedHandlers)

	sortedInstances := append([]uuid.UUID(nil), instanceIDs...)
	sort.Slice(sortedInstances, func(i, j int) bool {
		return sortedInstances[i].String() < sortedInstances[j].String()
	})

	assignments := make(map[string]uuid.UUID, len(sortedHandlers))
	for index, handlerName := range sortedHandlers {
		assignments[handlerName] = sortedInstances[index%len(sortedInstances)]
	}

	return assignments
}

// NeedsRebalance checks if the current assignments differ from the ideal balanced distribution.
func NeedsRebalance(current []HandlerAssignment, liveInstances []uuid.UUID) bool {
	if len(current) == 0 {
		return false
	}

	handlerNames := make([]string, 0, len(current))
	for _, assignment := range current {
		handlerNames = append(handlerNames, assignment.HandlerName)
	}

	ideal := ComputeAssignments(handlerNames, liveInstances)

	for _, assignment := range current {
		idealInstanceID, shouldBeAssigned := ideal[assignment.HandlerName]
		if assignment.Assigned != shouldBeAssigned {
			return true
		}
		if assignment.Assigned && assignment.InstanceID != idealInstanceID {
			return true
		}
	}

	return false
}
