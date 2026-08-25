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
	commands, _, err := vm.ExecuteTracedForEntity(program, snapshot, 0, event)
	return commands, err
}

// ExecuteTraced interprets a program once and returns a detached instruction
// trace alongside the usual command batch.
func (vm *VM) ExecuteTraced(program *Program, snapshot engine.Snapshot, event *engine.Event) ([]engine.Command, ExecutionTrace, error) {
	return vm.ExecuteTracedForEntity(program, snapshot, 0, event)
}

// ExecuteTracedForEntity interprets a program with an owning entity available
// to the self opcode.
func (vm *VM) ExecuteTracedForEntity(program *Program, snapshot engine.Snapshot, owner engine.EntityID, event *engine.Event) ([]engine.Command, ExecutionTrace, error) {
	if program == nil {
		err := fmt.Errorf("program is required")
		return nil, ExecutionTrace{Error: err.Error()}, err
	}
	trace := ExecutionTrace{Program: program.Name, EntityID: owner, Trigger: program.Trigger}
	if event != nil {
		eventCopy := *event
		trace.Event = &eventCopy
	}
	commands, err := vm.executeCode(program.code, snapshot, owner, event, &trace)
	trace.Commands = append([]engine.Command(nil), trace.Commands...)
	if err != nil {
		trace.Error = err.Error()
		return nil, trace, err
	}
	trace.Success = true
	return commands, trace, nil
}

func (vm *VM) executeCode(code []byte, snapshot engine.Snapshot, owner engine.EntityID, event *engine.Event, trace *ExecutionTrace) ([]engine.Command, error) {
	vm.stackSize = 0
	commands := make([]engine.Command, 0)
	ip := 0
	steps := 0

	for ip < len(code) {
		if steps >= maxExecutionSteps {
			return nil, fmt.Errorf("execution step limit %d exceeded", maxExecutionSteps)
		}
		offset := ip
		opcode := Opcode(code[ip])
		ip++
		step := InstructionTrace{
			Index: steps, Offset: offset, Opcode: opcode.String(), StackBefore: vm.stackValues(),
		}
		commandStart := len(commands)
		halt, operand, err := vm.executeInstruction(opcode, &ip, steps, code, snapshot, owner, event, &commands)
		step.Operand = operand
		step.StackAfter = vm.stackValues()
		step.EmittedCommands = append([]engine.Command(nil), commands[commandStart:]...)
		if err != nil {
			step.Error = err.Error()
		}
		trace.Steps = append(trace.Steps, step)
		trace.Commands = append([]engine.Command(nil), commands...)
		steps++
		if err != nil {
			return nil, err
		}
		if halt {
			return commands, nil
		}
	}
	return nil, fmt.Errorf("program ended without halt")
}

func (vm *VM) executeInstruction(opcode Opcode, ip *int, step int, code []byte, snapshot engine.Snapshot, owner engine.EntityID, event *engine.Event, commands *[]engine.Command) (bool, *int32, error) {
	instructionErr := func(err error) (bool, *int32, error) {
		return false, nil, fmt.Errorf("instruction %d: %w", step, err)
	}
	switch opcode {
	case OpPushInt, OpPushEntity:
		if *ip+4 > len(code) {
			return false, nil, fmt.Errorf("instruction %d has a truncated int32 operand", step)
		}
		value := int32(binary.LittleEndian.Uint32(code[*ip : *ip+4]))
		*ip += 4
		operand := int32Pointer(value)
		if opcode == OpPushEntity && value <= 0 {
			return false, operand, fmt.Errorf("instruction %d has invalid entity ID %d", step, value)
		}
		if err := vm.push(value); err != nil {
			_, _, wrapped := instructionErr(err)
			return false, operand, wrapped
		}
		return false, operand, nil

	case OpSelf:
		if owner <= 0 {
			return false, nil, fmt.Errorf("instruction %d requires an entity context", step)
		}
		if _, ok := snapshot.Entity(owner); !ok {
			return false, nil, fmt.Errorf("instruction %d references missing owner entity %d", step, owner)
		}
		if err := vm.push(int32(owner)); err != nil {
			return instructionErr(err)
		}

	case OpEventSource, OpEventTarget, OpEventAmount:
		if event == nil {
			return false, nil, fmt.Errorf("instruction %d requires an event context", step)
		}
		value := event.Amount
		switch opcode {
		case OpEventSource:
			value = int32(event.Source)
		case OpEventTarget:
			value = int32(event.Target)
		}
		if err := vm.push(value); err != nil {
			return instructionErr(err)
		}

	case OpGetHealth, OpGetWisdom, OpGetAttack:
		rawID, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		entity, ok := snapshot.Entity(engine.EntityID(rawID))
		if !ok {
			return false, nil, fmt.Errorf("instruction %d references missing entity %d", step, rawID)
		}
		value := entity.Stats.Health
		switch opcode {
		case OpGetWisdom:
			value = entity.Stats.Wisdom
		case OpGetAttack:
			value = entity.Stats.Attack
		}
		if err := vm.push(value); err != nil {
			return instructionErr(err)
		}

	case OpAdd, OpSub:
		right, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		left, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		result := int64(left) + int64(right)
		if opcode == OpSub {
			result = int64(left) - int64(right)
		}
		if result < math.MinInt32 || result > math.MaxInt32 {
			return false, nil, fmt.Errorf("instruction %d arithmetic overflow", step)
		}
		if err := vm.push(int32(result)); err != nil {
			return instructionErr(err)
		}

	case OpSetHealth, OpSetWisdom, OpSetAttack, OpHeal:
		value, id, err := vm.popValueAndEntity()
		if err != nil {
			return instructionErr(err)
		}
		switch opcode {
		case OpSetHealth:
			*commands = append(*commands, engine.SetHealth(id, value))
		case OpSetWisdom:
			*commands = append(*commands, engine.SetWisdom(id, value))
		case OpSetAttack:
			*commands = append(*commands, engine.SetAttack(id, value))
		case OpHeal:
			*commands = append(*commands, engine.Heal(id, value))
		}

	case OpMove:
		dy, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		dx, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		rawID, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		*commands = append(*commands, engine.Move(engine.EntityID(rawID), dx, dy))

	case OpDamage:
		amount, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		rawTarget, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		rawSource, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		*commands = append(*commands, engine.Damage(engine.EntityID(rawSource), engine.EntityID(rawTarget), amount))

	case OpPlaySound:
		soundID, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		*commands = append(*commands, engine.PlaySound(soundID))

	case OpSpawnParticles:
		particleID, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		rawEntity, err := vm.pop()
		if err != nil {
			return instructionErr(err)
		}
		*commands = append(*commands, engine.SpawnParticles(engine.EntityID(rawEntity), particleID))

	case OpHalt:
		if vm.stackSize != 0 {
			return false, nil, fmt.Errorf("halt leaves %d value(s) on the stack", vm.stackSize)
		}
		return true, nil, nil

	default:
		return false, nil, fmt.Errorf("instruction %d has unknown opcode %d", step, opcode)
	}
	return false, nil, nil
}

func (vm *VM) stackValues() []int32 {
	return append([]int32(nil), vm.stack[:vm.stackSize]...)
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
