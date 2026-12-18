package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"gomory/internal/api"
	"gomory/internal/export"
)

var gomory *api.Gomory

func main() {
	port := flag.Int("port", 2333, "HTTP port on 127.0.0.1 (1-65535)")
	configPath := flag.String("config", api.DefaultConfigPath, "path to the JSON configuration file")
	dataDir := flag.String("data-dir", api.DefaultDataDir, "directory containing gomory.db")
	flag.StringVar(dataDir, "data", api.DefaultDataDir, "alias for --data-dir")
	var output string
	flag.Func("export", "write an offline graph snapshot to an HTML file and exit", func(path string) error {
		if strings.TrimSpace(path) == "" {
			return errors.New("missing HTML path")
		}
		output = path
		return nil
	})
	shutdownTimeout := flag.Duration("shutdown-timeout", 30*time.Second, "maximum wait for active requests on shutdown")
	shutdownOnEOF := flag.Bool("shutdown-on-stdin-close", false, "shut down when the parent closes the stdin pipe")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("Unexpected positional arguments. Run with --help for usage.")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if output != "" {
		if strings.TrimSpace(*dataDir) == "" {
			log.Fatal("--data-dir must not be empty")
		}
		if err := export.HTML(ctx, *dataDir, output); err != nil {
			log.Fatalf("Graph export failed: %v", err)
		}
		fmt.Println("Graph exported to", output)
		return
	}
	if *port < 1 || *port > 65535 {
		log.Fatal("--port must be between 1 and 65535")
	}
	if strings.TrimSpace(*configPath) == "" || strings.TrimSpace(*dataDir) == "" {
		log.Fatal("--config and --data-dir must not be empty")
	}
	if *shutdownTimeout <= 0 {
		log.Fatal("--shutdown-timeout must be positive")
	}

	gomory = api.NewGomoryService()
	err := gomory.StartWithPaths(ctx, *configPath, *dataDir)
	if errors.Is(err, api.ErrConfigCreated) {
		log.Fatal(api.ErrConfigCreated)
	}
	if err != nil {
		log.Fatalf("Gomory startup failed (%T). Check the config file and data directory.", err)
	}

	if *shutdownOnEOF {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	serveErr := serve(ctx, addr, *shutdownTimeout)
	closeErr := gomory.Close()
	if closeErr != nil {
		log.Printf("Database close failed (%T)", closeErr)
	}
	if serveErr != nil || closeErr != nil {
		os.Exit(1)
	}
	log.Println("Gomory stopped")
}

func serve(ctx context.Context, addr string, timeout time.Duration) error {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", handlePush)
	mux.HandleFunc("POST /query", handleQuery)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Printf("Cannot listen on %s (%T)", addr, err)
		return err
	}
	server := &http.Server{Handler: mux}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	log.Printf("Server started at %s", addr)

	var serveErr error
	select {
	case serveErr = <-serveDone:
		log.Printf("HTTP server failed (%T)", serveErr)
	case <-ctx.Done():
		log.Println("Shutdown requested, waiting for active requests")
	}

	// The stop signal must not cancel in-flight requests or their grace period.
	drainCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := server.Shutdown(drainCtx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("Shutdown timed out after %s, closing active connections", timeout)
		} else {
			log.Printf("HTTP shutdown failed (%T), closing active connections", err)
		}
		_ = server.Close()
		return err
	}
	return serveErr
}
