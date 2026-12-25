package consumer

import (
	"testing"
	"time"

	"eventsalsa.dev/store"
)

func TestBuildBatchStats_Lag(t *testing.T) {
	entry := registrationForTest(t, &recordingProjection{name: "orders"})
	start := store.Cursor{TransactionID: 5, GlobalPosition: 2}

	tests := []struct {
		name     string
		last     store.Cursor
		head     store.Cursor
		wantHead store.Cursor
		wantLag  int64
	}{
		{
			name:     "caught up",
			last:     store.Cursor{TransactionID: 10, GlobalPosition: 7},
			head:     store.Cursor{TransactionID: 10, GlobalPosition: 7},
			wantHead: store.Cursor{TransactionID: 10, GlobalPosition: 7},
			wantLag:  0,
		},
		{
			name:     "head behind last preserves unclamped head and reports zero lag",
			last:     store.Cursor{TransactionID: 10, GlobalPosition: 7},
			head:     store.Cursor{TransactionID: 9, GlobalPosition: 12},
			wantHead: store.Cursor{TransactionID: 9, GlobalPosition: 12},
			wantLag:  0,
		},
		{
			name:     "same transaction higher position",
			last:     store.Cursor{TransactionID: 10, GlobalPosition: 4},
			head:     store.Cursor{TransactionID: 10, GlobalPosition: 9},
			wantHead: store.Cursor{TransactionID: 10, GlobalPosition: 9},
			wantLag:  5,
		},
		{
			name:     "higher transaction higher position",
			last:     store.Cursor{TransactionID: 10, GlobalPosition: 4},
			head:     store.Cursor{TransactionID: 12, GlobalPosition: 9},
			wantHead: store.Cursor{TransactionID: 12, GlobalPosition: 9},
			wantLag:  5,
		},
		{
			name:     "higher transaction lower position floors lag to one",
			last:     store.Cursor{TransactionID: 10, GlobalPosition: 12},
			head:     store.Cursor{TransactionID: 11, GlobalPosition: 7},
			wantHead: store.Cursor{TransactionID: 11, GlobalPosition: 7},
			wantLag:  1,
		},
		{
			name:     "higher transaction equal position floors lag to one",
			last:     store.Cursor{TransactionID: 10, GlobalPosition: 7},
			head:     store.Cursor{TransactionID: 11, GlobalPosition: 7},
			wantHead: store.Cursor{TransactionID: 11, GlobalPosition: 7},
			wantLag:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stats := buildBatchStats(entry, start, tc.last, tc.head, 2, 2, time.Millisecond, nil)
			if stats.HeadTransactionID != tc.wantHead.TransactionID || stats.HeadPosition != tc.wantHead.GlobalPosition {
				t.Fatalf("Head = (%d, %d), want (%d, %d)",
					stats.HeadTransactionID, stats.HeadPosition,
					tc.wantHead.TransactionID, tc.wantHead.GlobalPosition)
			}
			if stats.Lag != tc.wantLag {
				t.Fatalf("Lag = %d, want %d", stats.Lag, tc.wantLag)
			}
		})
	}
}
