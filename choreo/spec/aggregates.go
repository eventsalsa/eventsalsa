package spec

// AggregateOwnership returns command and event aggregate mappings keyed by
// "bc|Name" from all merged contexts in ws. Empty aggregate names are omitted.
func AggregateOwnership(ws *Workspace) (commands, events map[string]string) {
	if ws == nil || len(ws.Contexts) == 0 {
		return nil, nil
	}
	for bc, ctx := range ws.Contexts {
		if ctx == nil {
			continue
		}
		for _, cmd := range ctx.Commands {
			if cmd == nil || cmd.Name == "" || cmd.Aggregate.Name == "" {
				continue
			}
			if commands == nil {
				commands = make(map[string]string)
			}
			commands[bc+"|"+cmd.Name] = cmd.Aggregate.Name
		}
		for _, ev := range ctx.Events {
			if ev == nil || ev.Name == "" || ev.Aggregate.Name == "" {
				continue
			}
			if events == nil {
				events = make(map[string]string)
			}
			events[bc+"|"+ev.Name] = ev.Aggregate.Name
		}
	}
	return commands, events
}
