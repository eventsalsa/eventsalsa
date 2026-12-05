// Package witheventsourcing hosts contract generation directives for the traced
// event-sourced Ordering and Payments choreography example.
package witheventsourcing

//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/commands/create_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/commands/add_order_item.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/commands/place_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/commands/confirm_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/commands/cancel_order.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/commands/request_fulfillment.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/events/order_placed.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/events/order_confirmed.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/events/order_canceled.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/events/fulfillment_requested.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/queries/order_summary.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/ordering/queries/get_order_summary.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/payments/commands/collect_payment.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/payments/events/payment_captured.proto
//go:generate protoc -I protos --go_out=. --go_opt=module=eventsalsa.dev/choreo/examples/with-event-sourcing protos/payments/events/payment_declined.proto
