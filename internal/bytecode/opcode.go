package bytecode

import (
	"encoding/binary"
	"fmt"
	"strings"

	"bytecode-example/internal/engine"
)

const (
	maxProgramInstructions = 1024
	maxExecutionSteps      = 1024
	stackCapacity          = 128
)

// Opcode is one instruction understood by the VM.
type Opcode byte

const (
	OpPushInt Opcode = iota + 1
	OpPushEntity
	OpEventSource
	OpEventTarget
	OpEventAmount
	OpGetHealth
	OpGetWisdom
	OpGetAttack
	OpAdd
	OpSub
	OpSetHealth
	OpSetWisdom
	OpSetAttack
	OpMove
	OpDamage
	OpPlaySound
	OpSpawnParticles
	OpHalt
	OpHeal
	OpSelf
)

// TriggerKind identifies when a program should run.
type TriggerKind string

const (
	TriggerStart    TriggerKind = "start"
	TriggerInterval TriggerKind = "interval"
	TriggerEvent    TriggerKind = "event"
)

// Trigger is a validated script schedule.
type Trigger struct {
	Kind       TriggerKind
	EveryTicks uint64
	Event      engine.EventKind
}

func StartTrigger() Trigger { return Trigger{Kind: TriggerStart} }

func IntervalTrigger(everyTicks uint64) Trigger {
	return Trigger{Kind: TriggerInterval, EveryTicks: everyTicks}
}

func EventTrigger(event engine.EventKind) Trigger {
	return Trigger{Kind: TriggerEvent, Event: event}
}

// Instruction is the typed Go assembler representation.
type Instruction struct {
	opcode     Opcode
	operand    int32
	hasOperand bool
}

func PushInt(value int32) Instruction { return operandInstruction(OpPushInt, value) }
func PushEntity(id engine.EntityID) Instruction {
	return operandInstruction(OpPushEntity, int32(id))
}
func EventSource() Instruction    { return simpleInstruction(OpEventSource) }
func EventTarget() Instruction    { return simpleInstruction(OpEventTarget) }
func EventAmount() Instruction    { return simpleInstruction(OpEventAmount) }
func Self() Instruction           { return simpleInstruction(OpSelf) }
func GetHealth() Instruction      { return simpleInstruction(OpGetHealth) }
func GetWisdom() Instruction      { return simpleInstruction(OpGetWisdom) }
func GetAttack() Instruction      { return simpleInstruction(OpGetAttack) }
func Add() Instruction            { return simpleInstruction(OpAdd) }
func Sub() Instruction            { return simpleInstruction(OpSub) }
func SetHealth() Instruction      { return simpleInstruction(OpSetHealth) }
func SetWisdom() Instruction      { return simpleInstruction(OpSetWisdom) }
func SetAttack() Instruction      { return simpleInstruction(OpSetAttack) }
func Move() Instruction           { return simpleInstruction(OpMove) }
func Damage() Instruction         { return simpleInstruction(OpDamage) }
func PlaySound() Instruction      { return simpleInstruction(OpPlaySound) }
func SpawnParticles() Instruction { return simpleInstruction(OpSpawnParticles) }
func Halt() Instruction           { return simpleInstruction(OpHalt) }
func Heal() Instruction           { return simpleInstruction(OpHeal) }

func operandInstruction(opcode Opcode, operand int32) Instruction {
	return Instruction{opcode: opcode, operand: operand, hasOperand: true}
}

func simpleInstruction(opcode Opcode) Instruction { return Instruction{opcode: opcode} }

// Program is compiled, validated bytecode plus its scheduling metadata.
type Program struct {
	Name    string
	Trigger Trigger
	code    []byte
}

// Bytecode returns a detached copy for inspection and teaching examples.
func (program *Program) Bytecode() []byte {
	return append([]byte(nil), program.code...)
}

