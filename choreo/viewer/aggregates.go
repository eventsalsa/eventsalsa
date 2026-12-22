package viewer

// AggregateLookup maps bounded-context command and event names to their declared
// aggregate solely at HTML render time, leaving snapshots, traces, and diffs untouched.
// Map keys are formatted via AggregateKey(bc, name).
type AggregateLookup struct {
	Commands map[string]string `json:"commands,omitempty"`
	Events   map[string]string `json:"events,omitempty"`
}

// AggregateKey returns the canonical lookup key for a bounded-context command or event.
func AggregateKey(bc, name string) string {
	return bc + "|" + name
}

func (a *AggregateLookup) isEmpty() bool {
	return a == nil || (len(a.Commands) == 0 && len(a.Events) == 0)
}
