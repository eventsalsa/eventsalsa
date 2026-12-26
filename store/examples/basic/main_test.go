package main

import "testing"

func TestShortID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "shorter_than_prefix", in: "u-1", want: "u-1"},
		{name: "exact_prefix_length", in: "12345678", want: "12345678"},
		{name: "longer_than_prefix", in: "12345678-abcd", want: "12345678"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shortID(tt.in); got != tt.want {
				t.Fatalf("shortID(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestDatabaseURL(t *testing.T) {
	t.Parallel()

	gotDefault := databaseURL(func(string) string { return "" })
	if gotDefault != defaultDatabaseURL {
		t.Fatalf("databaseURL empty = %q, want %q", gotDefault, defaultDatabaseURL)
	}

	const custom = "postgres://example:secret@db:5432/app?sslmode=disable"
	gotCustom := databaseURL(func(key string) string {
		if key == "DATABASE_URL" {
			return custom
		}
		return ""
	})
	if gotCustom != custom {
		t.Fatalf("databaseURL env = %q, want %q", gotCustom, custom)
	}
}
