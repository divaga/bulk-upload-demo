// Package webui implements the HTTP API and serves the single-page UI for
// uploading a bulk-upload .xlsx, monitoring live progress, and viewing the
// final result/timeline for either engine (v1 sequential, v2 optimized).
package webui

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"bulkupload/internal/config"
	"bulkupload/internal/dbconn"
	"bulkupload/internal/engine"
	"bulkupload/internal/jobs"
	"bulkupload/internal/schema"
	"bulkupload/internal/xlsxparse"
)

//go:embed static/index.html
var indexHTML []byte

type Server struct {
	cfg      *config.Config
	registry *jobs.Registry
	auth     *auth

	dbMu sync.Mutex
	dbs  map[string]*sql.DB // "v1" | "v2" -> pool

	jobSeq atomic.Int64
}

func New(cfg *config.Config, registry *jobs.Registry) (*Server, error) {
	a, err := newAuth(cfg.AuthPassphrase)
	if err != nil {
		return nil, fmt.Errorf("initializing auth: %w", err)
	}
	if !a.enabled() {
		log.Println("WARNING: AUTH_PASSPHRASE is not set -- the web UI is running without authentication")
	}
	return &Server{cfg: cfg, registry: registry, auth: a, dbs: map[string]*sql.DB{}}, nil
}

func (s *Server) Routes() http.Handler {
	protected := http.NewServeMux()
	protected.HandleFunc("GET /", s.handleIndex)
	protected.HandleFunc("GET /api/setup/status", s.handleSetupStatus)
	protected.HandleFunc("POST /api/setup", s.handleSetup)
	protected.HandleFunc("POST /api/upload", s.handleUpload)
	protected.HandleFunc("GET /api/jobs", s.handleListJobs)
	protected.HandleFunc("GET /api/jobs/{id}", s.handleGetJob)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", s.auth.handleLoginPage)
	mux.HandleFunc("POST /login", s.auth.handleLoginSubmit)
	mux.HandleFunc("POST /logout", s.auth.handleLogout)
	mux.Handle("/", s.auth.middleware(protected))
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(indexHTML)
}

// getDB lazily opens (and caches) the pooled connection for an engine's
// database. Does not require the database to already exist -- sql.Open
// doesn't connect until first use.
func (s *Server) getDB(eng string) (*sql.DB, error) {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if db, ok := s.dbs[eng]; ok {
		return db, nil
	}
	db, err := dbconn.Open(s.cfg, s.cfg.DatabaseFor(eng))
	if err != nil {
		return nil, err
	}
	if eng == "v2" {
		db.SetMaxOpenConns(64)
	}
	s.dbs[eng] = db
	return db, nil
}

// resetDB closes and drops the cached pool for an engine, forcing the next
// getDB call to reconnect -- used after a schema (re)creation so no
// connection holds stale table metadata.
func (s *Server) resetDB(eng string) {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if db, ok := s.dbs[eng]; ok {
		db.Close()
		delete(s.dbs, eng)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, format string, args ...any) {
	writeJSON(w, status, map[string]string{"error": fmt.Sprintf(format, args...)})
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	eng := r.URL.Query().Get("engine")
	if eng != "v2" {
		eng = "v1"
	}
	db, err := s.getDB(eng)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ready": false, "reason": err.Error()})
		return
	}
	var cities, districts int
	err = db.QueryRow("SELECT COUNT(*) FROM city").Scan(&cities)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ready": false, "reason": "database/tables not found -- run setup"})
		return
	}
	db.QueryRow("SELECT COUNT(*) FROM district").Scan(&districts)
	writeJSON(w, http.StatusOK, map[string]any{
		"ready": cities > 0 && districts > 0, "cities": cities, "districts": districts,
		"database": s.cfg.DatabaseFor(eng),
	})
}

type setupRequest struct {
	Engine           string `json:"engine"`
	DistrictsPerCity int    `json:"districts_per_city"`
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req setupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %v", err)
		return
	}
	eng := req.Engine
	if eng != "v2" {
		eng = "v1"
	}
	if req.DistrictsPerCity <= 0 {
		req.DistrictsPerCity = 500
	}
	database := s.cfg.DatabaseFor(eng)

	if err := dbconn.EnsureDatabase(s.cfg, database); err != nil {
		writeError(w, http.StatusInternalServerError, "creating database: %v", err)
		return
	}
	s.resetDB(eng)

	db, err := s.getDB(eng)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "connecting: %v", err)
		return
	}
	if err := dbconn.RunSchema(db, schema.For(eng)); err != nil {
		writeError(w, http.StatusInternalServerError, "creating schema: %v", err)
		return
	}
	result, err := dbconn.SeedMasterData(db, req.DistrictsPerCity)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "seeding master data: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"database":            database,
		"cities":              result.Cities,
		"districts":           result.Districts,
		"demo_districts":      result.DemoDistricts,
		"load_test_districts": result.LoadTest,
		"csv_rows_at_4_tier":  result.CSVRowsAt4Tier,
	})
}

func (s *Server) nextJobID() string {
	n := s.jobSeq.Add(1)
	return fmt.Sprintf("job-%d-%d", time.Now().Unix(), n)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "parsing upload: %v", err)
		return
	}

	eng := r.FormValue("engine")
	if eng != "v2" {
		eng = "v1"
	}
	versionName := r.FormValue("version_name")
	if versionName == "" {
		writeError(w, http.StatusBadRequest, "version_name is required")
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file is required: %v", err)
		return
	}
	defer file.Close()

	parsed, err := xlsxparse.Parse(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}

	db, err := s.getDB(eng)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "connecting to database: %v", err)
		return
	}
	var probe int
	if err := db.QueryRow("SELECT 1 FROM city LIMIT 1").Scan(&probe); err != nil {
		writeError(w, http.StatusBadRequest, "database not set up for engine %s -- run Setup first (%v)", eng, err)
		return
	}

	activityName := formValueOr(r, "activity_name", "Base Rate Upload")
	archiveType := formValueOr(r, "archive_type", "retail-rate")
	startDate := formValueOr(r, "start_date", time.Now().Format("2006-01-02")+" 00:00:00")
	endDate := formValueOr(r, "end_date", time.Now().AddDate(1, 0, 0).Format("2006-01-02")+" 00:00:00")
	accountID := int64(1)
	if v := r.FormValue("account_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			accountID = n
		}
	}
	workers := s.cfg.DefaultWorkers
	if v := r.FormValue("workers"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			workers = n
		}
	}
	if eng == "v1" {
		workers = 1
	}

	opts := engine.RunOptions{
		VersionName:  versionName,
		ActivityName: activityName,
		ArchiveType:  archiveType,
		StartDate:    startDate,
		EndDate:      endDate,
		AccountID:    accountID,
		Workers:      workers,
	}

	id := s.nextJobID()
	job := s.registry.Create(id, eng, versionName, workers)

	go func() {
		var err error
		if eng == "v2" {
			err = engine.RunV2(db, job, parsed, opts)
		} else {
			err = engine.RunV1(db, job, parsed, opts)
		}
		if err != nil {
			log.Printf("job %s (%s) failed: %v", id, eng, err)
		}
		s.registry.PersistFinal(job)
	}()

	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": id})
}

func formValueOr(r *http.Request, key, fallback string) string {
	if v := r.FormValue(key); v != "" {
		return v
	}
	return fallback
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.registry.List())
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, ok := s.registry.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "job %s not found", id)
		return
	}
	writeJSON(w, http.StatusOK, job.Snapshot())
}
