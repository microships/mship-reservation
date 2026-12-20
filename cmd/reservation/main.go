package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/microships/mship-reservation/cmd/reservation/assembly"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := serve(ctx); err != nil {
		log.Fatal(err)
	}
}

func serve(ctx context.Context) error {
	plan, err := assembly.Load(".")
	if err != nil {
		return err
	}
	rt, err := openLocal(ctx, ".", plan)
	if err != nil {
		return err
	}
	defer rt.store.Close()
	listener, err := net.Listen("tcp", rt.address)
	if err != nil {
		return err
	}
	server := http.Server{Handler: rt.handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Printf("Reservation local at %s (Bearer authentication required)", plan.Origin)
	events := time.NewTicker(time.Second)
	defer events.Stop()
	sweep := time.NewTicker(time.Minute)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdown); err != nil {
				server.Close()
				return err
			}
			return nil
		case err := <-done:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-events.C:
			if err := rt.worker.Drain(ctx); err != nil {
				log.Printf("outbox: %v", err)
			}
		case now := <-sweep.C:
			if err := rt.worker.SweepAll(ctx, now); err != nil {
				log.Printf("maintenance: %v", err)
			}
		}
	}
}
