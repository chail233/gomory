package main

import (
	"encoding/json/v2"
	"io"
	"log"
	"net/http"
	"strings"
)

const maxBodyBytes = 5 << 20

func handlePush(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		log.Printf("Error reading request body: %v", err)
		http.Error(w, "Error reading request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		http.Error(w, "Request body is empty: ", http.StatusBadRequest)
		return
	}
	err = gomory.Push(r.Context(), string(data))
	if err != nil {
		log.Printf("Error pushing data: %v", err)
		http.Error(w, "Error pushing data", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, err = w.Write([]byte("Data pushed successfully"))
	if err != nil {
		log.Println("Error writing response:", err)
	}
}

func handleQuery(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		log.Printf("Error reading request body: %v", err)
		http.Error(w, "Error reading request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		http.Error(w, "Request body is empty: ", http.StatusBadRequest)
		return
	}
	result, err := gomory.Query(r.Context(), string(data))
	if err != nil {
		log.Printf("Error querying data: %v", err)
		http.Error(w, "Error querying data", http.StatusInternalServerError)
		return
	}
	output, err := json.Marshal(result)
	if err != nil {
		log.Printf("Error marshalling JSON: %v", err)
		http.Error(w, "Error marshalling JSON: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, err = w.Write(output)
	if err != nil {
		log.Println("Error writing response:", err)
	}
}
