package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	MinTickStep = 100 * time.Millisecond
	MaxTickStep = 10 * time.Second
)

type MatchStatus string

const (
	MatchIdle      MatchStatus = "idle"
	MatchRunning   MatchStatus = "running"
	MatchPaused    MatchStatus = "paused"
	MatchCompleted MatchStatus = "completed"
)

type MatchMode string

const (
	MatchStep       MatchMode = "step"
	MatchContinuous MatchMode = "continuous"
)

type MatchAction string

const (
	MatchStart  MatchAction = "start"
	MatchNext   MatchAction = "step"
	MatchPause  MatchAction = "pause"
	MatchResume MatchAction = "resume"
	MatchReset  MatchAction = "reset"
)

var (
	ErrInvalidMatchCommand = errors.New("invalid match command")
	ErrInvalidMatchState   = errors.New("command is not allowed in the current match state")
)

// MatchCommand is the serialized control input accepted by MatchController.
// Mode is required for start. TickMS is required only for continuous start.
type MatchCommand struct {
	Action   MatchAction   `json:"action"`
	Mode     MatchMode     `json:"mode,omitempty"`
	TickMS   int64         `json:"tick_ms,omitempty"`
	Entities []EntitySetup `json:"entities,omitempty"`
}

// EntitySetup is the editable initial state accepted with a start command.
// Health is also used as maximum health for the new match.
type EntitySetup struct {
	ID      EntityID   `json:"id"`
	Name    string     `json:"name"`
	Kind    EntityKind `json:"kind"`
	X       int32      `json:"x"`
	Y       int32      `json:"y"`
	Health  int32      `json:"health"`
	Wisdom  int32      `json:"wisdom"`
	Attack  int32      `json:"attack"`
	Scripts []string   `json:"scripts"`
}

// MatchState is the browser-facing, authoritative state of the game loop.
type MatchState struct {
	Status MatchStatus `json:"status"`
	Mode   MatchMode   `json:"mode"`
	TickMS int64       `json:"tick_ms,omitempty"`
}

// MatchObserver receives detached state changes. Implementations should return
// quickly because callbacks run on the serialized controller goroutine.
type MatchObserver interface {
	ObserveMatchState(MatchState)
}

// MatchResetObserver is optionally implemented by observers that retain
// per-match presentation state such as frame history.
type MatchResetObserver interface {
	ObserveMatchReset()
}

// MatchEngineFactory creates a completely fresh engine for the initial match
// and every reset, including its world, systems, and extensions.
type MatchEngineFactory func([]EntitySetup) (*Engine, error)

type matchRequest struct {
	ctx      context.Context
	command  MatchCommand
	response chan matchResponse
}

type matchResponse struct {
	state MatchState
	err   error
}

// MatchController is the concurrent boundary around Engine.Start and
// Engine.Tick. Every clock event and browser command is handled by one loop.
type MatchController struct {
	engine   *Engine
	factory  MatchEngineFactory
	observer MatchObserver
	requests chan matchRequest
	done     chan struct{}

	mu            sync.RWMutex
	state         MatchState
	defaultTickMS int64
}

func NewMatchController(factory MatchEngineFactory, defaultStep time.Duration, observer MatchObserver) (*MatchController, error) {
	if factory == nil {
		return nil, fmt.Errorf("engine factory is required")
	}
	if err := validateTickStep(defaultStep); err != nil {
		return nil, err
	}
	gameEngine, err := factory(nil)
	if err != nil {
		return nil, fmt.Errorf("create initial engine: %w", err)
	}
	if gameEngine == nil {
		return nil, fmt.Errorf("create initial engine: factory returned nil")
	}
	controller := &MatchController{
		engine: gameEngine, factory: factory, observer: observer,
		requests: make(chan matchRequest), done: make(chan struct{}),
		state:         MatchState{Status: MatchIdle, Mode: MatchContinuous, TickMS: defaultStep.Milliseconds()},
		defaultTickMS: defaultStep.Milliseconds(),
	}
	if observer != nil {
		observer.ObserveMatchState(controller.state)
	}
	return controller, nil
}

