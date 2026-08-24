package engine

import "fmt"

// CommandKind identifies a validated mutation or external effect.
type CommandKind uint8

const (
	CommandSetHealth CommandKind = iota + 1
	CommandSetWisdom
	CommandSetAttack
	CommandMove
	CommandDamage
	CommandPlaySound
	CommandSpawnParticles
	CommandHeal
)

// Command is the only mutation format accepted from systems and extensions.
type Command struct {
	Kind     CommandKind
	EntityID EntityID
	SourceID EntityID
	TargetID EntityID
	Value    int32
	DX       int32
	DY       int32
	EffectID int32
}

func SetHealth(id EntityID, value int32) Command {
	return Command{Kind: CommandSetHealth, EntityID: id, Value: value}
}

func SetWisdom(id EntityID, value int32) Command {
	return Command{Kind: CommandSetWisdom, EntityID: id, Value: value}
}

func SetAttack(id EntityID, value int32) Command {
	return Command{Kind: CommandSetAttack, EntityID: id, Value: value}
}

func Move(id EntityID, dx, dy int32) Command {
	return Command{Kind: CommandMove, EntityID: id, DX: dx, DY: dy}
}

func Damage(source, target EntityID, amount int32) Command {
	return Command{Kind: CommandDamage, SourceID: source, TargetID: target, Value: amount}
}

func PlaySound(soundID int32) Command {
	return Command{Kind: CommandPlaySound, EffectID: soundID}
}

func SpawnParticles(entityID EntityID, particleID int32) Command {
	return Command{Kind: CommandSpawnParticles, EntityID: entityID, EffectID: particleID}
}

// Heal restores up to amount health without reviving a dead entity.
func Heal(id EntityID, amount int32) Command {
	return Command{Kind: CommandHeal, EntityID: id, Value: amount}
}

// BatchResult contains values that must only be published after a successful
// atomic batch commit.
type BatchResult struct {
	Events  []Event
	Effects []Effect
}

// ApplyBatch validates commands against a cloned world and commits only when
// every command is valid. eventBudget prevents an extension from growing the
// next-tick event queue without bound.
func (w *World) ApplyBatch(commands []Command, eventBudget int) (BatchResult, error) {
	if eventBudget < 0 {
		return BatchResult{}, fmt.Errorf("event budget cannot be negative")
	}
	working := w.clone()
	result := BatchResult{}

	for index, command := range commands {
		if err := working.applyCommand(command, &result); err != nil {
			return BatchResult{}, fmt.Errorf("command %d: %w", index, err)
		}
		if len(result.Events) > eventBudget {
			return BatchResult{}, fmt.Errorf("event budget exceeded: limit is %d", eventBudget)
		}
	}

	w.entities = working.entities
	return result, nil
}

func (w *World) applyCommand(command Command, result *BatchResult) error {
	switch command.Kind {
	case CommandSetHealth:
		entity, err := w.requireEntity(command.EntityID)
		if err != nil {
			return err
		}
		if command.Value < 0 || command.Value > entity.Stats.MaxHealth {
			return fmt.Errorf("health for entity %d must be between 0 and %d", entity.ID, entity.Stats.MaxHealth)
		}
		if !entity.Alive && command.Value > 0 {
			return fmt.Errorf("set health cannot revive dead entity %d", entity.ID)
		}
		wasAlive := entity.Alive
		entity.Stats.Health = command.Value
		entity.Alive = command.Value > 0
		if wasAlive && !entity.Alive {
			result.Events = append(result.Events, Event{Kind: EventDeath, Target: entity.ID})
		}
		return nil

	case CommandSetWisdom:
		entity, err := w.requireEntity(command.EntityID)
		if err != nil {
			return err
		}
		if command.Value < 0 || command.Value > 100 {
			return fmt.Errorf("wisdom for entity %d must be between 0 and 100", entity.ID)
		}
		entity.Stats.Wisdom = command.Value
		return nil

	case CommandSetAttack:
		entity, err := w.requireEntity(command.EntityID)
		if err != nil {
			return err
		}
		if command.Value < 0 {
			return fmt.Errorf("attack for entity %d cannot be negative", entity.ID)
		}
		entity.Stats.Attack = command.Value
		return nil

	case CommandMove:
		entity, err := w.requireEntity(command.EntityID)
		if err != nil {
			return err
		}
		if !entity.Alive {
			return fmt.Errorf("dead entity %d cannot move", entity.ID)
		}
		if abs32(command.DX)+abs32(command.DY) != 1 {
			return fmt.Errorf("move for entity %d must be exactly one orthogonal cell", entity.ID)
		}
		next := Vec2{X: entity.Pos.X + command.DX, Y: entity.Pos.Y + command.DY}
		if !w.inBounds(next) {
			return fmt.Errorf("move for entity %d leaves the world", entity.ID)
		}
		if w.positionOccupied(next, entity.ID) {
			return fmt.Errorf("move for entity %d targets occupied position (%d,%d)", entity.ID, next.X, next.Y)
		}
		entity.Pos = next
		return nil

	case CommandDamage:
		if command.Value < 0 {
			return fmt.Errorf("damage cannot be negative")
		}
		if command.SourceID != 0 {
			if _, err := w.requireEntity(command.SourceID); err != nil {
				return fmt.Errorf("damage source: %w", err)
			}
		}
		target, err := w.requireEntity(command.TargetID)
		if err != nil {
			return fmt.Errorf("damage target: %w", err)
		}
		if !target.Alive {
			return fmt.Errorf("cannot damage dead entity %d", target.ID)
		}
		applied := min(command.Value, target.Stats.Health)
		target.Stats.Health -= applied
		result.Events = append(result.Events, Event{
			Kind: EventAttack, Source: command.SourceID, Target: command.TargetID, Amount: applied,
		})
		if target.Stats.Health == 0 {
			target.Alive = false
			result.Events = append(result.Events, Event{
				Kind: EventDeath, Source: command.SourceID, Target: command.TargetID, Amount: applied,
			})
		}
		return nil

	case CommandPlaySound:
		if command.EffectID < 0 {
			return fmt.Errorf("sound ID cannot be negative")
		}
		result.Effects = append(result.Effects, Effect{Kind: EffectSound, EffectID: command.EffectID})
		return nil

	case CommandSpawnParticles:
		if command.EffectID < 0 {
			return fmt.Errorf("particle ID cannot be negative")
		}
		if _, err := w.requireEntity(command.EntityID); err != nil {
			return err
		}
		result.Effects = append(result.Effects, Effect{
			Kind: EffectParticles, EffectID: command.EffectID, EntityID: command.EntityID,
		})
		return nil

	case CommandHeal:
		if command.Value < 0 {
			return fmt.Errorf("heal amount cannot be negative")
		}
		entity, err := w.requireEntity(command.EntityID)
		if err != nil {
			return err
		}
		if !entity.Alive {
			return nil
		}
		missing := entity.Stats.MaxHealth - entity.Stats.Health
		if command.Value >= missing {
			entity.Stats.Health = entity.Stats.MaxHealth
		} else {
			entity.Stats.Health += command.Value
		}
		return nil

	default:
		return fmt.Errorf("unknown command kind %d", command.Kind)
	}
}

func (w *World) requireEntity(id EntityID) (*Entity, error) {
	entity, ok := w.entities[id]
	if !ok {
		return nil, fmt.Errorf("entity %d does not exist", id)
	}
	return entity, nil
}

func abs32(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}
