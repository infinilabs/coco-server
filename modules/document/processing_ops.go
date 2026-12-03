/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package document

import (
	"context"
	"net/http"
	"strings"
	"time"

	connectorcommon "infini.sh/coco/modules/common"

	log "github.com/cihub/seelog"
	"infini.sh/coco/core"
	httprouter "infini.sh/framework/core/api/router"
	"infini.sh/framework/core/elastic"
	"infini.sh/framework/core/kv"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/core/queue"
	"infini.sh/framework/core/util"
)

// Processing task management (W13a ops face): the ingestion pipeline now
// stamps a lifecycle on every document (W1) — this surface turns those
// stamps into an operable task list. One endpoint answers "what is
// in-flight, what failed and why", one button retries the failures, and
// the sync-status view says when every datasource last pulled.

const (
	processingFailedListSize = 50
	dispatcherLastAccessKV   = "/datasource/lastAccessTime"
	connectorCursorKV        = "/datasource/increment/lastModifiedTime"

	// outputQueueName is the enriched-documents queue the process_documents
	// pipeline drains into (coco.yml merge_documents input). No Go constant
	// exists for it — the pipeline config owns the name.
	outputQueueName = "documents_processed"
)

// processingOverviewHandler reports the lifecycle distribution plus the
// most recent failures with their reasons: GET /search/ops/processing
// ?datasource= optional scope.
func (h *APIHandler) processingOverviewHandler(w http.ResponseWriter, req *http.Request, _ httprouter.Params) {
	ctx := req.Context()
	datasource := strings.TrimSpace(req.URL.Query().Get("datasource"))

	statuses := util.MapStr{
		"indexing":  int64(0),
		"completed": int64(0),
		"failed":    int64(0),
		"legacy":    int64(0), // written before W1: no status stamp
	}
	if agg := documentStatusDistribution(ctx, datasource); agg != nil {
		var bucketSum int64
		for k, v := range agg {
			if _, known := statuses[k]; known {
				statuses[k] = v
			}
			bucketSum += v
		}
		// empty status is omitempty'd out of the document entirely — no
		// aggregation bucket can ever see it; legacy is the arithmetic
		// remainder (total minus the stamped buckets), backend-agnostic
		if total := countDocs(ctx, datasource, nil); total > bucketSum {
			statuses["legacy"] = total - bucketSum
		}
	}

	failed := failedDocuments(ctx, datasource, processingFailedListSize)
	failedList := make([]util.MapStr, 0, len(failed))
	for i := range failed {
		failedList = append(failedList, util.MapStr{
			"id":           failed[i].ID,
			"title":        failed[i].Title,
			"datasource":   failed[i].Source.Name,
			"error":        failed[i].ErrorMessage,
			"updated":      failed[i].Updated,
			"reprocessurl": "/document/" + failed[i].ID + "/_reprocess?force=true",
		})
	}

	// in-flight: documents the latest collect run pushed into the enrich
	// queue that have not reached a terminal status yet. Connector sources
	// never persist the indexing intermediate state — they only land in the
	// document index once enrichment finishes — so the status distribution
	// alone reads 0 while the enrich queue is busy (progress bar pinned
	// green). This closes that gap from the sync-run journal's Documents
	// counter (RecordSyncBatch bumps it per collected document, before the
	// skip gate, so a fingerprint-skipped doc — already completed — cancels
	// out of the subtraction naturally).
	//
	// The estimate is only valid while the run is ACTIVE: a running collect
	// has documents streaming in ahead of the enrich queue; a just-finished
	// run may still be draining its enrich backlog. Once the run is long
	// finished and its enrich queue empty, the collected−terminal gap is a
	// permanent residue (dedup, empty-drop, silent enrich loss) — the count
	// never equals the landed rows — and must read 0, not a phantom "queued"
	// that can never drain (e.g. a manual-source run recorded 36 collected
	// but only 35 landed, forever showing "queued 1").
	inFlight := int64(0)
	if datasource != "" {
		if run := activeSyncRun(datasource); run != nil {
			if collected := int64(run.Documents); collected > 0 {
				done := statuses["completed"].(int64) + statuses["failed"].(int64) + statuses["indexing"].(int64)
				if collected > done {
					inFlight = collected - done
				}
			}
		}
	}

	h.WriteOKJSON(w, util.MapStr{
		"statuses":   statuses,
		"in_flight":  inFlight,
		"failed":     failedList,
		"failed_top": len(failedList),
		"live":       liveIngestionSignals(ctx),
	})
}

