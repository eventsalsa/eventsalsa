package events

//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/payments/events/payment_captured.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/payments/events/payment_declined.proto
