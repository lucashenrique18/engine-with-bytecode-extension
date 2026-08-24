package bytecode

import (
	"fmt"
	"log"

	"bytecode-example/internal/engine"
)

type loadedProgram struct {
	program  *Program
	disabled bool
}

// Runtime schedules programs and isolates failures to the offending script.
type Runtime struct {
	programs []*loadedProgram
	vm       *VM
	logger   *log.Logger
}

func NewRuntime(programs []*Program, logger *log.Logger) *Runtime {
	if logger == nil {
		logger = log.Default()
	}
	loaded := make([]*loadedProgram, 0, len(programs))
	for _, program := range programs {
		if program != nil {
			loaded = append(loaded, &loadedProgram{program: program})
		}
	}
	return &Runtime{programs: loaded, vm: NewVM(), logger: logger}
}

func (runtime *Runtime) OnStart(ctx *engine.Context) {
	for _, script := range runtime.programs {
		if script.program.Trigger.Kind == TriggerStart {
			runtime.execute(ctx, script, nil, "start")
		}
	}
}

func (runtime *Runtime) OnTick(ctx *engine.Context, tick uint64) {
	for _, script := range runtime.programs {
		trigger := script.program.Trigger
		if trigger.Kind == TriggerInterval && tick%trigger.EveryTicks == 0 {
			runtime.execute(ctx, script, nil, fmt.Sprintf("tick %d", tick))
		}
	}
}

func (runtime *Runtime) OnEvent(ctx *engine.Context, event engine.Event) {
	for _, script := range runtime.programs {
		trigger := script.program.Trigger
		if trigger.Kind == TriggerEvent && trigger.Event == event.Kind {
			eventCopy := event
			runtime.execute(ctx, script, &eventCopy, string(event.Kind))
		}
	}
}

func (runtime *Runtime) execute(ctx *engine.Context, script *loadedProgram, event *engine.Event, trigger string) {
	if script.disabled {
		return
	}
	commands, err := runtime.vm.Execute(script.program, ctx.Snapshot(), event)
	if err == nil {
		err = ctx.Apply(commands)
	}
	if err != nil {
		script.disabled = true
		runtime.logger.Printf(
			"[Bytecode] program %q disabled after failure on %s: %v",
			script.program.Name, trigger, err,
		)
	}
}

// Disabled reports script state for diagnostics and tests.
func (runtime *Runtime) Disabled(name string) bool {
	for _, script := range runtime.programs {
		if script.program.Name == name {
			return script.disabled
		}
	}
	return false
}