// State returns a detached copy of the latest authoritative control state.
func (controller *MatchController) State() MatchState {
	controller.mu.RLock()
	defer controller.mu.RUnlock()
	return controller.state
}

// Command submits one command and waits until it has been applied or rejected.
func (controller *MatchController) Command(ctx context.Context, command MatchCommand) (MatchState, error) {
	if ctx == nil {
		return controller.State(), fmt.Errorf("%w: context is required", ErrInvalidMatchCommand)
	}
	request := matchRequest{ctx: ctx, command: command, response: make(chan matchResponse)}
	select {
	case controller.requests <- request:
	case <-ctx.Done():
		return controller.State(), ctx.Err()
	case <-controller.done:
		return controller.State(), fmt.Errorf("match controller is stopped")
	}
	select {
	case response := <-request.response:
		return response.state, response.err
	case <-ctx.Done():
		return controller.State(), ctx.Err()
	case <-controller.done:
		return controller.State(), fmt.Errorf("match controller is stopped")
	}
}

// Run processes commands and continuous ticks until context cancellation or an
// engine error. Normal match completion leaves the loop available for reads and
// rejected commands so the dashboard can remain open.
func (controller *MatchController) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	defer close(controller.done)

	var ticker Ticker
	var ticks <-chan time.Time
	stopTicker := func() {
		if ticker != nil {
			ticker.Stop()
			ticker = nil
		}
		ticks = nil
	}
	startTicker := func(step time.Duration) {
		stopTicker()
		ticker = controller.engine.clock.NewTicker(step)
		ticks = ticker.C()
	}
	defer stopTicker()

	for {
		select {
		case <-ctx.Done():
			return nil
		case request := <-controller.requests:
			state, err := controller.apply(request.command, startTicker, stopTicker)
			select {
			case request.response <- matchResponse{state: state, err: err}:
			case <-request.ctx.Done():
			}
			if err != nil && !errors.Is(err, ErrInvalidMatchCommand) && !errors.Is(err, ErrInvalidMatchState) {
				return err
			}
		case <-ticks:
			if err := controller.engine.Tick(); err != nil {
				return err
			}
			if controller.engine.Stopped() {
				stopTicker()
				controller.updateState(func(state *MatchState) { state.Status = MatchCompleted })
			}
		}
	}
}

