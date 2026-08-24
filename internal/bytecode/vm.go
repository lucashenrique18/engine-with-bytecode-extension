package bytecode

import (
	"encoding/binary"
	"fmt"
	"math"

	"bytecode-example/internal/engine"
)

// VM executes one program at a time. It owns no world pointers and emits only
// engine commands, which are later validated as one transaction.
type VM struct {
	stack     [stackCapacity]int32
	stackSize int
}

func NewVM() *VM { return &VM{} }

// Execute interprets one program against a detached world snapshot.
func (vm *VM) Execute(program *Program, snapshot engine.Snapshot, event *engine.Event) ([]engine.Command, error) {
	if program == nil {
		return nil, fmt.Errorf("program is required")
	}
	return vm.executeCode(program.code, snapshot, event)
}

func (vm *VM) executeCode(code []byte, snapshot engine.Snapshot, event *engine.Event) ([]engine.Command, error) {
	vm.stackSize = 0
	commands := make([]engine.Command, 0)
	ip := 0
	steps := 0

	for ip < len(code) {
		if steps >= maxExecutionSteps {
			return nil, fmt.Errorf("execution step limit %d exceeded", maxExecutionSteps)
		}
		opcode := Opcode(code[ip])
		ip++
		steps++

		switch opcode {
		case OpPushInt, OpPushEntity:
			if ip+4 > len(code) {
				return nil, fmt.Errorf("instruction %d has a truncated int32 operand", steps-1)
			}
			value := int32(binary.LittleEndian.Uint32(code[ip : ip+4]))
			ip += 4
			if opcode == OpPushEntity && value <= 0 {
				return nil, fmt.Errorf("instruction %d has invalid entity ID %d", steps-1, value)
			}
			if err := vm.push(value); err != nil {
				return nil, instructionError(steps, err)
			}

		case OpEventSource:
			if event == nil {
				return nil, fmt.Errorf("instruction %d requires an event context", steps-1)
			}
			if err := vm.push(int32(event.Source)); err != nil {
				return nil, instructionError(steps, err)
			}

		case OpEventTarget:
			if event == nil {
				return nil, fmt.Errorf("instruction %d requires an event context", steps-1)
			}
			if err := vm.push(int32(event.Target)); err != nil {
				return nil, instructionError(steps, err)
			}

		case OpEventAmount:
			if event == nil {
				return nil, fmt.Errorf("instruction %d requires an event context", steps-1)
			}
			if err := vm.push(event.Amount); err != nil {
				return nil, instructionError(steps, err)
			}

		case OpGetHealth, OpGetWisdom, OpGetAttack:
			rawID, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			entity, ok := snapshot.Entity(engine.EntityID(rawID))
			if !ok {
				return nil, fmt.Errorf("instruction %d references missing entity %d", steps-1, rawID)
			}
			value := entity.Stats.Health
			switch opcode {
			case OpGetWisdom:
				value = entity.Stats.Wisdom
			case OpGetAttack:
				value = entity.Stats.Attack
			}
			if err := vm.push(value); err != nil {
				return nil, instructionError(steps, err)
			}

		case OpAdd, OpSub:
			right, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			left, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			var result int64
			if opcode == OpAdd {
				result = int64(left) + int64(right)
			} else {
				result = int64(left) - int64(right)
			}
			if result < math.MinInt32 || result > math.MaxInt32 {
				return nil, fmt.Errorf("instruction %d arithmetic overflow", steps-1)
			}
			if err := vm.push(int32(result)); err != nil {
				return nil, instructionError(steps, err)
			}

		case OpSetHealth, OpSetWisdom, OpSetAttack, OpHeal:
			value, id, err := vm.popValueAndEntity()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			switch opcode {
			case OpSetHealth:
				commands = append(commands, engine.SetHealth(id, value))
			case OpSetWisdom:
				commands = append(commands, engine.SetWisdom(id, value))
			case OpSetAttack:
				commands = append(commands, engine.SetAttack(id, value))
			case OpHeal:
				commands = append(commands, engine.Heal(id, value))
			}

		case OpMove:
			dy, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			dx, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			rawID, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			commands = append(commands, engine.Move(engine.EntityID(rawID), dx, dy))

		case OpDamage:
			amount, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			rawTarget, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			rawSource, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			commands = append(commands, engine.Damage(
				engine.EntityID(rawSource), engine.EntityID(rawTarget), amount,
			))

		case OpPlaySound:
			soundID, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			commands = append(commands, engine.PlaySound(soundID))

		case OpSpawnParticles:
			particleID, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			rawEntity, err := vm.pop()
			if err != nil {
				return nil, instructionError(steps, err)
			}
			commands = append(commands, engine.SpawnParticles(engine.EntityID(rawEntity), particleID))

		case OpHalt:
			if vm.stackSize != 0 {
				return nil, fmt.Errorf("halt leaves %d value(s) on the stack", vm.stackSize)
			}
			return commands, nil

		default:
			return nil, fmt.Errorf("instruction %d has unknown opcode %d", steps-1, opcode)
		}
	}
	return nil, fmt.Errorf("program ended without halt")
}

func (vm *VM) push(value int32) error {
	if vm.stackSize >= len(vm.stack) {
		return fmt.Errorf("stack overflow (capacity %d)", len(vm.stack))
	}
	vm.stack[vm.stackSize] = value
	vm.stackSize++
	return nil
}

func (vm *VM) pop() (int32, error) {
	if vm.stackSize == 0 {
		return 0, fmt.Errorf("stack underflow")
	}
	vm.stackSize--
	return vm.stack[vm.stackSize], nil
}

func (vm *VM) popValueAndEntity() (int32, engine.EntityID, error) {
	value, err := vm.pop()
	if err != nil {
		return 0, 0, err
	}
	rawID, err := vm.pop()
	if err != nil {
		return 0, 0, err
	}
	return value, engine.EntityID(rawID), nil
}

func instructionError(step int, err error) error {
	return fmt.Errorf("instruction %d: %w", step-1, err)
}
