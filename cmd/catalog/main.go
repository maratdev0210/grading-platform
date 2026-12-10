package main

import (
	"log"
	"net/http"
	"os"

	"github.com/maratdev0210/grading-platform/internal/catalog"
)

func main() {
	seedPath := os.Getenv("TASK_SEED_FILE")
	if seedPath == "" {
		seedPath = "fixtures/tasks/max-v1.json"
	}
	file, err := os.Open(seedPath)
	if err != nil {
		log.Fatal(err)
	}
	task, err := catalog.DecodeTaskVersion(file)
	_ = file.Close()
	if err != nil {
		log.Fatal(err)
	}

	addr := os.Getenv("CATALOG_ADDR")
	if addr == "" {
		addr = ":8081"
	}
	log.Printf("catalog listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, catalog.NewHandler(catalog.StaticStore{Task: task})))
}
