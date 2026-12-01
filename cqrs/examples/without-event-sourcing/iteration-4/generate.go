package main

//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/commands/place_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/commands/confirm_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/commands/cancel_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/events/order_placed.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/events/order_confirmed.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/events/order_canceled.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/queries/order_summary.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative ordering/queries/get_order_summary.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative payments/commands/process_payment.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative payments/events/payment_captured.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative payments/events/payment_failed.proto
