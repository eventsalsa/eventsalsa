package commands

//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/payments/commands/collect_payment.proto
