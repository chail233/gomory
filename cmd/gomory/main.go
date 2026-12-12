package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"

	"gomory/internal/api"
)

var gomory *api.Gomory

func main() {
	port := flag.Int("port", 2333, "HTTP port on 127.0.0.1 (1-65535)")
	configPath := flag.String("config", api.DefaultConfigPath, "path to the JSON configuration file")
	dataDir := flag.String("data-dir", api.DefaultDataDir, "directory containing gomory.db")
	flag.StringVar(dataDir, "data", api.DefaultDataDir, "alias for --data-dir")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("Unexpected positional arguments. Run with --help for usage.")
	}
	if *port < 1 || *port > 65535 {
		log.Fatal("--port must be between 1 and 65535")
	}
	if strings.TrimSpace(*configPath) == "" || strings.TrimSpace(*dataDir) == "" {
		log.Fatal("--config and --data-dir must not be empty")
	}

	gomory = api.NewGomoryService()
	err := gomory.StartWithPaths(context.Background(), *configPath, *dataDir)
	if errors.Is(err, api.ErrConfigCreated) {
		log.Fatal(api.ErrConfigCreated)
	}
	if err != nil {
		log.Fatalf("Gomory startup failed (%T). Check the config file and data directory.", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", handlePush)
	mux.HandleFunc("POST /query", handleQuery)
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Cannot listen on %s (%T)", addr, err)
	}
	log.Printf("Server started at %s", addr)
	err = http.Serve(listener, mux)
	if err != nil {
		log.Fatalf("HTTP server failed (%T)", err)
	}
}
