package engine

import (
	"context"
	"fmt"
	"log"
	"time"
)

const maxQueuedEvents = 256

// Ticker and Clock keep wall-clock time outside deterministic tick tests.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

type Clock interface {
	NewTicker(time.Duration) Ticker
}

type realClock struct{}

func (realClock) NewTicker(step time.Duration) Ticker {
	return realTicker{Ticker: time.NewTicker(step)}
}

type realTicker struct{ *time.Ticker }

func (ticker realTicker) C() <-chan time.Time { return ticker.Ticker.C }

// EffectSink receives effects only after their command batch commits.
type EffectSink interface {
	PlaySound(soundID int32)
	SpawnParticles(particleID int32, entityID EntityID)
}

// Renderer receives a detached snapshot after startup and every tick.
type Renderer interface {
	Render(tick uint64, snapshot Snapshot)
}

// Phase identifies the active part of a deterministic engine update.
type Phase string

const (
	PhaseStartup         Phase = "startup"
	PhasePreviousEvents  Phase = "previous_events"
	PhaseIntervalScripts Phase = "interval_scripts"
	PhaseSimulation      Phase = "simulation"
	PhaseRender          Phase = "render"
)

// ObservationKind identifies one piece of structured engine diagnostics.
type ObservationKind string

const (
	ObservationPhaseChanged    ObservationKind = "phase_changed"
	ObservationEventDispatched ObservationKind = "event_dispatched"
	ObservationBatchCommitted  ObservationKind = "batch_committed"
	ObservationEngineStopped   ObservationKind = "engine_stopped"
	ObservationRenderCompleted ObservationKind = "render_completed"
)

// Observation is a detached diagnostic record. Slice fields are copied before
// the observer is called, so an observer can retain them safely.
type Observation struct {
	Kind     ObservationKind
	Tick     uint64
	Phase    Phase
	Event    *Event
	Commands []Command
	Events   []Event
	Effects  []Effect
}

// Observer receives structured diagnostics without gaining access to mutable
// world state. Implementations should return quickly so observation remains
// transparent to the deterministic loop.
type Observer interface {
	Observe(Observation)
}

// System is ordinary game logic run once per tick.
type System interface {
	Update(ctx *Context, tick uint64) error
}

// Extension is an isolated integration point. Bytecode implements this
// contract without being imported by the engine package.
type Extension interface {
	OnStart(ctx *Context)
	OnTick(ctx *Context, tick uint64)
	OnEvent(ctx *Context, event Event)
}

// Config contains loop dependencies and output adapters.
type Config struct {
	Step     time.Duration
	Clock    Clock
	Effects  EffectSink
	Renderer Renderer
	Observer Observer
	Logger   *log.Logger
}

// Engine owns the game loop and coordinates systems, extensions, and events.
type Engine struct {
	world      *World
	step       time.Duration
	clock      Clock
	effects    EffectSink
	renderer   Renderer
	observer   Observer
	logger     *log.Logger
	systems    []System
	extensions []Extension
	nextEvents []Event
	tick       uint64
	phase      Phase
	started    bool
	stopped    bool
}

// New creates an engine around an initialized world.
func New(world *World, config Config) (*Engine, error) {
	if world == nil {
		return nil, fmt.Errorf("world is required")
	}
	if config.Step == 0 {
		config.Step = 500 * time.Millisecond
	}
	if config.Step < 0 {
		return nil, fmt.Errorf("tick step must be positive")
	}
	if config.Clock == nil {
		config.Clock = realClock{}
	}
	if config.Effects == nil {
		config.Effects = discardEffects{}
	}
	if config.Renderer == nil {
		config.Renderer = discardRenderer{}
	}
	if config.Observer == nil {
		config.Observer = discardObserver{}
	}
	if config.Logger == nil {
		config.Logger = log.Default()
	}
	return &Engine{
		world: world, step: config.Step, clock: config.Clock,
		effects: config.Effects, renderer: config.Renderer, observer: config.Observer, logger: config.Logger,
	}, nil
}

func (e *Engine) AddSystem(system System) {
	if system != nil {
		e.systems = append(e.systems, system)
	}
}

func (e *Engine) AddExtension(extension Extension) {
	if extension != nil {
		e.extensions = append(e.extensions, extension)
	}
}

// Start runs start extensions exactly once and renders tick zero.
func (e *Engine) Start() {
	if e.started {
		return
	}
	e.started = true
	ctx := &Context{engine: e}
	e.changePhase(PhaseStartup)
	for _, extension := range e.extensions {
		extension.OnStart(ctx)
	}
	e.changePhase(PhaseRender)
	e.renderer.Render(0, e.world.Snapshot())
	e.observe(Observation{Kind: ObservationRenderCompleted})
}

