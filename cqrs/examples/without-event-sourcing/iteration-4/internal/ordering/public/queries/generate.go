package queries

//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4 ../../../../protos/ordering/queries/order_summary.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4 ../../../../protos/ordering/queries/get_order_summary.proto
