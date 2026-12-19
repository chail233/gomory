package api

import (
	"encoding/json/v2"
	"io"
	"log"
	"net/http"
	"strings"
)

const maxBodyBytes = 5 << 20

func (g *Gomory) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /push", g.handlePush)
	mux.HandleFunc("POST /query", g.handleQuery)
	return mux
}

func (g *Gomory) handlePush(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		log.Printf("Push: failed to read request body (%T)", err)
		http.Error(w, "Error reading request body", http.StatusBadRequest)
		return
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		http.Error(w, "Request body is empty: ", http.StatusBadRequest)
		return
	}
	err = g.Push(r.Context(), string(data))
	if err != nil {
		log.Printf("Push failed (%T)", err)
		http.Error(w, "Error pushing data", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, err = w.Write([]byte("Data pushed successfully"))
	if err != nil {
		log.Printf("Push: failed to write response (%T)", err)
	}
}

func (g *Gomory) handleQuery(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		log.Printf("Query: failed to read request body (%T)", err)
		http.Error(w, "Error reading request body", http.StatusBadRequest)
		return
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		http.Error(w, "Request body is empty: ", http.StatusBadRequest)
		return
	}
	result, err := g.Query(r.Context(), string(data))
	if err != nil {
		log.Printf("Query failed (%T)", err)
		http.Error(w, "Error querying data", http.StatusInternalServerError)
		return
	}
	output, err := json.Marshal(result)
	if err != nil {
		log.Printf("Query: failed to encode response (%T)", err)
		http.Error(w, "Error marshalling JSON", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, err = w.Write(output)
	if err != nil {
		log.Printf("Query: failed to write response (%T)", err)
	}
}
