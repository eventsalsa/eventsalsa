// Package consumer provides horizontally scalable, PostgreSQL-native
// asynchronous event consumption for EventSalsa.
//
// It builds on eventsalsa.dev/store for event definitions, logging,
// and event store access while adding distributed coordination,
// handler assignment, checkpointing, and processing infrastructure.
package consumer
