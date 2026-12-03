/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package wiki

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	httprouter "infini.sh/framework/core/api/router"
	"infini.sh/framework/core/util"
)

// RelationCompletionJob is the observable state of one KB-level relation
// completion run: the console polls this while the worker goroutine drives
// the candidate → judge → write pass. One job per KB — a new run replaces a
// finished one and is refused while one is running (mirrors CompileJob).
type RelationCompletionJob struct {
	ID         string   `json:"id"`
	KbID       string   `json:"kb_id"`
	Status     string   `json:"status"` // running | done | failed | cancelled
	Candidates int      `json:"candidates"`
	Judged     int      `json:"judged"`
	Written    int      `json:"written"`
	Current    string   `json:"current,omitempty"` // the pair currently being judged
	Logs       []string `json:"logs,omitempty"`

	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`

	cancel context.CancelFunc
	mu     sync.Mutex
}

var relationCompletionJobs sync.Map // kbID -> *RelationCompletionJob

func startRelationCompletionJob(kbID string) (*RelationCompletionJob, error) {
	var existing *RelationCompletionJob
	if v, ok := relationCompletionJobs.Load(kbID); ok {
		existing, _ = v.(*RelationCompletionJob)
	}
	if existing != nil && existing.Status == "running" {
		return nil, fmt.Errorf("relation completion already running for this knowledge base")
	}
	job := &RelationCompletionJob{
		ID:        util.GetUUID(),
		KbID:      kbID,
		Status:    "running",
		StartedAt: time.Now(),
	}
	job.cancel = func() {} // replaced by the caller's cancel
	relationCompletionJobs.Store(kbID, job)
	return job, nil
}

func getRelationCompletionJob(kbID string) *RelationCompletionJob {
	if v, ok := relationCompletionJobs.Load(kbID); ok {
		job, _ := v.(*RelationCompletionJob)
		return job
	}
	return nil
}

// log appends a timestamped line; the ring keeps the last 200 so a
// long run cannot grow the payload unbounded.
func (j *RelationCompletionJob) log(format string, args ...any) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	line := time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...)
	j.Logs = append(j.Logs, line)
	if len(j.Logs) > 200 {
		j.Logs = j.Logs[len(j.Logs)-200:]
	}
}

func (j *RelationCompletionJob) cancelled() bool {
	return j != nil && j.Status == "cancelled"
}

// Cancel marks a running job cancelled and trips its context.
func (j *RelationCompletionJob) Cancel() {
	if j == nil || j.Status != "running" {
		return
	}
	j.mu.Lock()
	now := time.Now()
	j.Status = "cancelled"
	j.FinishedAt = &now
	j.mu.Unlock()
	if j.cancel != nil {
		j.cancel()
	}
	j.log("已取消")
}

func (j *RelationCompletionJob) finish(status string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	now := time.Now()
	j.Status = status
	j.FinishedAt = &now
	j.mu.Unlock()
}

/* ---------------- console endpoints ---------------- */

// GET /wiki/kb/:id/_complete_relations — the current or last completion job.
func (h *APIHandler) relationCompletionStatus(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	job := getRelationCompletionJob(ps.ByName("id"))
	if job == nil {
		h.WriteOKJSON(w, util.MapStr{"status": "idle"})
		return
	}
	h.WriteOKJSON(w, job)
}

// POST /wiki/kb/:id/_complete_relations/_cancel — trips a running job.
func (h *APIHandler) cancelRelationCompletion(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	job := getRelationCompletionJob(ps.ByName("id"))
	if job == nil || job.Status != "running" {
		h.WriteOKJSON(w, util.MapStr{"cancelled": false, "reason": "no running relation completion"})
		return
	}
	job.Cancel()
	h.WriteOKJSON(w, util.MapStr{"cancelled": true})
}
