// Package iteration5 hosts top-level contract generation directives for Event-Sourced Iteration 5.
package iteration5

//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/commands/create_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/commands/add_order_item.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/commands/place_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/commands/confirm_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/commands/cancel_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/commands/request_fulfillment.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/events/order_placed.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/events/order_confirmed.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/events/order_canceled.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/events/fulfillment_requested.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/queries/order_summary.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/ordering/queries/get_order_summary.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/payments/commands/collect_payment.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/payments/events/payment_captured.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5 protos/payments/events/payment_declined.proto
