package events

//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4 ../../../../protos/ordering/events/order_placed.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4 ../../../../protos/ordering/events/order_confirmed.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4 ../../../../protos/ordering/events/order_canceled.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4 ../../../../protos/ordering/events/fulfillment_requested.proto
