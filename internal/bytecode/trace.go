package bytecode

import (
	"encoding/binary"
	"fmt"

	"bytecode-example/internal/engine"
)

// DecodedInstruction is a safe, presentation-oriented view of bytecode.
type DecodedInstruction struct {
	Index   int
	Offset  int
	Opcode  string
	Operand *int32
}

// InstructionTrace captures the operand stack around one executed opcode.
type InstructionTrace struct {
	Index           int
	Offset          int
	Opcode          string
	Operand         *int32
	StackBefore     []int32
	StackAfter      []int32
	EmittedCommands []engine.Command
	Error           string
}

// ExecutionTrace describes one program invocation. Commands contains the
// commands emitted before VM completion; Applied reports whether the engine
// accepted the complete batch transaction.
type ExecutionTrace struct {
	Program  string
	EntityID engine.EntityID
	Trigger  Trigger
	Cause    string
	Event    *engine.Event
	Steps    []InstructionTrace
	Commands []engine.Command
	Success  bool
	Applied  bool
	Disabled bool
	Error    string
}

// RuntimeObserver receives complete program execution diagnostics.
type RuntimeObserver interface {
	ObserveExecution(ExecutionTrace)
}

// Disassemble returns detached decoded instructions for diagnostics and UIs.
func (program *Program) Disassemble() ([]DecodedInstruction, error) {
	if program == nil {
		return nil, fmt.Errorf("program is required")
	}
	instructions := make([]DecodedInstruction, 0)
	for offset, index := 0, 0; offset < len(program.code); index++ {
		start := offset
		opcode := Opcode(program.code[offset])
		offset++
		hasOperand, known := opcodeHasOperand(opcode)
		if !known {
			return nil, fmt.Errorf("instruction %d has unknown opcode %d", index, opcode)
		}
		instruction := DecodedInstruction{Index: index, Offset: start, Opcode: opcode.String()}
		if hasOperand {
			if offset+4 > len(program.code) {
				return nil, fmt.Errorf("instruction %d has a truncated int32 operand", index)
			}
			value := int32(binary.LittleEndian.Uint32(program.code[offset : offset+4]))
			instruction.Operand = int32Pointer(value)
			offset += 4
		}
		instructions = append(instructions, instruction)
	}
	return instructions, nil
}

// String returns the public authoring name of an opcode.
func (opcode Opcode) String() string {
	switch opcode {
	case OpPushInt:
		return "push_int"
	case OpPushEntity:
		return "push_entity"
	case OpEventSource:
		return "event_source"
	case OpEventTarget:
		return "event_target"
	case OpEventAmount:
		return "event_amount"
	case OpSelf:
		return "self"
	case OpGetHealth:
		return "get_health"
	case OpGetWisdom:
		return "get_wisdom"
	case OpGetAttack:
		return "get_attack"
	case OpAdd:
		return "add"
	case OpSub:
		return "sub"
	case OpSetHealth:
		return "set_health"
	case OpSetWisdom:
		return "set_wisdom"
	case OpSetAttack:
		return "set_attack"
	case OpMove:
		return "move"
	case OpDamage:
		return "damage"
	case OpPlaySound:
		return "play_sound"
	case OpSpawnParticles:
		return "spawn_particles"
	case OpHalt:
		return "halt"
	case OpHeal:
		return "heal"
	default:
		return fmt.Sprintf("unknown(%d)", opcode)
	}
}

func cloneExecutionTrace(trace ExecutionTrace) ExecutionTrace {
	if trace.Event != nil {
		event := *trace.Event
		trace.Event = &event
	}
	trace.Commands = append([]engine.Command(nil), trace.Commands...)
	trace.Steps = append([]InstructionTrace(nil), trace.Steps...)
	for index := range trace.Steps {
		step := &trace.Steps[index]
		if step.Operand != nil {
			operand := *step.Operand
			step.Operand = &operand
		}
		step.StackBefore = append([]int32(nil), step.StackBefore...)
		step.StackAfter = append([]int32(nil), step.StackAfter...)
		step.EmittedCommands = append([]engine.Command(nil), step.EmittedCommands...)
	}
	return trace
}

func int32Pointer(value int32) *int32 { return &value }
