package main

//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/commands/place_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/commands/add_order_item.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/commands/confirm_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/commands/request_fulfillment.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/events/order_placed.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/events/order_confirmed.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/events/order_fulfillment_requested.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/queries/get_order_overview.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/queries/order_overview.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative payments/commands/capture_payment.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative payments/events/payment_captured.proto
