/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package common

import (
	"fmt"
	"time"

	"infini.sh/coco/core"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/core/util"

	log "github.com/cihub/seelog"
)

// Deletion reconciliation (soft tombstones): after a FULL collect run
// closes, compare the document IDs the connector observed against the
// documents present in the engine for that datasource. Engine documents
// absent from the source listing were deleted at the source — they are
// MARKED (source_deleted=true, source_deleted_at=now) rather than removed.
// The copies stay searchable; the datasource document list surfaces the
// flag as a badge so a human decides whether to delete (which then fans
// out through the normal deletion path incl. W11 stale marking). Marks
// clear automatically once the source lists the document again.
//
// Safety rails:
//   - only datasources whose connector performs a full source listing each
//     run (fullScanConnectors) participate — cursor/watermark incremental
//     runs observe a PARTIAL source and must never reconcile;
//   - an empty seen set (connector listed nothing) skips reconciliation:
//     this is the empty-API-response protection against mass false deletes;
//   - when more than markRatioCap of the engine documents are missing in
//     one run, marking is downgraded to log-only: a source outage or API
//     glitch must not tombstone a whole dataset; clearing still runs;
//   - engine listing failures skip the run silently.

// fullScanConnectors lists connector IDs whose collect phase always walks
// the complete source listing, so the seen-ID set is complete for deletion
// detection. Cursor-based and watermark-based connectors are excluded.
var fullScanConnectors = map[string]bool{
	"box":           true,
	"dropbox":       true,
	"google_drive":  true,
	"s3":            true,
	"network_drive": true,
	"local_fs":      true,
}

// markRatioCap bounds tombstone marking per run: when the missing share of
// engine documents exceeds it, the run logs the candidates but marks
// nothing — consistent with the empty-seen protection, just graduated.
const markRatioCap = 0.30

// ShouldReconcile reports whether a closed run of this datasource is
// eligible for deletion reconciliation.
func ShouldReconcile(ds *core.DataSource) bool {
	return ds != nil && fullScanConnectors[ds.Connector.ConnectorID]
}

// ReconcileDeletedDocs applies source-deletion tombstones: documents the
// engine has but the source listing no longer shows get the
// source_deleted flag; previously flagged documents that reappeared get
// it cleared. Returns (seenCount, markedCount, clearedCount).
func ReconcileDeletedDocs(ds *core.DataSource, seenIDs map[string]struct{}) (seenCount, markedCount, clearedCount int) {
	// ReconcileResult is persisted to the sync-run journal on every exit
	// path so the UI can surface the safety-rail fires (empty source /
	// mass-deletion withhold) instead of the reconciliation being a silent
	// log-only affair.
	result := &ReconcileResult{At: time.Now().UnixMilli()}
	if ds != nil {
		defer func() { writeReconcileResult(ds.ID, result) }()
	}

	if ds == nil || len(seenIDs) == 0 {
		// Empty source: the connector observed nothing. This is ambiguous —
		// it can mean the source was genuinely emptied OR an API failure /
		// permission error / connector glitch. We never tombstone on empty,
		// but we surface the observation so a human can decide.
		result.Warning = ReconcileWarningEmptySource
		if ds != nil {
			log.Warnf("reconcile: datasource [%s(%s)] observed an empty source — possible API failure, permission error or connector glitch (or a real full deletion); no tombstones written", ds.Name, ds.ID)
		}
		return 0, 0, 0
	}
	seenCount = len(seenIDs)
	result.Seen = seenCount

	// id → currently tombstoned; presence in the map = presence in engine
	marked, err := listEngineDocMarks(ds.ID)
	if err != nil {
		log.Errorf("reconcile: failed to list engine documents for datasource [%s(%s)]: %v — skipped", ds.Name, ds.ID, err)
		return seenCount, 0, 0
	}
	engineCount := len(marked)
	result.Engine = engineCount

	var missing []string
	for id, deleted := range marked {
		// already-tombstoned docs are a known deletion, not a newly missing
		// one — skip them so a human-confirmed deletion does not re-trigger
		// the mass-deletion rail on every subsequent sync
		if _, ok := seenIDs[id]; !ok && !deleted {
			missing = append(missing, id)
		}
	}
	missingCount := len(missing)
	result.Missing = missingCount

	// clear first: reappearance always un-tombstones, even under the cap
	for id, deleted := range marked {
		if _, seen := seenIDs[id]; seen && deleted {
			doc := core.Document{}
			doc.ID = id
			if err := patchDocTombstone(&doc, false); err != nil {
				log.Warnf("reconcile: failed to clear source_deleted on document [%s]: %v", id, err)
				continue
			}
			clearedCount++
		}
	}
	result.Cleared = clearedCount
	if clearedCount > 0 {
		log.Infof("reconcile: datasource [%s(%s)] cleared source_deleted on %d reappeared document(s)", ds.Name, ds.ID, clearedCount)
	}

	if missingCount == 0 {
		log.Debugf("reconcile: datasource [%s(%s)] no deletions detected (source: %d, engine: %d)", ds.Name, ds.ID, seenCount, engineCount)
		return seenCount, markedCount, clearedCount
	}

	// graduated mass-deletion guard: report only when too much vanished
	if engineCount > 0 && float64(missingCount)/float64(engineCount) > markRatioCap {
		result.Warning = ReconcileWarningMassDeletion
		// retain the full missing set so a human can confirm the deletion
		// via MarkDeletedAtSource (the normal path marks them immediately,
		// so this is only ever populated under the withhold rail)
		result.MissingIDs = missing
		// cap the ID sample so a mass-deletion event cannot flood the log
		const sampleCap = 20
		sample := missing
		if len(sample) > sampleCap {
			sample = sample[:sampleCap]
		}
		log.Warnf("reconcile: datasource [%s(%s)] %d of %d engine docs missing at source (over %.0f%% cap) — tombstones withheld, review required. candidates: %v%s",
			ds.Name, ds.ID, missingCount, engineCount, markRatioCap*100, sample,
			map[bool]string{true: fmt.Sprintf(" … (+%d more)", missingCount-sampleCap), false: ""}[missingCount > sampleCap])
		return seenCount, markedCount, clearedCount
	}

	now := time.Now().Format(time.RFC3339)
	for _, id := range missing {
		doc := core.Document{}
		doc.ID = id
		if err := patchDocTombstone(&doc, true, now); err != nil {
			log.Warnf("reconcile: failed to mark source_deleted on document [%s]: %v", id, err)
			continue
		}
		markedCount++
	}
	result.Marked = markedCount
	log.Infof("reconcile: datasource [%s(%s)] marked %d/%d missing document(s) as source_deleted (source: %d, engine: %d)",
		ds.Name, ds.ID, markedCount, missingCount, seenCount, engineCount)

	return seenCount, markedCount, clearedCount
}

