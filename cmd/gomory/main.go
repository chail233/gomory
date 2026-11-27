package main

import (
	"context"
	"database/sql"
	"log"

	"gomory/internal/storage/sqlite"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "file:gomory.db?_pragma=foreign_keys(1)")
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
