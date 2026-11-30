package main

import (
	"context"
	"gomory/internal/api"
	"log"
)

func main() {
	gomory := api.NewGomoryService()
	ctx := context.Background()
	err := gomory.Start(ctx)
	if err != nil {
		log.Fatal(err)
	}

}
