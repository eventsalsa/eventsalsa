package commands

//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/ordering/commands/create_order.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/ordering/commands/add_order_item.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/ordering/commands/place_order.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/ordering/commands/confirm_order.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/ordering/commands/cancel_order.proto
//go:generate protoc -I ../../../../protos --go_out=../../../.. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 ../../../../protos/ordering/commands/request_fulfillment.proto
