// Package jobs tracks bulk-upload run state in memory: status, live row
// progress, per-phase timeline, and final counts/errors -- read by the web
// UI's polling endpoint and written by the engine goroutines.
package jobs

import (
	"bufio"
	"encoding/json"
	"os"
	"sync"
	"time"
)

type ErrorRecord struct {
	Sheet string `json:"sheet"`
	Row   int    `json:"row"`
	Error string `json:"error"`
}

type Counts struct {
	CityRateHeaders     int `json:"city_rate_headers"`
	CityRateDetail      int `json:"city_rate_detail"`
	DistrictRateHeaders int `json:"district_rate_headers"`
	DistrictRateDetail  int `json:"district_rate_detail"`
}

type phase struct {
	name      string
	startedAt time.Time
	endedAt   *time.Time
}

type PhaseSnapshot struct {
	Name            string     `json:"name"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
	DurationSeconds float64    `json:"duration_seconds"`
	Running         bool       `json:"running"`
}

const (
	StatusQueued            = "queued"
	StatusRunning           = "running"
	StatusSuccess           = "success"
	StatusFailed            = "failed"
	StatusSuccessWithErrors = "success_with_errors"
)

// Job is the live, mutable state of one bulk-upload run. All access goes
// through its methods, which hold the mutex -- safe to call concurrently
// from the engine goroutine and the HTTP polling handler.
type Job struct {
	mu sync.Mutex

	ID          string
	Engine      string
	VersionName string
	Workers     int

	status     string
	totalData  int
	processed  int
	errorCount int
	errors     []ErrorRecord
	counts     Counts
	phases     []*phase

	createdAt time.Time
	startedAt *time.Time
	endedAt   *time.Time
}

func newJob(id, engine, versionName string, workers int) *Job {
	return &Job{
		ID:          id,
		Engine:      engine,
		VersionName: versionName,
		Workers:     workers,
		status:      StatusQueued,
		createdAt:   time.Now(),
	}
}

func (j *Job) SetTotal(n int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.totalData = n
}

func (j *Job) SetStatusRunning() {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	j.status = StatusRunning
	j.startedAt = &now
}

// StartPhase closes the previous phase (if any is still open) and opens a
// new one -- callers don't need to remember to call EndPhase themselves
// before starting the next phase.
func (j *Job) StartPhase(name string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.endCurrentPhaseLocked()
	j.phases = append(j.phases, &phase{name: name, startedAt: time.Now()})
}

func (j *Job) EndCurrentPhase() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.endCurrentPhaseLocked()
}

func (j *Job) endCurrentPhaseLocked() {
	if len(j.phases) == 0 {
		return
	}
	last := j.phases[len(j.phases)-1]
	if last.endedAt == nil {
		now := time.Now()
		last.endedAt = &now
	}
}

func (j *Job) SetProgress(processed int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.processed = processed
}

func (j *Job) AddProgress(delta int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.processed += delta
}

func (j *Job) AddError(rec ErrorRecord) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.errors = append(j.errors, rec)
	j.errorCount++
}

func (j *Job) SetCounts(c Counts) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.counts = c
}

// Finish closes any open phase and marks the job done with the given
// status ("success" / "failed" / "success_with_errors").
func (j *Job) Finish(status string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.endCurrentPhaseLocked()
	now := time.Now()
	j.status = status
	j.endedAt = &now
}

type JobSnapshot struct {
	ID                  string          `json:"id"`
	Engine              string          `json:"engine"`
	VersionName         string          `json:"version_name"`
	Workers             int             `json:"workers"`
	Status              string          `json:"status"`
	TotalData           int             `json:"total_data"`
	Processed           int             `json:"total_data_processed"`
	ErrorCount          int             `json:"error_count"`
	Errors              []ErrorRecord   `json:"errors,omitempty"`
	CityRateHeaders     int             `json:"city_rate_headers"`
	CityRateDetail      int             `json:"city_rate_detail"`
	DistrictRateHeaders int             `json:"district_rate_headers"`
	DistrictRateDetail  int             `json:"district_rate_detail"`
	Phases              []PhaseSnapshot `json:"phases"`
	CreatedAt           time.Time       `json:"created_at"`
	StartedAt           *time.Time      `json:"started_at,omitempty"`
	EndedAt             *time.Time      `json:"ended_at,omitempty"`
	TotalSeconds        float64         `json:"total_seconds,omitempty"`
	RowsPerSec          float64         `json:"rows_per_sec,omitempty"`
}

func (j *Job) Snapshot() JobSnapshot {
	j.mu.Lock()
	defer j.mu.Unlock()

	phases := make([]PhaseSnapshot, len(j.phases))
	for i, p := range j.phases {
		ps := PhaseSnapshot{Name: p.name, StartedAt: p.startedAt}
		if p.endedAt != nil {
			ps.EndedAt = p.endedAt
			ps.DurationSeconds = p.endedAt.Sub(p.startedAt).Seconds()
		} else {
			ps.Running = true
			ps.DurationSeconds = time.Since(p.startedAt).Seconds()
		}
		phases[i] = ps
	}

	snap := JobSnapshot{
		ID:                  j.ID,
		Engine:              j.Engine,
		VersionName:         j.VersionName,
		Workers:             j.Workers,
		Status:              j.status,
		TotalData:           j.totalData,
		Processed:           j.processed,
		ErrorCount:          j.errorCount,
		Errors:              j.errors,
		CityRateHeaders:     j.counts.CityRateHeaders,
		CityRateDetail:      j.counts.CityRateDetail,
		DistrictRateHeaders: j.counts.DistrictRateHeaders,
		DistrictRateDetail:  j.counts.DistrictRateDetail,
		Phases:              phases,
		CreatedAt:           j.createdAt,
		StartedAt:           j.startedAt,
		EndedAt:             j.endedAt,
	}
	if j.startedAt != nil {
		end := time.Now()
		if j.endedAt != nil {
			end = *j.endedAt
		}
		snap.TotalSeconds = end.Sub(*j.startedAt).Seconds()
		if snap.TotalSeconds > 0 {
			snap.RowsPerSec = float64(j.processed) / snap.TotalSeconds
		}
	}
	return snap
}

// Registry holds all jobs for this server process and persists completed
// ones to a JSONL file (same convention as the standalone Python tools'
// execution_stats.jsonl) so history survives a restart.
type Registry struct {
	mu        sync.RWMutex
	jobs      map[string]*Job
	order     []string
	statsPath string
	archived  []JobSnapshot // loaded from statsPath at startup, oldest first
}

func NewRegistry(statsPath string) *Registry {
	r := &Registry{jobs: map[string]*Job{}, statsPath: statsPath}
	r.loadArchive()
	return r
}

func (r *Registry) loadArchive() {
	f, err := os.Open(r.statsPath)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		var snap JobSnapshot
		if err := json.Unmarshal(scanner.Bytes(), &snap); err == nil {
			r.archived = append(r.archived, snap)
		}
	}
}

func (r *Registry) persist(snap JobSnapshot) {
	f, err := os.OpenFile(r.statsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	b, err := json.Marshal(snap)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
}

func (r *Registry) Create(id, engine, versionName string, workers int) *Job {
	j := newJob(id, engine, versionName, workers)
	r.mu.Lock()
	r.jobs[id] = j
	r.order = append(r.order, id)
	r.mu.Unlock()
	return j
}

func (r *Registry) Get(id string) (*Job, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	j, ok := r.jobs[id]
	return j, ok
}

// PersistFinal appends the job's final snapshot to the stats file. Call
// once, after the job reaches a terminal status.
func (r *Registry) PersistFinal(j *Job) {
	r.persist(j.Snapshot())
}

// List returns archived (previous-run) snapshots followed by this
// session's live jobs, most-recent-last within each group.
func (r *Registry) List() []JobSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]JobSnapshot, 0, len(r.archived)+len(r.order))
	out = append(out, r.archived...)
	for _, id := range r.order {
		out = append(out, r.jobs[id].Snapshot())
	}
	return out
}