// writeReconcileResult persists a reconciliation outcome onto the
// datasource's sync-run journal (read-modify-write). Reconcile runs
// asynchronously after CloseSyncRunIfIdle already marked the run completed,
// so this only attaches the result to the existing record; a missing record
// (never run / kv failure) is a no-op.
func writeReconcileResult(datasourceID string, r *ReconcileResult) {
	run, err := ReadSyncRun(datasourceID)
	if err != nil || run == nil {
		return
	}
	run.Reconcile = r
	_ = writeSyncRun(datasourceID, run)
}

// MarkDeletedAtSource is the human confirmation path for a withheld
// mass-deletion: it applies source_deleted tombstones to the given document
// IDs and clears the pending warning on the journal so the UI drops the
// "confirm" affordance. Returns the number actually marked.
//
// It is the deliberate complement to the two safety rails: when the
// reconciler withholds marking (empty source / mass-deletion), the decision
// "is this a real deletion or a source outage" belongs to a human. This
// function is that decision's write path — safe because the tombstone is
// reversible (reappearance clears it) and idempotent (marking an already
// marked document is a no-op delta).
func MarkDeletedAtSource(datasourceID string, docIDs []string) (int, error) {
	if len(docIDs) == 0 {
		return 0, nil
	}
	now := time.Now().Format(time.RFC3339)
	marked := 0
	for _, id := range docIDs {
		if id == "" {
			continue
		}
		doc := core.Document{}
		doc.ID = id
		if err := patchDocTombstone(&doc, true, now); err != nil {
			log.Warnf("reconcile: failed to mark source_deleted on document [%s]: %v", id, err)
			continue
		}
		marked++
	}

	// Resolve the withheld warning: the human decision has been made, so the
	// status surface drops the "confirm" affordance AND the pending-deletion
	// notice entirely (the success toast already told the user how many were
	// marked). Marked is intentionally left at 0 — it means "auto-marked this
	// sync run", and a manual confirmation is not an automatic mark.
	if run, err := ReadSyncRun(datasourceID); err == nil && run != nil && run.Reconcile != nil {
		run.Reconcile.Warning = ""
		run.Reconcile.Missing = 0
		run.Reconcile.MissingIDs = nil
		run.Reconcile.Marked = 0
		run.Reconcile.At = time.Now().UnixMilli()
		_ = writeSyncRun(datasourceID, run)
	}
	return marked, nil
}

// patchDocTombstone writes the source_deleted delta as a partial update —
// a full overwrite would race with concurrent enrichment writes on the
// same document. With marked=false the timestamp is cleared too. The
// reconciler runs in a background goroutine without a session user, so
// the write bypasses the security ownership hook (DirectWrite...), same
// as the other system-level jobs.
func patchDocTombstone(doc *core.Document, marked bool, markedAt ...string) error {
	ctx := orm.NewContext()
	// both flags: the update hook checks DirectWrite..., but saveOrUpdate
	// also fetches the previous object (OpGet) with the same context,
	// which checks DirectRead... — missing either panics in the hook
	ctx.DirectAccess()
	delta := util.MapStr{"source_deleted": marked}
	if marked && len(markedAt) > 0 {
		delta["source_deleted_at"] = markedAt[0]
	} else {
		delta["source_deleted_at"] = ""
	}
	return orm.UpdatePartialFields(ctx, doc, delta)
}

// listEngineDocMarks pages through all documents of one datasource and
// returns id → whether the document currently carries the source_deleted
// tombstone. Presence in the result = presence in the engine.
func listEngineDocMarks(datasourceID string) (map[string]bool, error) {
	marks := map[string]bool{}
	const pageSize = 1000
	for from := 0; ; from += pageSize {
		q := orm.Query{}
		q.From = from
		q.Size = pageSize
		q.Filter = &orm.Cond{
			BoolType:  orm.Filter,
			QueryType: orm.QueryTerms,
			Field:     "source.id",
			Value:     []interface{}{datasourceID},
		}

		var results []core.Document
		err, _ := orm.SearchWithJSONMapper(&results, &q)
		if err != nil {
			return nil, err
		}

		for i := range results {
			if results[i].ID != "" {
				marks[results[i].ID] = results[i].SourceDeleted
			}
		}
		if len(results) < pageSize {
			break
		}
	}
	return marks, nil
}
