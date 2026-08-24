package engine

// EventKind is a script-visible game event.
type EventKind string

const (
	EventAttack EventKind = "attack"
	EventDeath  EventKind = "death"
)

// Event has a uniform payload so the VM can expose it with a small opcode set.
type Event struct {
	Kind   EventKind
	Source EntityID
	Target EntityID
	Amount int32
}

// EffectKind identifies an external side effect committed with a command batch.
type EffectKind uint8

const (
	EffectSound EffectKind = iota + 1
	EffectParticles
)

// Effect describes a committed sound or particle request.
type Effect struct {
	Kind     EffectKind
	EffectID int32
	EntityID EntityID
}
