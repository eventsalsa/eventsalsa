// Package codec contains generated event mapping code with a custom FieldCodec
// for UserRegistered.Email across versions.
package codec

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/user/events -output . -package codec -custom UserRegistered.Email
