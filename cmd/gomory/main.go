package main

import (
	"context"
	"errors"
	"gomory/internal/api"
	"log"
	"net/http"
)

const addr = "127.0.0.1:2333"

var gomory *api.Gomory

func main() {
	gomory = api.NewGomoryService()
	err := gomory.Start(context.Background())
	if errors.Is(err, api.ErrConfigCreated) {
		log.Fatal(api.ErrConfigCreated)
	}
	if err != nil {
		log.Fatalf("Gomory startup failed (%T). Check config.json and database access.", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", handlePush)
	mux.HandleFunc("POST /query", handleQuery)
	log.Printf("Server started at %s\n", addr)
	err = http.ListenAndServe(addr, mux)
	if err != nil {
		log.Fatalf("HTTP server failed (%T)", err)
	}
}
