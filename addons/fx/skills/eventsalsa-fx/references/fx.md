# Uber `fx` Composition Root & Worker Supervision Reference

Verified patterns for `go.uber.org/fx` (v1.22+, using `fx.Self()` and `fx.ExitCode`). Keep all per-BC `fx` modules purely declarative; centralize goroutine supervision in one `Supervisor`.

## 1. `Worker` Descriptor & Fail-Fast `Supervisor`

```go
package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const defaultDrainTimeout = 10 * time.Second

// Worker describes a long-lived background loop collected via fx group:"workers".
type Worker struct {
	Name  string
	Run   func(ctx context.Context) error
	Ready func(ctx context.Context) error // optional; called by WaitReady
	Drain func(ctx context.Context) error // optional; called before canceling Run's ctx (e.g. router.Close)
}

// Supervisor runs all registered workers together, drains before canceling Run's
// context on graceful shutdown, and cancels siblings on any fatal mid-run error.
type Supervisor struct {
	workers      []Worker
	drainTimeout time.Duration
}

func NewSupervisor(workers []Worker) (*Supervisor, error) {
	for i, w := range workers {
		if w.Name == "" || w.Run == nil {
			return nil, fmt.Errorf("supervisor: worker %d requires non-empty Name and Run", i)
		}
	}
	return &Supervisor{workers: workers, drainTimeout: defaultDrainTimeout}, nil
}

func (s *Supervisor) WaitReady(ctx context.Context) error {
	for _, w := range s.workers {
		if w.Ready == nil {
			continue
		}
		if err := w.Ready(ctx); err != nil {
			return fmt.Errorf("%s ready: %w", w.Name, err)
		}
	}
	return nil
}

func (s *Supervisor) Run(ctx context.Context) error {
	if len(s.workers) == 0 {
		return nil
	}

	// Detach runCtx so Drain hooks (e.g. router.Close) complete before Run's ctx cancels.
	runCtx, cancelRun := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRun()

	var (
		wg         sync.WaitGroup
		cancelOnce sync.Once
		errCh      = make(chan error, len(s.workers))
	)
	cancelAll := func() { cancelOnce.Do(cancelRun) }

	for _, w := range s.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("%s: %w", w.Name, err)
				cancelAll()
			}
		}()
	}

	allDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(allDone)
	}()

	var drainErr error
	select {
	case <-ctx.Done():
		drainCtx, cancelDrain := context.WithTimeout(context.WithoutCancel(ctx), s.drainTimeout)
		for _, w := range s.workers {
			if w.Drain != nil {
				if err := w.Drain(drainCtx); err != nil {
					drainErr = errors.Join(drainErr, fmt.Errorf("%s drain: %w", w.Name, err))
				}
			}
		}
		cancelDrain()
		cancelAll()
		<-allDone
	case <-allDone:
	}

	close(errCh)
	combined := drainErr
	for err := range errCh {
		combined = errors.Join(combined, err)
	}
	return combined
}
```

## 2. Pure `bootstrap/fx/` Wiring (`group:"workers"` & Passive Resource Hooks)

Register passive resource teardown (`OnStop` only) on shared pools and broker connections, and contribute each daemon or router into `group:"workers"` without starting goroutines inside per-BC modules:

```go
package bootstrapfx

import (
	"context"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	"eventsalsa.dev/consumer"
)

func providePool(lc fx.Lifecycle, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		return nil, err
	}
	// Passive teardown only: close pool after workers have exited.
	// Use the same OnStop-only pattern for the shared broker connection.
	lc.Append(fx.Hook{
		OnStop: func(context.Context) error {
			pool.Close()
			return nil
		},
	})
	return pool, nil
}

func daemonWorker(d *consumer.Daemon) Worker {
	return Worker{
		Name:  "ordering-daemon",
		Run:   d.Start,
		Ready: d.WaitReady,
	}
}

func routerWorker(name string, r *message.Router) Worker {
	return Worker{
		Name: name,
		Run:  r.Run,
		Ready: func(ctx context.Context) error {
			select {
			case <-r.Running():
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		Drain: func(context.Context) error { return r.Close() },
	}
}

var WorkersModule = fx.Module("workers",
	fx.Provide(
		fx.Annotate(daemonWorker, fx.ResultTags(`group:"workers"`)),
		fx.Annotate(
			func(r *message.Router) Worker { return routerWorker("consumer-router", r) },
			fx.ResultTags(`group:"workers"`),
		),
		fx.Annotate(NewSupervisor, fx.ParamTags(`group:"workers"`)),
	),
)
```

