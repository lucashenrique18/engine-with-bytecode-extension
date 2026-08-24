package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bytecode-example/internal/bytecode"
	"bytecode-example/internal/engine"
	"bytecode-example/internal/game"
)

type consoleOutput struct{}

func (consoleOutput) PlaySound(soundID int32) {
	fmt.Printf("[Sound] Playing sound effect ID %d\n", soundID)
}

func (consoleOutput) SpawnParticles(particleID int32, entityID engine.EntityID) {
	fmt.Printf("[Effect] Particles ID %d on entity %d\n", particleID, entityID)
}

func (consoleOutput) Render(tick uint64, snapshot engine.Snapshot) {
	fmt.Printf("\n=== Tick %d ===\n", tick)
	for _, entity := range snapshot.Entities() {
		state := "alive"
		if !entity.Alive {
			state = "dead"
		}
		fmt.Printf(
			"#%d %-8s %-7s HP %3d/%3d WIS %3d ATK %2d POS (%2d,%2d) %s\n",
			entity.ID, entity.Name, entity.Kind, entity.Stats.Health, entity.Stats.MaxHealth,
			entity.Stats.Wisdom, entity.Stats.Attack, entity.Pos.X, entity.Pos.Y, state,
		)
	}
}

func main() {
	scriptsPath := flag.String("scripts", "scripts", "JSON scripts directory")
	tickStep := flag.Duration("tick", 500*time.Millisecond, "duration of each tick")
	flag.Parse()

	logger := log.New(os.Stdout, "", log.LstdFlags)
	world, err := game.NewDemoWorld()
	if err != nil {
		logger.Fatalf("create world: %v", err)
	}

	programs, issues := bytecode.LoadDirectory(*scriptsPath)
	for _, issue := range issues {
		logger.Printf("[Bytecode] script skipped: %v", issue)
	}
	logger.Printf("[Bytecode] %d program(s) loaded", len(programs))

	output := consoleOutput{}
	gameEngine, err := engine.New(world, engine.Config{
		Step: *tickStep, Effects: output, Renderer: output, Logger: logger,
	})
	if err != nil {
		logger.Fatalf("create engine: %v", err)
	}
	gameEngine.AddExtension(bytecode.NewRuntime(programs, logger))
	gameEngine.AddSystem(game.NewSimulation())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Printf("Engine started; press Ctrl+C to stop")
	if err := gameEngine.Run(ctx); err != nil {
		logger.Fatalf("engine stopped with an error: %v", err)
	}
	logger.Printf("Engine stopped")
}
