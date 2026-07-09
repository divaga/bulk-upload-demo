// Command server runs the bulk-upload web UI: upload an .xlsx, pick v1
// (sequential) or v2 (optimized) engine, watch live progress, and see the
// final result/timeline. Also supports a one-shot -setup mode mirroring
// the Python tools' setup_master_data.py, for scripting/CI use.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/joho/godotenv"

	"bulkupload/internal/config"
	"bulkupload/internal/dbconn"
	"bulkupload/internal/jobs"
	"bulkupload/internal/schema"
	"bulkupload/internal/webui"
)

func main() {
	// Load .env next to the binary's working directory, mirroring the
	// Python tools' python-dotenv usage (same variable names).
	godotenv.Load(".env")

	setup := flag.Bool("setup", false, "create schema + seed master data, then exit")
	setupEngine := flag.String("engine", "v1", "engine to set up: v1 or v2 (with -setup)")
	districtsPerCity := flag.Int("districts-per-city", 500, "load-test districts per city (with -setup)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	if *setup {
		runSetup(cfg, *setupEngine, *districtsPerCity)
		return
	}

	statsPath := filepath.Join(".", fmt.Sprintf("execution_stats_%s.jsonl", "go"))
	registry := jobs.NewRegistry(statsPath)
	srv, err := webui.New(cfg, registry)
	if err != nil {
		log.Fatal(err)
	}

	addr := ":" + cfg.WebPort
	log.Printf("listening on http://localhost%s", addr)
	log.Fatal(http.ListenAndServe(addr, srv.Routes()))
}

func runSetup(cfg *config.Config, engine string, districtsPerCity int) {
	if engine != "v2" {
		engine = "v1"
	}
	database := cfg.DatabaseFor(engine)

	fmt.Printf("Creating schema (%s database + tables%s) ...\n", database, extraNote(engine))
	if err := dbconn.EnsureDatabase(cfg, database); err != nil {
		log.Fatalf("creating database: %v", err)
	}
	db, err := dbconn.Open(cfg, database)
	if err != nil {
		log.Fatalf("connecting: %v", err)
	}
	defer db.Close()

	if err := dbconn.RunSchema(db, schema.For(engine)); err != nil {
		log.Fatalf("creating schema: %v", err)
	}
	result, err := dbconn.SeedMasterData(db, districtsPerCity)
	if err != nil {
		log.Fatalf("seeding master data: %v", err)
	}

	fmt.Printf("Seeded TiDB Cloud database '%s':\n", database)
	fmt.Printf("  1 country, %d cities, 1 product_type, %d districts (%d demo + %d load-test, -> %d district-rate rows at 4 tiers/district)\n",
		result.Cities, result.Districts, result.DemoDistricts, result.LoadTest, result.CSVRowsAt4Tier)
	os.Exit(0)
}

func extraNote(engine string) string {
	if engine == "v2" {
		return " + job_worker_progress + sharded tables"
	}
	return ""
}
