package webui

import (
	"encoding/json"
	"fmt"
	"sync"

	"bytecode-example/internal/bytecode"
	"bytecode-example/internal/engine"
)

const (
	historyLimit    = 256
	clientQueueSize = 16
)

type programDTO struct {
	Name         string           `json:"name"`
	Trigger      string           `json:"trigger"`
	Instructions []instructionDTO `json:"instructions"`
}

type instructionDTO struct {
	Index   int    `json:"index"`
	Offset  int    `json:"offset"`
	Opcode  string `json:"opcode"`
	Operand *int32 `json:"operand,omitempty"`
}

type catalogDTO struct {
	Programs []programDTO         `json:"programs"`
	Issues   []string             `json:"issues"`
	Entities []engine.EntitySetup `json:"entities"`
}

type frameDTO struct {
	Sequence   uint64         `json:"sequence"`
	Tick       uint64         `json:"tick"`
	Width      int32          `json:"width"`
	Height     int32          `json:"height"`
	Status     string         `json:"status"`
	Phases     []string       `json:"phases"`
	Entities   []entityDTO    `json:"entities"`
	Dispatched []eventDTO     `json:"dispatched_events"`
	Batches    []batchDTO     `json:"batches"`
	Executions []executionDTO `json:"executions"`
}

type entityDTO struct {
	ID        engine.EntityID   `json:"id"`
	Name      string            `json:"name"`
	Kind      engine.EntityKind `json:"kind"`
	X         int32             `json:"x"`
	Y         int32             `json:"y"`
	Health    int32             `json:"health"`
	MaxHealth int32             `json:"max_health"`
	Wisdom    int32             `json:"wisdom"`
	Attack    int32             `json:"attack"`
	Alive     bool              `json:"alive"`
	Scripts   []string          `json:"scripts"`
}

type eventDTO struct {
	Kind   engine.EventKind `json:"kind"`
	Source engine.EntityID  `json:"source"`
	Target engine.EntityID  `json:"target"`
	Amount int32            `json:"amount"`
}

type effectDTO struct {
	Kind     string          `json:"kind"`
	EffectID int32           `json:"effect_id"`
	EntityID engine.EntityID `json:"entity_id,omitempty"`
}

type commandDTO struct {
	Kind     string          `json:"kind"`
	EntityID engine.EntityID `json:"entity_id,omitempty"`
	SourceID engine.EntityID `json:"source_id,omitempty"`
	TargetID engine.EntityID `json:"target_id,omitempty"`
	Value    int32           `json:"value,omitempty"`
	DX       int32           `json:"dx,omitempty"`
	DY       int32           `json:"dy,omitempty"`
	EffectID int32           `json:"effect_id,omitempty"`
}

type batchDTO struct {
	Phase    engine.Phase `json:"phase"`
	Commands []commandDTO `json:"commands"`
	Events   []eventDTO   `json:"queued_events"`
	Effects  []effectDTO  `json:"effects"`
}

type executionDTO struct {
	Program  string             `json:"program"`
	EntityID engine.EntityID    `json:"entity_id"`
	Cause    string             `json:"cause"`
	Trigger  string             `json:"trigger"`
	Event    *eventDTO          `json:"event,omitempty"`
	Steps    []executionStepDTO `json:"steps"`
	Commands []commandDTO       `json:"commands"`
	Success  bool               `json:"success"`
	Applied  bool               `json:"applied"`
	Disabled bool               `json:"disabled"`
	Error    string             `json:"error,omitempty"`
}

type executionStepDTO struct {
	Index       int          `json:"index"`
	Offset      int          `json:"offset"`
	Opcode      string       `json:"opcode"`
	Operand     *int32       `json:"operand,omitempty"`
	StackBefore []int32      `json:"stack_before"`
	StackAfter  []int32      `json:"stack_after"`
	Commands    []commandDTO `json:"commands"`
	Error       string       `json:"error,omitempty"`
}

type streamMessage struct {
	event string
	id    uint64
	data  []byte
}

// Renderer assembles engine and VM observations into retained browser frames.
// It is safe for HTTP handlers to use concurrently with the engine goroutine.
type Renderer struct {
	mu           sync.Mutex
	catalog      []byte
	control      []byte
	pending      frameDTO
	history      []streamMessage
	nextSequence uint64
	nextClient   uint64
	clients      map[uint64]chan streamMessage
}