// liveIngestionSignals is the real-time half of the overview: how much work
// is sitting in the ingestion queues right now, and how long the oldest
// in-flight document has been waiting (a stuck-pipeline indicator).
func liveIngestionSignals(ctx context.Context) util.MapStr {
	return util.MapStr{
		"queues": util.MapStr{
			"indexing_documents":    queueDepth(connectorcommon.IndexingQueueName),
			"documents_processed":   queueDepth(outputQueueName),
			"attachment_processing": queueDepth(core.AttachmentProcessingQueue),
		},
		"oldest_indexing": oldestIndexingUpdated(ctx),
	}
}

// queueDepth is best-effort: a queue whose config or handler isn't up yet
// (fresh boot, unit tests) reads as empty instead of failing the overview —
// the framework lookup and Depth both panic on unregistered queues.
func queueDepth(name string) (depth int64) {
	defer func() {
		if recover() != nil {
			depth = 0
		}
	}()
	cfg, ok := queue.SmartGetConfig(name)
	if !ok || cfg == nil {
		return 0
	}
	return queue.Depth(cfg)
}

// inFlightWindow is how long after a run records its finish we still credit
// its collected−terminal gap as genuinely in-flight. Enrichment drains
// asynchronously after the collect pipeline ends, so a just-finished run can
// legitimately still have documents working through the queue. Past this
// window the queue has drained and any remaining gap is residue, not work.
const inFlightWindow = 2 * time.Hour

// activeSyncRun returns the journal run only when its in-flight estimate is
// meaningful — running, or finished within inFlightWindow (enrich backlog
// still draining). A long-finished run returns nil so the overview does not
// pin a phantom "queued" count from a permanent collected-vs-landed residue.
func activeSyncRun(datasource string) (run *connectorcommon.SyncRun) {
	defer func() {
		if recover() != nil {
			run = nil
		}
	}()
	r, err := connectorcommon.ReadSyncRun(datasource)
	if err != nil || r == nil {
		return nil
	}
	switch r.State {
	case connectorcommon.SyncRunRunning:
		return r
	case connectorcommon.SyncRunCompleted:
		if r.FinishedAt > 0 && time.Since(time.UnixMilli(r.FinishedAt)) < inFlightWindow {
			return r
		}
	}
	return nil
}

// oldestIndexingUpdated returns the `updated` stamp of the earliest indexing
// document — a backlog draining normally keeps this fresh; a timestamp hours
// old means something is stuck. Empty when nothing is in flight.
func oldestIndexingUpdated(ctx context.Context) string {
	octx := orm.NewContextWithParent(ctx)
	octx.DirectReadAccess()
	orm.WithModel(octx, &core.Document{})
	builder := orm.NewQuery().From(0).Size(1).
		Filter(orm.TermQuery("status", core.DocumentStatusIndexing)).
		SortBy(orm.Sort{Field: "updated", SortType: orm.ASC})
	res, err := orm.SearchV2(octx, builder)
	if err != nil {
		return ""
	}
	hits, _, err := elastic.DecodeHits[core.Document](res)
	if err != nil || len(hits) == 0 {
		return ""
	}
	if hits[0].Updated == nil {
		return ""
	}
	return hits[0].Updated.Format(time.RFC3339)
}

// documentStatusDistribution aggregates the status field (empty bucket
// carries the legacy count separately).
func documentStatusDistribution(ctx context.Context, datasource string) map[string]int64 {
	octx := orm.NewContextWithParent(ctx)
	octx.DirectReadAccess()
	orm.WithModel(octx, &core.Document{})
	builder := orm.NewQuery().Size(0).AddAgg("status", &orm.TermsAggregation{Field: "status", Size: 10})
	if datasource != "" {
		builder.Filter(orm.TermQuery("source.id", datasource))
	}
	res, err := orm.Aggregate(octx, builder)
	if err != nil || res == nil {
		return nil
	}
	out := map[string]int64{}
	if node := res.Aggs["status"]; node != nil {
		for _, b := range node.Buckets {
			out[b.Key] = b.DocCount
		}
	}
	return out
}

