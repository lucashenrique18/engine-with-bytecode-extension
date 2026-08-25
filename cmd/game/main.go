package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bytecode-example/internal/bytecode"
	"bytecode-example/internal/engine"
	"bytecode-example/internal/game"
	"bytecode-example/internal/webui"
)

type consoleEffects struct{}

func (consoleEffects) PlaySound(soundID int32) {
	fmt.Printf("[Sound] Playing sound effect ID %d\n", soundID)
}

func (consoleEffects) SpawnParticles(particleID int32, entityID engine.EntityID) {
	fmt.Printf("[Effect] Particles ID %d on entity %d\n", particleID, entityID)
}

func main() {
	scriptsPath := flag.String("scripts", "scripts", "JSON scripts directory")
	tickStep := flag.Duration("tick", 500*time.Millisecond, "initial tick duration shown in the dashboard")
	httpAddress := flag.String("http", "127.0.0.1:8080", "dashboard listen address")
	flag.Parse()

	logger := log.New(os.Stdout, "", log.LstdFlags)
	programs, issues := bytecode.LoadDirectory(*scriptsPath)
	for _, issue := range issues {
		logger.Printf("[Bytecode] script skipped: %v", issue)
	}
	logger.Printf("[Bytecode] %d program(s) loaded", len(programs))

	defaultEntities := game.DefaultEntitySetups()
	bytecode.AssignDefaultPrograms(defaultEntities, programs)
	dashboard := webui.New(programs, issues, defaultEntities)
	effects := consoleEffects{}
	newGameEngine := func(entities []engine.EntitySetup) (*engine.Engine, error) {
		if len(entities) == 0 {
			entities = defaultEntities
		}
		if err := bytecode.ValidateEntityPrograms(entities, programs); err != nil {
			return nil, err
		}
		world, err := game.NewConfiguredWorld(entities)
		if err != nil {
			return nil, fmt.Errorf("create world: %w", err)
		}
		gameEngine, err := engine.New(world, engine.Config{
			Effects: effects, Renderer: dashboard, Observer: dashboard, Logger: logger,
		})
		if err != nil {
			return nil, err
		}
		gameEngine.AddExtension(bytecode.NewRuntime(programs, logger, dashboard))
		gameEngine.AddSystem(game.NewSimulation())
		return gameEngine, nil
	}
	controller, err := engine.NewMatchController(newGameEngine, *tickStep, dashboard)
	if err != nil {
		logger.Fatalf("create match controller: %v", err)
	}

	listener, err := net.Listen("tcp", *httpAddress)
	if err != nil {
		logger.Fatalf("start dashboard listener: %v", err)
	}
	httpServer := &http.Server{
		Handler: dashboard.Handler(controller), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- httpServer.Serve(listener) }()
	logger.Printf("Dashboard: http://%s", listener.Addr())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Printf("Match is idle; use the dashboard to start it (Ctrl+C stops the server)")
	engineErrors := make(chan error, 1)
	go func() { engineErrors <- controller.Run(ctx) }()

	var engineErr error
	var serverErr error
	engineFinished := false
	serverFinished := false
	select {
	case engineErr = <-engineErrors:
		engineFinished = true
	case serverErr = <-serverErrors:
		serverFinished = true
		stop()
	case <-ctx.Done():
	}

	stop()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 2*time.Second)
	shutdownErr := httpServer.Shutdown(shutdownCtx)
	cancelShutdown()
	if !engineFinished {
		engineErr = <-engineErrors
	}
	if !serverFinished {
		serverErr = <-serverErrors
	}
	if serverErr != nil && serverErr != http.ErrServerClosed {
		logger.Printf("dashboard stopped with an error: %v", serverErr)
	}
	if shutdownErr != nil {
		logger.Printf("dashboard shutdown: %v", shutdownErr)
	}
	if engineErr != nil {
		logger.Fatalf("engine stopped with an error: %v", engineErr)
	}
	logger.Printf("Engine stopped")
}
