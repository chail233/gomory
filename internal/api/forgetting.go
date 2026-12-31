package api

import (
	"context"
	"log"
	"time"

	"github.com/chail233/gomory/internal/memory"
)

func (g *Gomory) startForgetting(ctx context.Context) {
	if !g.config.ForgettingEnabled || !g.config.DecayEnabled ||
		(g.config.ForgettingThreshold == 0 && g.config.MaxMemories == 0) {
		return
	}
	g.forget(ctx)

	// The worker belongs to the service, independent of the startup deadline.
	worker, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	g.stopForgetting = func() {
		cancel()
		<-done
	}
	ticker := time.NewTicker(g.config.forgettingInterval())
	go func() {
		defer close(done)
		defer ticker.Stop()
		for {
			select {
			case <-worker.Done():
				return
			case <-ticker.C:
				g.forget(worker)
			}
		}
	}()
}

func (g *Gomory) forget(ctx context.Context) {
	// Push holds the lock across model calls. Let Close cancel a waiting
	// cleanup without waiting for the model to respond.
	for !g.writeMu.TryLock() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
	defer g.writeMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	decay := memory.DecayContext{Now: time.Now().Unix(), HalfLifeSeconds: g.config.halfLifeSeconds()}
	count, err := memory.ForgetWeakMemories(ctx, g.store, decay, g.config.ForgettingThreshold, g.config.MaxMemories)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("Automatic forgetting failed: %v", err)
		}
		return
	}
	if count > 0 {
		log.Printf("Automatic forgetting removed %d edges", count)
	}
}