// DatasourceDocCounts returns document counts per datasource id (one terms
// aggregation over the whole document index). Exported for the datasource
// search API, which stamps each row with its live document_count. Best
// effort: any aggregation failure returns nil (callers render zero).
func DatasourceDocCounts(ctx context.Context) map[string]int64 {
	octx := orm.NewContextWithParent(ctx)
	octx.DirectReadAccess()
	orm.WithModel(octx, &core.Document{})
	builder := orm.NewQuery().Size(0).AddAgg("by_source", &orm.TermsAggregation{Field: "source.id", Size: 1000})
	res, err := orm.Aggregate(octx, builder)
	if err != nil {
		log.Warnf("failed to aggregate datasource document counts: %v", err)
		return nil
	}
	if res == nil {
		return nil
	}
	out := map[string]int64{}
	if node := res.Aggs["by_source"]; node != nil {
		for _, b := range node.Buckets {
			out[b.Key] = b.DocCount
		}
	}
	return out
}

// failedDocuments lists the most recent failed documents with reasons.
func failedDocuments(ctx context.Context, datasource string, size int) []core.Document {
	octx := orm.NewContextWithParent(ctx)
	octx.DirectReadAccess()
	orm.WithModel(octx, &core.Document{})
	builder := orm.NewQuery().From(0).Size(size).
		Filter(orm.TermQuery("status", core.DocumentStatusFailed))
	if datasource != "" {
		builder.Filter(orm.TermQuery("source.id", datasource))
	}
	res, err := orm.SearchV2(octx, builder)
	if err != nil {
		return nil
	}
	hits, _, err := elastic.DecodeHits[core.Document](res)
	if err != nil {
		return nil
	}
	return hits
}

// retryFailedHandler reprocesses every failed document:
// POST /document/_retry_failed {datasource?: "ds"} — the W1 reset+enqueue
// for each, same semantics as the single-doc _reprocess (failed documents
// always rerun, no fingerprint guard applies).
func (h *APIHandler) retryFailedHandler(w http.ResponseWriter, req *http.Request, _ httprouter.Params) {
	body := util.MapStr{}
	_ = h.DecodeJSON(req, &body)
	datasource, _ := body["datasource"].(string)

	ctx := orm.NewContextWithParent(req.Context())
	ctx.DirectAccess()
	orm.WithModel(ctx, &core.Document{})

	builder := orm.NewQuery().From(0).Size(reprocessBatchCap).
		Filter(orm.TermQuery("status", core.DocumentStatusFailed))
	if datasource != "" {
		builder.Filter(orm.TermQuery("source.id", datasource))
	}
	res, err := orm.SearchV2(ctx, builder)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	docs, _, err := elastic.DecodeHits[core.Document](res)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	retried, still := 0, 0
	for i := range docs {
		doc := docs[i]
		doc.Chunks = nil
		doc.Summary = ""
		doc.AiInsights = core.AiInsights{}
		doc.Status = core.DocumentStatusIndexing
		doc.ErrorMessage = ""
		ctx.Refresh = orm.WaitForRefresh
		if err := orm.Save(ctx, &doc); err != nil {
			log.Warnf("failed to reset document [%s] for retry: %v", doc.ID, err)
			still++
			continue
		}
		if err := enqueueForIndexing(&doc); err != nil {
			log.Warnf("failed to enqueue document [%s] for retry: %v", doc.ID, err)
			still++
			continue
		}
		retried++
	}

	h.WriteOKJSON(w, util.MapStr{
		"result":       "ok",
		"failed_seen":  len(docs),
		"retried":      retried,
		"still_failed": still,
		"truncated":    len(docs) >= reprocessBatchCap,
	})
}

