package policies

import "context"

// CommandDispatcher dispatches Payments domain commands through the module's bus.
type CommandDispatcher interface {
	Dispatch(ctx context.Context, cmd any) error
}
