package main

import (
	"context"
	"database/sql"
	"gomory/internal/storage/sqlite"
	"log"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "gomory.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	if err := sqlite.StoreInstance.Init(ctx, db); err != nil {
		log.Fatal(err)
	}
	log.Println("Database initialized successfully")
}