// New creates a renderer and its immutable loaded-program catalog.
func New(programs []*bytecode.Program, issues []error, entityDefaults ...[]engine.EntitySetup) *Renderer {
	catalog := catalogDTO{Programs: make([]programDTO, 0, len(programs)), Issues: make([]string, 0), Entities: make([]engine.EntitySetup, 0)}
	if len(entityDefaults) > 0 {
		catalog.Entities = cloneEntitySetups(entityDefaults[0])
	}
	for _, program := range programs {
		if program == nil {
			continue
		}
		decoded, err := program.Disassemble()
		if err != nil {
			catalog.Issues = append(catalog.Issues, fmt.Sprintf("disassemble %q: %v", program.Name, err))
			continue
		}
		instructions := make([]instructionDTO, len(decoded))
		for index, instruction := range decoded {
			instructions[index] = instructionDTO{
				Index: instruction.Index, Offset: instruction.Offset,
				Opcode: instruction.Opcode, Operand: cloneInt32(instruction.Operand),
			}
		}
		catalog.Programs = append(catalog.Programs, programDTO{
			Name: program.Name, Trigger: triggerLabel(program.Trigger), Instructions: instructions,
		})
	}
	for _, issue := range issues {
		if issue != nil {
			catalog.Issues = append(catalog.Issues, issue.Error())
		}
	}
	catalogJSON, _ := json.Marshal(catalog)
	controlJSON, _ := json.Marshal(engine.MatchState{
		Status: engine.MatchIdle, Mode: engine.MatchContinuous, TickMS: 500,
	})
	return &Renderer{
		catalog: catalogJSON, control: controlJSON,
		pending: newFrameDTO(), clients: make(map[uint64]chan streamMessage),
	}
}

// ObserveMatchState publishes the authoritative controller state independently
// from tick frames, so pausing and resuming are immediately visible to all tabs.
func (renderer *Renderer) ObserveMatchState(state engine.MatchState) {
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	renderer.control = data
	renderer.broadcastLocked(streamMessage{event: "control", data: data})
}

// ObserveMatchReset drops every retained frame and tells connected tabs to
// clear presentation state before the next idle control update.
func (renderer *Renderer) ObserveMatchReset() {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	renderer.pending = newFrameDTO()
	renderer.history = nil
	renderer.broadcastLocked(streamMessage{event: "reset", data: []byte("{}")})
}

func (renderer *Renderer) broadcastLocked(message streamMessage) {
	for id, client := range renderer.clients {
		select {
		case client <- message:
		default:
			close(client)
			delete(renderer.clients, id)
		}
	}
}

// Observe implements engine.Observer.
func (renderer *Renderer) Observe(observation engine.Observation) {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	renderer.prepareTick(observation.Tick)

	switch observation.Kind {
	case engine.ObservationPhaseChanged:
		phase := string(observation.Phase)
		if len(renderer.pending.Phases) == 0 || renderer.pending.Phases[len(renderer.pending.Phases)-1] != phase {
			renderer.pending.Phases = append(renderer.pending.Phases, phase)
		}
	case engine.ObservationEventDispatched:
		if observation.Event != nil {
			renderer.pending.Dispatched = append(renderer.pending.Dispatched, eventToDTO(*observation.Event))
		}
	case engine.ObservationBatchCommitted:
		batch := batchDTO{
			Phase: observation.Phase, Commands: make([]commandDTO, 0),
			Events: make([]eventDTO, 0), Effects: make([]effectDTO, 0),
		}
		for _, command := range observation.Commands {
			batch.Commands = append(batch.Commands, commandToDTO(command))
		}
		for _, event := range observation.Events {
			batch.Events = append(batch.Events, eventToDTO(event))
		}
		for _, effect := range observation.Effects {
			batch.Effects = append(batch.Effects, effectToDTO(effect))
		}
		renderer.pending.Batches = append(renderer.pending.Batches, batch)
	case engine.ObservationEngineStopped:
		renderer.pending.Status = "completed"
	case engine.ObservationRenderCompleted:
		renderer.publishLocked()
	}
}

// ObserveExecution implements bytecode.RuntimeObserver.
func (renderer *Renderer) ObserveExecution(trace bytecode.ExecutionTrace) {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	renderer.pending.Executions = append(renderer.pending.Executions, executionToDTO(trace))
}

// Render implements engine.Renderer and captures the detached final snapshot.
func (renderer *Renderer) Render(tick uint64, snapshot engine.Snapshot) {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	renderer.prepareTick(tick)
	renderer.pending.Width = snapshot.Width()
	renderer.pending.Height = snapshot.Height()
	renderer.pending.Entities = renderer.pending.Entities[:0]
	for _, entity := range snapshot.Entities() {
		renderer.pending.Entities = append(renderer.pending.Entities, entityToDTO(entity))
	}
}

func (renderer *Renderer) prepareTick(tick uint64) {
	if renderer.pending.Status == "" {
		renderer.pending.Status = "running"
	}
	renderer.pending.Tick = tick
}

