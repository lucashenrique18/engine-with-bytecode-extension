package game

import (
	"fmt"

	"bytecode-example/internal/engine"
)

// Simulation implements deterministic free-for-all movement and combat.
type Simulation struct{}

func NewSimulation() *Simulation { return &Simulation{} }

func (simulation *Simulation) Update(ctx *engine.Context, _ uint64) error {
	turnOrder := ctx.Snapshot().Entities()
	for _, scheduled := range turnOrder {
		snapshot := ctx.Snapshot()
		actor, ok := snapshot.Entity(scheduled.ID)
		if !ok || !actor.Alive {
			continue
		}
		target, ok := nearestTarget(snapshot, actor)
		if !ok {
			continue
		}

		if manhattan(actor.Pos, target.Pos) == 1 {
			ctx.Logf("[Combat] %s attacks %s for %d", actor.Name, target.Name, actor.Stats.Attack)
			if err := ctx.Apply([]engine.Command{engine.Damage(actor.ID, target.ID, actor.Stats.Attack)}); err != nil {
				return fmt.Errorf("attack from entity %d: %w", actor.ID, err)
			}
			continue
		}

		if delta, canMove := nextMove(snapshot, actor, target); canMove {
			if err := ctx.Apply([]engine.Command{engine.Move(actor.ID, delta.X, delta.Y)}); err != nil {
				return fmt.Errorf("move entity %d: %w", actor.ID, err)
			}
		}
	}

	if winner, ok := soleSurvivor(ctx.Snapshot()); ok {
		ctx.Logf("[Game] %s wins", winner.Name)
		ctx.Stop()
	}
	return nil
}

func soleSurvivor(snapshot engine.Snapshot) (engine.Entity, bool) {
	var survivor engine.Entity
	found := false
	for _, entity := range snapshot.Entities() {
		if !entity.Alive {
			continue
		}
		if found {
			return engine.Entity{}, false
		}
		survivor = entity
		found = true
	}
	return survivor, found
}

func nearestTarget(snapshot engine.Snapshot, actor engine.Entity) (engine.Entity, bool) {
	var selected engine.Entity
	found := false
	selectedDistance := int32(0)
	for _, candidate := range snapshot.Entities() {
		if candidate.ID == actor.ID || !candidate.Alive {
			continue
		}
		distance := manhattan(actor.Pos, candidate.Pos)
		if !found || distance < selectedDistance || (distance == selectedDistance && candidate.ID < selected.ID) {
			selected = candidate
			selectedDistance = distance
			found = true
		}
	}
	return selected, found
}

func nextMove(snapshot engine.Snapshot, actor, target engine.Entity) (engine.Vec2, bool) {
	candidates := make([]engine.Vec2, 0, 2)
	if actor.Pos.X != target.Pos.X {
		candidates = append(candidates, engine.Vec2{X: sign(target.Pos.X - actor.Pos.X)})
	}
	if actor.Pos.Y != target.Pos.Y {
		candidates = append(candidates, engine.Vec2{Y: sign(target.Pos.Y - actor.Pos.Y)})
	}
	for _, delta := range candidates {
		next := engine.Vec2{X: actor.Pos.X + delta.X, Y: actor.Pos.Y + delta.Y}
		if snapshot.InBounds(next) && !snapshot.PositionOccupied(next, actor.ID) {
			return delta, true
		}
	}
	return engine.Vec2{}, false
}

func manhattan(a, b engine.Vec2) int32 {
	return abs(a.X-b.X) + abs(a.Y-b.Y)
}

func sign(value int32) int32 {
	if value < 0 {
		return -1
	}
	if value > 0 {
		return 1
	}
	return 0
}

func abs(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}
