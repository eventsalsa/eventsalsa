package queries

//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative get_order_overview.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative order_overview.proto