func (controller *MatchController) apply(command MatchCommand, startTicker func(time.Duration), stopTicker func()) (MatchState, error) {
	state := controller.State()
	if command.Action != MatchStart && len(command.Entities) > 0 {
		return state, fmt.Errorf("%w: entities are only accepted when starting a match", ErrInvalidMatchCommand)
	}
	switch command.Action {
	case MatchStart:
		if state.Status != MatchIdle {
			return state, invalidTransition(command.Action, state)
		}
		if command.Mode != MatchStep && command.Mode != MatchContinuous {
			return state, fmt.Errorf("%w: mode must be %q or %q", ErrInvalidMatchCommand, MatchStep, MatchContinuous)
		}
		step := time.Duration(0)
		if command.Mode == MatchContinuous {
			if command.TickMS < MinTickStep.Milliseconds() || command.TickMS > MaxTickStep.Milliseconds() {
				return state, fmt.Errorf("%w: tick_ms must be between %d and %d", ErrInvalidMatchCommand, MinTickStep.Milliseconds(), MaxTickStep.Milliseconds())
			}
			step = time.Duration(command.TickMS) * time.Millisecond
			if err := validateTickStep(step); err != nil {
				return state, fmt.Errorf("%w: %v", ErrInvalidMatchCommand, err)
			}
		} else if command.TickMS != 0 {
			return state, fmt.Errorf("%w: tick_ms is not accepted in step mode", ErrInvalidMatchCommand)
		}
		if len(command.Entities) > 0 {
			gameEngine, err := controller.factory(cloneEntitySetups(command.Entities))
			if err != nil {
				return state, fmt.Errorf("%w: entities: %v", ErrInvalidMatchCommand, err)
			}
			if gameEngine == nil {
				return state, fmt.Errorf("%w: entities: engine factory returned nil", ErrInvalidMatchCommand)
			}
			controller.engine = gameEngine
		}
		controller.engine.Start()
		status := MatchPaused
		if controller.engine.Stopped() {
			status = MatchCompleted
		} else if command.Mode == MatchContinuous {
			status = MatchRunning
			startTicker(step)
		}
		controller.updateState(func(state *MatchState) {
			state.Status = status
			state.Mode = command.Mode
			if command.Mode == MatchContinuous {
				state.TickMS = command.TickMS
			} else {
				state.TickMS = 0
			}
		})
		return controller.State(), nil

	case MatchNext:
		if state.Status != MatchPaused || state.Mode != MatchStep {
			return state, invalidTransition(command.Action, state)
		}
		if err := controller.engine.Tick(); err != nil {
			return state, err
		}
		if controller.engine.Stopped() {
			controller.updateState(func(state *MatchState) { state.Status = MatchCompleted })
		}
		return controller.State(), nil

	case MatchPause:
		if state.Status != MatchRunning || state.Mode != MatchContinuous {
			return state, invalidTransition(command.Action, state)
		}
		stopTicker()
		controller.updateState(func(state *MatchState) { state.Status = MatchPaused })
		return controller.State(), nil

	case MatchResume:
		if state.Status != MatchPaused || state.Mode != MatchContinuous {
			return state, invalidTransition(command.Action, state)
		}
		startTicker(time.Duration(state.TickMS) * time.Millisecond)
		controller.updateState(func(state *MatchState) { state.Status = MatchRunning })
		return controller.State(), nil

	case MatchReset:
		if state.Status != MatchCompleted {
			return state, invalidTransition(command.Action, state)
		}
		stopTicker()
		gameEngine, err := controller.factory(nil)
		if err != nil {
			return state, fmt.Errorf("reset match: %w", err)
		}
		if gameEngine == nil {
			return state, fmt.Errorf("reset match: engine factory returned nil")
		}
		controller.engine = gameEngine
		if observer, ok := controller.observer.(MatchResetObserver); ok {
			observer.ObserveMatchReset()
		}
		controller.updateState(func(state *MatchState) {
			state.Status = MatchIdle
			state.Mode = MatchContinuous
			state.TickMS = controller.defaultTickMS
		})
		return controller.State(), nil

	default:
		return state, fmt.Errorf("%w: unknown action %q", ErrInvalidMatchCommand, command.Action)
	}
}

func cloneEntitySetups(entities []EntitySetup) []EntitySetup {
	cloned := append([]EntitySetup(nil), entities...)
	for index := range cloned {
		cloned[index].Scripts = append([]string(nil), cloned[index].Scripts...)
	}
	return cloned
}

func (controller *MatchController) updateState(change func(*MatchState)) {
	controller.mu.Lock()
	change(&controller.state)
	state := controller.state
	controller.mu.Unlock()
	if controller.observer != nil {
		controller.observer.ObserveMatchState(state)
	}
}

func validateTickStep(step time.Duration) error {
	if step%time.Millisecond != 0 {
		return fmt.Errorf("tick step must use whole milliseconds")
	}
	if step < MinTickStep || step > MaxTickStep {
		return fmt.Errorf("tick step must be between %s and %s", MinTickStep, MaxTickStep)
	}
	return nil
}

func invalidTransition(action MatchAction, state MatchState) error {
	return fmt.Errorf("%w: action %q in status %q and mode %q", ErrInvalidMatchState, action, state.Status, state.Mode)
}
