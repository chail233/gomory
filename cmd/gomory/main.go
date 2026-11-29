package main

import (
	"gomory/internal/api"
	"log"
)

func main() {
	gomory := api.NewGomoryService()
	err := gomory.Start()
	if err != nil {
		log.Fatal(err)
	}

}
