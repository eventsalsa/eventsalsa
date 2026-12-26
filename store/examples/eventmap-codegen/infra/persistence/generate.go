// Package persistence contains generated event mapping code with schema upcasting
// for UserRegistered v1 -> v2.
package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/user/events -output . -package persistence -upcast UserRegistered.v1->v2
