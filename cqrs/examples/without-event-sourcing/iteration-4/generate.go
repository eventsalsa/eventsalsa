package main

//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative commands/place_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative commands/cancel_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative events/order_placed.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative events/order_canceled.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative queries/get_order_summary.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative queries/order_summary.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative internal/upstream/payments/payment_failed.proto