// Tick advances the deterministic simulation once without waiting for a clock.
func (e *Engine) Tick() error {
	if !e.started {
		e.Start()
	}
	if e.stopped {
		return nil
	}
	e.tick++
	ctx := &Context{engine: e}

	currentEvents := e.nextEvents
	e.nextEvents = nil
	e.changePhase(PhasePreviousEvents)
	for _, event := range currentEvents {
		eventCopy := event
		e.observe(Observation{Kind: ObservationEventDispatched, Event: &eventCopy})
		for _, extension := range e.extensions {
			extension.OnEvent(ctx, event)
		}
	}
	e.changePhase(PhaseIntervalScripts)
	for _, extension := range e.extensions {
		extension.OnTick(ctx, e.tick)
	}
	e.changePhase(PhaseSimulation)
	for _, system := range e.systems {
		if err := system.Update(ctx, e.tick); err != nil {
			return fmt.Errorf("tick %d: %w", e.tick, err)
		}
	}
	e.changePhase(PhaseRender)
	e.renderer.Render(e.tick, e.world.Snapshot())
	e.observe(Observation{Kind: ObservationRenderCompleted})
	return nil
}

// Run advances on a fixed clock until context cancellation or a system error.
func (e *Engine) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	e.Start()
	if e.stopped {
		return nil
	}
	ticker := e.clock.NewTicker(e.step)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C():
			if err := e.Tick(); err != nil {
				return err
			}
			if e.stopped {
				return nil
			}
		}
	}
}

// Snapshot exposes detached current state for composition and tests.
func (e *Engine) Snapshot() Snapshot { return e.world.Snapshot() }

// TickNumber returns the number of completed or active ticks.
func (e *Engine) TickNumber() uint64 { return e.tick }

// Stopped reports whether a system or extension has completed the simulation.
func (e *Engine) Stopped() bool { return e.stopped }

// Context is the capability passed to systems and extensions. It exposes
// snapshots and atomic commands, never mutable entity pointers.
type Context struct{ engine *Engine }

func (ctx *Context) Snapshot() Snapshot { return ctx.engine.world.Snapshot() }

// Stop completes the simulation after the active tick. Its final state is still
// rendered, and subsequent calls to Tick are no-ops.
func (ctx *Context) Stop() {
	if ctx.engine.stopped {
		return
	}
	ctx.engine.stopped = true
	ctx.engine.observe(Observation{Kind: ObservationEngineStopped})
}

// Apply validates and atomically commits a command batch. Events are deferred
// to the next tick and effects are published only after commit.
func (ctx *Context) Apply(commands []Command) error {
	budget := maxQueuedEvents - len(ctx.engine.nextEvents)
	result, err := ctx.engine.world.ApplyBatch(commands, budget)
	if err != nil {
		return err
	}
	ctx.engine.nextEvents = append(ctx.engine.nextEvents, result.Events...)
	ctx.engine.observe(Observation{
		Kind: ObservationBatchCommitted, Commands: commands,
		Events: result.Events, Effects: result.Effects,
	})
	for _, effect := range result.Effects {
		switch effect.Kind {
		case EffectSound:
			ctx.engine.effects.PlaySound(effect.EffectID)
		case EffectParticles:
			ctx.engine.effects.SpawnParticles(effect.EffectID, effect.EntityID)
		}
	}
	return nil
}

func (e *Engine) changePhase(phase Phase) {
	e.phase = phase
	e.observe(Observation{Kind: ObservationPhaseChanged})
}

func (e *Engine) observe(observation Observation) {
	observation.Tick = e.tick
	observation.Phase = e.phase
	if observation.Event != nil {
		copy := *observation.Event
		observation.Event = &copy
	}
	observation.Commands = append([]Command(nil), observation.Commands...)
	observation.Events = append([]Event(nil), observation.Events...)
	observation.Effects = append([]Effect(nil), observation.Effects...)
	e.observer.Observe(observation)
}

func (ctx *Context) Logf(format string, values ...any) {
	ctx.engine.logger.Printf(format, values...)
}

type discardEffects struct{}

func (discardEffects) PlaySound(int32)                {}
func (discardEffects) SpawnParticles(int32, EntityID) {}

type discardRenderer struct{}

func (discardRenderer) Render(uint64, Snapshot) {}

type discardObserver struct{}

func (discardObserver) Observe(Observation) {}
