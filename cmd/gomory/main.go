package main

import (
	"context"
	"gomory/internal/api"
	"log"
	"net/http"
)

const addr = "127.0.0.1:2333"

var gomory *api.Gomory

func main() {
	gomory = api.NewGomoryService()
	err := gomory.Start(context.Background())
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", handlePush)
	mux.HandleFunc("POST /query", handleQuery)
	log.Printf("Server started at %s\n", addr)
	err = http.ListenAndServe(addr, mux)
	if err != nil {
		log.Fatal(err)
	}
}