func (renderer *Renderer) publishLocked() {
	renderer.nextSequence++
	renderer.pending.Sequence = renderer.nextSequence
	data, err := json.Marshal(renderer.pending)
	if err != nil {
		return
	}
	message := streamMessage{event: "frame", id: renderer.nextSequence, data: data}
	renderer.history = append(renderer.history, message)
	if len(renderer.history) > historyLimit {
		renderer.history = append([]streamMessage(nil), renderer.history[len(renderer.history)-historyLimit:]...)
	}
	for id, client := range renderer.clients {
		select {
		case client <- message:
		default:
			close(client)
			delete(renderer.clients, id)
		}
	}
	renderer.pending = newFrameDTO()
}

func newFrameDTO() frameDTO {
	return frameDTO{
		Status: "running", Phases: make([]string, 0), Entities: make([]entityDTO, 0),
		Dispatched: make([]eventDTO, 0), Batches: make([]batchDTO, 0), Executions: make([]executionDTO, 0),
	}
}

func entityToDTO(entity engine.Entity) entityDTO {
	return entityDTO{
		ID: entity.ID, Name: entity.Name, Kind: entity.Kind, X: entity.Pos.X, Y: entity.Pos.Y,
		Health: entity.Stats.Health, MaxHealth: entity.Stats.MaxHealth,
		Wisdom: entity.Stats.Wisdom, Attack: entity.Stats.Attack, Alive: entity.Alive,
		Scripts: append([]string(nil), entity.Scripts...),
	}
}

func cloneEntitySetups(entities []engine.EntitySetup) []engine.EntitySetup {
	cloned := append([]engine.EntitySetup(nil), entities...)
	for index := range cloned {
		cloned[index].Scripts = append([]string(nil), cloned[index].Scripts...)
	}
	return cloned
}

func eventToDTO(event engine.Event) eventDTO {
	return eventDTO{Kind: event.Kind, Source: event.Source, Target: event.Target, Amount: event.Amount}
}

func effectToDTO(effect engine.Effect) effectDTO {
	kind := "unknown"
	switch effect.Kind {
	case engine.EffectSound:
		kind = "sound"
	case engine.EffectParticles:
		kind = "particles"
	}
	return effectDTO{Kind: kind, EffectID: effect.EffectID, EntityID: effect.EntityID}
}

func commandToDTO(command engine.Command) commandDTO {
	return commandDTO{
		Kind: commandName(command.Kind), EntityID: command.EntityID,
		SourceID: command.SourceID, TargetID: command.TargetID, Value: command.Value,
		DX: command.DX, DY: command.DY, EffectID: command.EffectID,
	}
}

func commandName(kind engine.CommandKind) string {
	switch kind {
	case engine.CommandSetHealth:
		return "set_health"
	case engine.CommandSetWisdom:
		return "set_wisdom"
	case engine.CommandSetAttack:
		return "set_attack"
	case engine.CommandMove:
		return "move"
	case engine.CommandDamage:
		return "damage"
	case engine.CommandPlaySound:
		return "play_sound"
	case engine.CommandSpawnParticles:
		return "spawn_particles"
	case engine.CommandHeal:
		return "heal"
	default:
		return fmt.Sprintf("unknown(%d)", kind)
	}
}

func executionToDTO(trace bytecode.ExecutionTrace) executionDTO {
	execution := executionDTO{
		Program: trace.Program, EntityID: trace.EntityID, Cause: trace.Cause, Trigger: triggerLabel(trace.Trigger),
		Success: trace.Success, Applied: trace.Applied, Disabled: trace.Disabled, Error: trace.Error,
		Steps: make([]executionStepDTO, 0), Commands: make([]commandDTO, 0),
	}
	if trace.Event != nil {
		event := eventToDTO(*trace.Event)
		execution.Event = &event
	}
	for _, command := range trace.Commands {
		execution.Commands = append(execution.Commands, commandToDTO(command))
	}
	for _, step := range trace.Steps {
		converted := executionStepDTO{
			Index: step.Index, Offset: step.Offset, Opcode: step.Opcode,
			Operand:     cloneInt32(step.Operand),
			StackBefore: append([]int32(nil), step.StackBefore...),
			StackAfter:  append([]int32(nil), step.StackAfter...), Error: step.Error,
			Commands: make([]commandDTO, 0),
		}
		for _, command := range step.EmittedCommands {
			converted.Commands = append(converted.Commands, commandToDTO(command))
		}
		execution.Steps = append(execution.Steps, converted)
	}
	return execution
}

func triggerLabel(trigger bytecode.Trigger) string {
	switch trigger.Kind {
	case bytecode.TriggerInterval:
		return fmt.Sprintf("interval every %d tick(s)", trigger.EveryTicks)
	case bytecode.TriggerEvent:
		return fmt.Sprintf("event: %s", trigger.Event)
	default:
		return string(trigger.Kind)
	}
}

func cloneInt32(value *int32) *int32 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
