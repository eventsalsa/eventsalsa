// Package consumer provides horizontally scalable, PostgreSQL-native event
// consumption for EventSalsa.
// processing infrastructure for event-sourced systems.
//
// It builds on eventsalsa.dev/store for event definitions, logging,
// and event store access while adding distributed coordination,
// projection assignment, checkpointing, and processing infrastructure.
package consumer
