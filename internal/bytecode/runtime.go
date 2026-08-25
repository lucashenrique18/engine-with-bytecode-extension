package bytecode

import (
	"fmt"
	"log"
	"sort"

	"bytecode-example/internal/engine"
)

type loadedProgram struct {
	program  *Program
	disabled map[engine.EntityID]bool
}

// Runtime schedules entity-owned programs and isolates failures to the
// offending entity/program pair.
type Runtime struct {
	programs  []*loadedProgram
	vm        *VM
	logger    *log.Logger
	observers []RuntimeObserver
}

func NewRuntime(programs []*Program, logger *log.Logger, observers ...RuntimeObserver) *Runtime {
	if logger == nil {
		logger = log.Default()
	}
	loaded := make([]*loadedProgram, 0, len(programs))
	for _, program := range programs {
		if program != nil {
			loaded = append(loaded, &loadedProgram{program: program, disabled: make(map[engine.EntityID]bool)})
		}
	}
	filteredObservers := make([]RuntimeObserver, 0, len(observers))
	for _, observer := range observers {
		if observer != nil {
			filteredObservers = append(filteredObservers, observer)
		}
	}
	return &Runtime{programs: loaded, vm: NewVM(), logger: logger, observers: filteredObservers}
}

func (runtime *Runtime) OnStart(ctx *engine.Context) {
	for _, owner := range ctx.Snapshot().Entities() {
		for _, script := range runtime.programs {
			if script.program.Trigger.Kind == TriggerStart && hasProgram(owner, script.program.Name) {
				runtime.execute(ctx, script, owner.ID, nil, "start")
			}
		}
	}
}

func (runtime *Runtime) OnTick(ctx *engine.Context, tick uint64) {
	for _, owner := range ctx.Snapshot().Entities() {
		if !owner.Alive {
			continue
		}
		for _, script := range runtime.programs {
			trigger := script.program.Trigger
			if trigger.Kind == TriggerInterval && tick%trigger.EveryTicks == 0 && hasProgram(owner, script.program.Name) {
				runtime.execute(ctx, script, owner.ID, nil, fmt.Sprintf("tick %d", tick))
			}
		}
	}
}

func (runtime *Runtime) OnEvent(ctx *engine.Context, event engine.Event) {
	owner, ok := ctx.Snapshot().Entity(event.Target)
	if !ok {
		return
	}
	for _, script := range runtime.programs {
		trigger := script.program.Trigger
		if trigger.Kind == TriggerEvent && trigger.Event == event.Kind && hasProgram(owner, script.program.Name) {
			eventCopy := event
			runtime.execute(ctx, script, owner.ID, &eventCopy, string(event.Kind))
		}
	}
}

func (runtime *Runtime) execute(ctx *engine.Context, script *loadedProgram, owner engine.EntityID, event *engine.Event, trigger string) {
	if script.disabled[owner] {
		return
	}
	commands, trace, err := runtime.vm.ExecuteTracedForEntity(script.program, ctx.Snapshot(), owner, event)
	trace.Cause = trigger
	if err == nil {
		err = ctx.Apply(commands)
		trace.Applied = err == nil
	}
	if err != nil {
		script.disabled[owner] = true
		trace.Success = false
		trace.Disabled = true
		trace.Error = err.Error()
		runtime.logger.Printf(
			"[Bytecode] program %q disabled for entity %d after failure on %s: %v",
			script.program.Name, owner, trigger, err,
		)
	}
	for _, observer := range runtime.observers {
		observer.ObserveExecution(cloneExecutionTrace(trace))
	}
}

// Disabled reports script state for diagnostics and tests.
func (runtime *Runtime) Disabled(name string) bool {
	for _, script := range runtime.programs {
		if script.program.Name == name {
			return len(script.disabled) > 0
		}
	}
	return false
}

// DisabledForEntity reports whether one entity's program instance failed.
func (runtime *Runtime) DisabledForEntity(name string, entityID engine.EntityID) bool {
	for _, script := range runtime.programs {
		if script.program.Name == name {
			return script.disabled[entityID]
		}
	}
	return false
}

func hasProgram(entity engine.Entity, name string) bool {
	for _, assigned := range entity.Scripts {
		if assigned == name {
			return true
		}
	}
	return false
}

// ValidateEntityPrograms rejects assignments that do not exist in the loaded catalog.
func ValidateEntityPrograms(entities []engine.EntitySetup, programs []*Program) error {
	known := make(map[string]struct{}, len(programs))
	for _, program := range programs {
		if program != nil {
			known[program.Name] = struct{}{}
		}
	}
	for _, entity := range entities {
		seen := make(map[string]struct{}, len(entity.Scripts))
		for _, name := range entity.Scripts {
			if _, ok := known[name]; !ok {
				return fmt.Errorf("entity %d references unloaded program %q", entity.ID, name)
			}
			if _, duplicate := seen[name]; duplicate {
				return fmt.Errorf("entity %d assigns program %q more than once", entity.ID, name)
			}
			seen[name] = struct{}{}
		}
	}
	return nil
}

// AssignDefaultPrograms preserves the demo behavior: event programs belong to
// every fighter, while start and interval programs begin on the first fighter.
func AssignDefaultPrograms(entities []engine.EntitySetup, programs []*Program) {
	if len(entities) == 0 {
		return
	}
	for index := range entities {
		entities[index].Scripts = entities[index].Scripts[:0]
	}
	for _, program := range programs {
		if program == nil {
			continue
		}
		if program.Trigger.Kind == TriggerEvent {
			for index := range entities {
				entities[index].Scripts = append(entities[index].Scripts, program.Name)
			}
		} else {
			entities[0].Scripts = append(entities[0].Scripts, program.Name)
		}
	}
	for index := range entities {
		sort.Strings(entities[index].Scripts)
	}
}