## 3. Entrypoint Supervision

### Recommended Default: `cmd/`-Driven Supervisor

`fx` wires dependencies and owns passive resource close; `cmd/` owns signals, runs `Supervisor.Run`, and guarantees `app.Stop` runs only after every worker exits:

```go
func run(cfg config.Config) (runErr error) {
	var sup *Supervisor
	app := fx.New(
		bootstrapfx.Module(cfg),
		fx.Populate(&sup),
	)

	startCtx, cancelStart := context.WithTimeout(context.Background(), cfg.StartupTimeout)
	defer cancelStart()
	if err := app.Start(startCtx); err != nil {
		return err
	}
	defer func() {
		stopCtx, cancelStop := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancelStop()
		if err := app.Stop(stopCtx); err != nil {
			runErr = errors.Join(runErr, err)
		}
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return sup.Run(sigCtx)
}
```

### Alternative: Centralized `fx.Lifecycle` + `fx.Shutdowner` (`fx.App.Run()`)

When a service relies on `fx.New(...).Run()`, register **one** centralized supervisor hook that observes post-startup crashes and triggers `fx.Shutdowner.Shutdown(fx.ExitCode(1))` while stopping before earlier-registered pool/broker `OnStop` hooks (LIFO):

```go
func registerSupervisor(lc fx.Lifecycle, sd fx.Shutdowner, sup *Supervisor) {
	var (
		cancelRun context.CancelFunc
		stopped   chan struct{}
		runErr    error
	)

	lc.Append(fx.Hook{
		OnStart: func(startCtx context.Context) error {
			var runCtx context.Context
			runCtx, cancelRun = context.WithCancel(context.Background())
			stopped = make(chan struct{})
			go func() {
				defer close(stopped)
				runErr = sup.Run(runCtx)
			}()

			readyCh := make(chan error, 1)
			go func() {
				readyCh <- sup.WaitReady(startCtx)
			}()

			select {
			case <-stopped:
				if runErr != nil {
					return runErr
				}
				return errors.New("supervisor exited during startup")
			case err := <-readyCh:
				if err != nil {
					cancelRun()
					<-stopped
					return err
				}
			}

			go func() {
				<-stopped
				if runErr != nil && !errors.Is(runErr, context.Canceled) {
					_ = sd.Shutdown(fx.ExitCode(1))
				}
			}()
			return nil
		},
		OnStop: func(stopCtx context.Context) error {
			if cancelRun == nil {
				return nil
			}
			cancelRun()
			select {
			case <-stopped:
				return runErr
			case <-stopCtx.Done():
				return stopCtx.Err()
			}
		},
	})
}
```

## 4. Decoratable Store Binding & Inner Command Middleware Group

Expose both concrete `*storepostgres.Store` (needed by `consumer.New`) and `store.EventStore` (decorated by integration tests via `fx.Decorate`), and collect optional inner command middlewares via `group:"command_middlewares"`:

```go
var StoreAndBusModule = fx.Module("store-and-bus",
	fx.Provide(
		fx.Annotate(
			newRawEventStore, // returns *storepostgres.Store
			fx.As(fx.Self()),
			fx.As(new(store.EventStore)),
		),
		fx.Annotate(
			newCommandBus, // accepts inner []command.Middleware slotted between DisallowNested and ErrorClassifier/Retry
			fx.ParamTags(``, ``, `group:"command_middlewares"`),
		),
	),
)
```

In integration tests, wrap runtime seams without modifying production constructors:

```go
fx.Decorate(func(raw store.EventStore) store.EventStore {
	return trace.WrapEventStore(rec, "ordering", raw)
})
fx.Supply(fx.Annotate(
	cmdTraceMW,
	fx.As(new(command.Middleware)),
	fx.ResultTags(`group:"command_middlewares"`),
))
```
