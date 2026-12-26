package commands

//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative place_order.proto
//go:generate protoc -I . --go_out=. --go_opt=paths=source_relative confirm_order.proto