// syncStatusHandler reports per-datasource ingestion state:
// GET /datasource/_sync_status — sync config, the dispatcher's last tick
// and the connector's incremental cursor. The kv stamps are raw strings
// (timestamps or API cursors), surfaced verbatim.
func (h *APIHandler) syncStatusHandler(w http.ResponseWriter, req *http.Request, _ httprouter.Params) {
	ctx := orm.NewContextWithParent(req.Context())
	ctx.DirectReadAccess()
	orm.WithModel(ctx, &core.DataSource{})

	// NOTE: do NOT filter `must_not type=connector` here — connector-backed
	// datasources legitimately carry type=connector (createDatasource), so
	// that filter excludes every real datasource and the UI shows "never
	// ran" for all of them. Connectors themselves live in their own index.
	builder := orm.NewQuery().Size(500).
		SortBy(orm.Sort{Field: "name", SortType: orm.ASC})
	res, err := orm.SearchV2(ctx, builder)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sources, _, err := elastic.DecodeHits[core.DataSource](res)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	items := make([]util.MapStr, 0, len(sources))
	for i := range sources {
		ds := &sources[i]
		item := util.MapStr{
			"id":               ds.ID,
			"name":             ds.Name,
			"type":             ds.Type,
			"enabled":          ds.Enabled,
			"sync_enabled":     ds.SyncConfig.Enabled,
			"sync_strategy":    ds.SyncConfig.EffectiveStrategy(),
			"sync_interval":    ds.SyncConfig.Interval,
			"last_dispatch":    formatLastDispatch(kvString(dispatcherLastAccessKV, ds.ID)),
			"increment_cursor": kvString(connectorCursorKV, ds.ID),
		}
		// sync run journal (W8): last run's state + progress; a running
		// record untouched for 30+ minutes reads as stale (crash evidence,
		// kept verbatim until the next run supersedes it)
		if run, rerr := connectorcommon.ReadSyncRun(ds.ID); rerr == nil && run != nil {
			item["run"] = util.MapStr{
				"run_id":      run.RunID,
				"state":       run.State,
				"started_at":  run.StartedAt,
				"updated_at":  run.UpdatedAt,
				"finished_at": run.FinishedAt,
				"batches":     run.Batches,
				"documents":   run.Documents,
				"stale":       connectorcommon.SyncRunStale(run, syncRunStaleAfter),
				"reconcile":   run.Reconcile,
			}
		}
		items = append(items, item)
	}
	h.WriteOKJSON(w, util.MapStr{"items": items, "total": len(items)})
}

// markDeletedAtSourceHandler is the human confirmation path for a withheld
// mass-deletion: POST /datasource/:id/_reconcile/mark_deleted. It reads the
// pending missing document IDs from the last reconcile journal record and
// marks them source_deleted. Only the mass-deletion withhold carries a
// missing set (empty-source skips reconciliation entirely, and the normal
// path marks immediately), so anything else is a no-op/conflict.
func (h *APIHandler) markDeletedAtSourceHandler(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	dsID := ps.ByName("id")
	if dsID == "" {
		h.WriteError(w, "missing datasource id", http.StatusBadRequest)
		return
	}

	run, err := connectorcommon.ReadSyncRun(dsID)
	if err != nil || run == nil || run.Reconcile == nil {
		h.WriteError(w, "no deletion reconciliation recorded for this datasource", http.StatusNotFound)
		return
	}
	if run.Reconcile.Warning != connectorcommon.ReconcileWarningMassDeletion {
		h.WriteError(w, "no withheld mass-deletion to confirm", http.StatusConflict)
		return
	}
	if len(run.Reconcile.MissingIDs) == 0 {
		h.WriteError(w, "no pending missing documents", http.StatusConflict)
		return
	}

	requested := len(run.Reconcile.MissingIDs)
	marked, err := connectorcommon.MarkDeletedAtSource(dsID, run.Reconcile.MissingIDs)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	h.WriteOKJSON(w, util.MapStr{"marked": marked, "requested": requested})
}

// syncRunStaleAfter is the crash-evidence window: a running record
// untouched this long is almost certainly a dead run (the dispatcher's
// pipeline timeout is minutes; this leaves headroom).
const syncRunStaleAfter = 30 * time.Minute

func toInt64(v interface{}) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

func kvString(bucket, key string) string {
	v, err := kv.GetValue(bucket, []byte(key))
	if err != nil || len(v) == 0 {
		return ""
	}
	return string(v)
}

// formatLastDispatch re-tags the dispatcher's naive timestamp for the API.
// The dispatcher stores "2006-01-02 15:04:05" in SERVER-local time (see
// util.FormatTimeWithLocalTZ in the dispatcher tracker); returned verbatim,
// browsers parse it as BROWSER-local — a UTC server and a GMT+8 client
// disagreed by the whole offset on the "last dispatch" display. Re-emitting
// it as RFC3339 carries the server's explicit offset; unparseable values
// (legacy or foreign formats) pass through untouched. The KV value itself
// is unchanged — the dispatcher's own interval math reads it back with the
// same server-local parse.
func formatLastDispatch(s string) string {
	if s == "" {
		return s
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		return s
	}
	return t.Format(time.RFC3339)
}