// NewProgram assembles typed instructions into the same bytecode produced from
// JSON. Halt is appended when omitted.
func NewProgram(name string, trigger Trigger, instructions ...Instruction) (*Program, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("program name is required")
	}
	if len(name) > 128 {
		return nil, fmt.Errorf("program name cannot exceed 128 characters")
	}
	if err := validateTrigger(trigger); err != nil {
		return nil, err
	}
	if len(instructions) == 0 || instructions[len(instructions)-1].opcode != OpHalt {
		instructions = append(instructions, Halt())
	}
	if len(instructions) > maxProgramInstructions {
		return nil, fmt.Errorf("program has %d instructions; limit is %d", len(instructions), maxProgramInstructions)
	}
	if err := validateInstructions(trigger, instructions); err != nil {
		return nil, err
	}

	code := make([]byte, 0, len(instructions)*2)
	for _, instruction := range instructions {
		code = append(code, byte(instruction.opcode))
		if instruction.hasOperand {
			var encoded [4]byte
			binary.LittleEndian.PutUint32(encoded[:], uint32(instruction.operand))
			code = append(code, encoded[:]...)
		}
	}
	return &Program{Name: name, Trigger: trigger, code: code}, nil
}

func validateTrigger(trigger Trigger) error {
	switch trigger.Kind {
	case TriggerStart:
		if trigger.EveryTicks != 0 || trigger.Event != "" {
			return fmt.Errorf("start trigger cannot have interval or event fields")
		}
	case TriggerInterval:
		if trigger.EveryTicks == 0 {
			return fmt.Errorf("interval trigger every_ticks must be greater than zero")
		}
		if trigger.Event != "" {
			return fmt.Errorf("interval trigger cannot have an event field")
		}
	case TriggerEvent:
		if trigger.EveryTicks != 0 {
			return fmt.Errorf("event trigger cannot have every_ticks")
		}
		if trigger.Event != engine.EventAttack && trigger.Event != engine.EventDeath {
			return fmt.Errorf("unsupported event %q", trigger.Event)
		}
	default:
		return fmt.Errorf("unsupported trigger kind %q", trigger.Kind)
	}
	return nil
}

func validateInstructions(trigger Trigger, instructions []Instruction) error {
	depth := 0
	for index, instruction := range instructions {
		expectedOperand, known := opcodeHasOperand(instruction.opcode)
		if !known {
			return fmt.Errorf("instruction %d has unknown opcode %d", index, instruction.opcode)
		}
		if instruction.hasOperand != expectedOperand {
			return fmt.Errorf("instruction %d has invalid operand", index)
		}
		if instruction.opcode == OpPushEntity && instruction.operand <= 0 {
			return fmt.Errorf("instruction %d entity ID must be positive", index)
		}
		if isEventOpcode(instruction.opcode) && trigger.Kind != TriggerEvent {
			return fmt.Errorf("instruction %d uses event data outside an event trigger", index)
		}
		if instruction.opcode == OpHalt && index != len(instructions)-1 {
			return fmt.Errorf("instruction %d: halt must be the final instruction", index)
		}

		pops, pushes := stackEffect(instruction.opcode)
		if depth < pops {
			return fmt.Errorf("instruction %d causes stack underflow: needs %d values, has %d", index, pops, depth)
		}
		depth = depth - pops + pushes
		if depth > stackCapacity {
			return fmt.Errorf("instruction %d exceeds stack capacity %d", index, stackCapacity)
		}
	}
	if depth != 0 {
		return fmt.Errorf("program leaves %d value(s) on the stack", depth)
	}
	return nil
}

func opcodeHasOperand(opcode Opcode) (bool, bool) {
	switch opcode {
	case OpPushInt, OpPushEntity:
		return true, true
	case OpEventSource, OpEventTarget, OpEventAmount,
		OpGetHealth, OpGetWisdom, OpGetAttack, OpAdd, OpSub,
		OpSetHealth, OpSetWisdom, OpSetAttack, OpMove, OpDamage,
		OpPlaySound, OpSpawnParticles, OpHalt, OpHeal, OpSelf:
		return false, true
	default:
		return false, false
	}
}

func stackEffect(opcode Opcode) (pops, pushes int) {
	switch opcode {
	case OpPushInt, OpPushEntity, OpEventSource, OpEventTarget, OpEventAmount, OpSelf:
		return 0, 1
	case OpGetHealth, OpGetWisdom, OpGetAttack:
		return 1, 1
	case OpAdd, OpSub:
		return 2, 1
	case OpSetHealth, OpSetWisdom, OpSetAttack, OpSpawnParticles, OpHeal:
		return 2, 0
	case OpMove, OpDamage:
		return 3, 0
	case OpPlaySound:
		return 1, 0
	case OpHalt:
		return 0, 0
	default:
		return 0, 0
	}
}

func isEventOpcode(opcode Opcode) bool {
	return opcode == OpEventSource || opcode == OpEventTarget || opcode == OpEventAmount
}
