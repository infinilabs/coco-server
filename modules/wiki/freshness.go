/* Copyright © INFINI Ltd. All rights reserved.
 * Web: https://infinilabs.com
 * Email: hello#infini.ltd */

package wiki

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	log "github.com/cihub/seelog"
	"github.com/tmc/langchaingo/llms"

	"infini.sh/coco/core"
	"infini.sh/framework/core/elastic"
	"infini.sh/framework/core/kv"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/core/task"
	"infini.sh/framework/core/util"
)

// Freshness loop (design doc §5.3, stage C5): a scheduled task watches the
// documents under each KB's bound datasources, and when a document that an
// article cites has changed, regenerates the page in single-page mode and
// records an auto-updated version for review — live content is never
// overwritten without a human accepting it.

const (
	freshnessTaskID            = "wiki-freshness-check"
	freshnessKVBucket          = "wiki-freshness"
	freshnessWatermarkKey      = "watermark"
	freshnessDefaultInterval   = "1h"
	freshnessDefaultLookback   = time.Hour
	freshnessMaxChangedDocs    = 500
	freshnessMaxArticlesPerRun = 50
)

func init() {
	registerFreshnessTask()
}

func registerFreshnessTask() {
	interval := strings.TrimSpace(os.Getenv("WIKI_FRESHNESS_INTERVAL"))
	switch strings.ToLower(interval) {
	case "":
		interval = freshnessDefaultInterval
	case "off", "disabled", "0":
		return
	}
	task.RegisterScheduleTask(task.ScheduleTask{
		ID:          freshnessTaskID,
		Group:       "wiki",
		Description: "Wiki freshness loop: regenerate pages whose cited source documents changed (design doc 5.3)",
		Interval:    interval,
		Singleton:   true,
		Task:        freshnessCheck,
	})
}

// freshnessLLM resolves the model used for regeneration; package var so
// tests can stub it.
var freshnessLLM = func() (llms.Model, error) {
	return resolveLanguageLLM("", "")
}

func freshnessCheck(ctx context.Context) {
	llm, err := freshnessLLM()
	if err != nil {
		// no model configured: nothing we can regenerate, retry next cycle
		log.Warnf("wiki: freshness check skipped, %v", err)
		return
	}

	since := readFreshnessWatermark()
	sweep := freshnessSweep(ctx, llm, since)
	log.Infof("wiki: freshness check found %d changed documents, regenerated %d pages, skipped %d (source material unchanged), notified %d",
		sweep.changedDocs, sweep.regenerated, sweep.skippedUnchanged, sweep.notified)

	writeFreshnessWatermark(sweep.highWater)
}

type freshnessStats struct {
	changedDocs      int
	regenerated      int
	skippedUnchanged int
	notified         int
	highWater        time.Time
}

// freshnessSweep is the testable core of the loop: it walks changed
// documents since the watermark, maps them onto citing articles via the
// KB's datasources and each article's SourceReferences, and regenerates
// the hits as auto-updated versions.
func freshnessSweep(ctx context.Context, llm llms.Model, since time.Time) freshnessStats {
	stats := freshnessStats{highWater: time.Now()}

	changed := findDocumentsUpdatedSince(ctx, since, freshnessMaxChangedDocs)
	stats.changedDocs = len(changed)
	if len(changed) == 0 {
		return stats
	}
	for _, doc := range changed {
		if doc.Updated != nil && doc.Updated.After(stats.highWater) {
			stats.highWater = *doc.Updated
		}
	}

	kbs := knowledgeBasesWithDatasources(ctx)
	processed := 0
	for i := range kbs {
		if processed >= freshnessMaxArticlesPerRun {
			break
		}
		kb := &kbs[i]
		kbChanged := documentsForDatasources(changed, kb.DatasourceIDs)
		if len(kbChanged) == 0 {
			continue
		}
		kbRegenerated := 0
		articles := citingArticles(ctx, kb.ID, changedIDs(kbChanged))
		for j := range articles {
			if processed >= freshnessMaxArticlesPerRun {
				break
			}
			article := &articles[j]

			// source-material fingerprint guard: some connectors re-stamp
			// every document's `updated` on each sync even when the content
			// is byte-identical, so the watermark alone keeps "finding"
			// unchanged sources every run — each hit used to cost a full
			// LLM regeneration plus a pending-review snapshot. Compare the
			// material this article would regenerate from against the last
			// regeneration's fingerprint and skip when identical.
			docs := mergeArticleDocs(ctx, article, kbChanged)
			// the fingerprint tracks ONLY the cited corpus (articleCitedDocs),
			// not the KB's other changed documents — those are extra
			// regeneration context and must not move the fingerprint, or a
			// re-stamped `updated` on unchanged cited content would keep
			// missing the fp stamped at compile time.
			fp := mergedDocsFingerprint(articleCitedDocs(ctx, article))
			if fp != "" && fp == readArticleSourceFingerprint(article.ID) {
				log.Debugf("wiki: freshness skip %q, source material unchanged", article.Title)
				processed++
				stats.skippedUnchanged++
				continue
			}

			if err := regenerateStaleArticle(ctx, llm, article, docs, kb.GenerationLanguage); err != nil {
				log.Warnf("wiki: freshness regeneration of %q failed: %v", article.Title, err)
				continue
			}
			if fp != "" {
				writeArticleSourceFingerprint(article.ID, fp)
			}
			processed++
			stats.regenerated++
			kbRegenerated++
			notifyOwner(article.GetOwnerID(), "article", article.ID, "auto-updated",
				fmt.Sprintf("Sources of %q changed; an auto-updated draft version is awaiting review", article.Title))
			stats.notified++
		}
		// the sweep was a black box until now: a KB whose pages were
		// regenerated gets one evolution entry per run, so the 进化 tab
		// shows what freshness did without server logs. Runs that changed
		// nothing stay silent — no log spam on quiet intervals.
		if kbRegenerated > 0 {
			AppendEvolutionEntry(orm.NewContextWithParent(ctx), kb.ID, core.WikiEvolutionFreshness, "freshness-sweep", "kb", kb.ID,
				fmt.Sprintf("新鲜度巡检：%d 篇来源文档更新，重生成 %d 页（草稿待审）", len(kbChanged), kbRegenerated),
				map[string]interface{}{
					"changed_docs": len(kbChanged),
					"regenerated":  kbRegenerated,
				})
		}
	}
	return stats
}

// findDocumentsUpdatedSince returns recently changed documents, freshest
// first, filtered client-side to `since` (portable across backends, no
// range query needed).
func findDocumentsUpdatedSince(ctx context.Context, since time.Time, limit int) []core.Document {
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.Document{})

	builder := orm.NewQuery().Size(limit).
		SortBy(orm.Sort{Field: "updated", SortType: orm.DESC})
	res, err := orm.SearchV2(ormCtx, builder)
	if err != nil {
		log.Warnf("wiki: freshness document scan failed: %v", err)
		return nil
	}
	docs, _, err := elastic.DecodeHits[core.Document](res)
	if err != nil {
		log.Warnf("wiki: freshness document decode failed: %v", err)
		return nil
	}
	out := docs[:0]
	for _, doc := range docs {
		if doc.Updated != nil && doc.Updated.After(since) {
			out = append(out, doc)
		}
	}
	return out
}

// knowledgeBasesWithDatasources lists the KBs the sweep has to consider.
func knowledgeBasesWithDatasources(ctx context.Context) []core.WikiKnowledgeBase {
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiKnowledgeBase{})

	res, err := orm.SearchV2(ormCtx, orm.NewQuery().Size(1000))
	if err != nil {
		log.Warnf("wiki: freshness kb scan failed: %v", err)
		return nil
	}
	kbs, _, err := elastic.DecodeHits[core.WikiKnowledgeBase](res)
	if err != nil {
		return nil
	}
	out := kbs[:0]
	for _, kb := range kbs {
		if len(kb.DatasourceIDs) > 0 {
			out = append(out, kb)
		}
	}
	return out
}

// documentsForDatasources keeps only the changed docs bound to one KB.
func documentsForDatasources(docs []core.Document, datasourceIDs []string) []core.Document {
	out := make([]core.Document, 0, len(docs))
	for _, doc := range docs {
		if doc.Source.ID != "" && util.AnyInArrayEquals(datasourceIDs, doc.Source.ID) {
			out = append(out, doc)
		}
	}
	return out
}

func changedIDs(docs []core.Document) map[string]bool {
	ids := make(map[string]bool, len(docs))
	for _, doc := range docs {
		ids[doc.ID] = true
	}
	return ids
}

// citingArticles returns the reviewed/published articles of a KB whose
// SourceReference backlinks hit any of the changed documents. Sources are
// not indexed (enabled:false), so matching runs client-side — which also
// keeps the sqlite backend honest.
func citingArticles(ctx context.Context, kbID string, changed map[string]bool) []core.WikiArticle {
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiArticle{})

	builder := orm.NewQuery().Size(10000).
		Filter(orm.TermQuery("kb_id", kbID))
	res, err := orm.SearchV2(ormCtx, builder)
	if err != nil {
		log.Warnf("wiki: freshness article scan failed: %v", err)
		return nil
	}
	articles, _, err := elastic.DecodeHits[core.WikiArticle](res)
	if err != nil {
		return nil
	}
	return MatchArticlesToChangedDocs(articles, changed)
}

// MatchArticlesToChangedDocs filters reviewed/published articles down to
// those citing at least one changed document.
func MatchArticlesToChangedDocs(articles []core.WikiArticle, changed map[string]bool) []core.WikiArticle {
	out := make([]core.WikiArticle, 0, len(articles))
	for _, article := range articles {
		if article.Status != core.WikiArticleReviewed && article.Status != core.WikiArticlePublished {
			continue
		}
		for _, source := range article.Sources {
			if source.DocID != "" && changed[source.DocID] {
				out = append(out, article)
				break
			}
		}
	}
	return out
}

// articleCitedDocs resolves the documents an article cites (its
// SourceReferences) into their full documents. This is the material the
// page's content actually derives from — distinct from mergeArticleDocs,
// which additionally feeds the KB's other changed documents to the
// regeneration LLM as extra context.
func articleCitedDocs(ctx context.Context, article *core.WikiArticle) []core.Document {
	seen := map[string]bool{}
	ids := make([]string, 0, len(article.Sources))
	for _, source := range article.Sources {
		if source.DocID != "" && !seen[source.DocID] {
			seen[source.DocID] = true
			ids = append(ids, source.DocID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.Document{})
	builder := orm.NewQuery().Size(len(ids)).Filter(orm.TermsQuery("id", ids))
	res, err := orm.SearchV2(ormCtx, builder)
	if err != nil {
		return nil
	}
	docs, _, err := elastic.DecodeHits[core.Document](res)
	if err != nil {
		return nil
	}
	return docs
}

// stampArticleSourceFingerprint records the fingerprint of the material a
// page was just compiled/revised from, so the freshness loop can tell a
// genuinely changed source from a connector re-stamping `updated` on
// byte-identical content. Compile and revision landings MUST stamp — a
// freshly compiled page carries no fingerprint, so the first freshness pass
// after a re-stamp regenerates it needlessly and files stale/conflict noise.
func stampArticleSourceFingerprint(ctx context.Context, article *core.WikiArticle) {
	fp := mergedDocsFingerprint(articleCitedDocs(ctx, article))
	if fp == "" {
		return
	}
	writeArticleSourceFingerprint(article.ID, fp)
}

// mergeArticleDocs assembles the regeneration material: the article's own
// cited documents plus the changed documents of the KB it lives in.
func mergeArticleDocs(ctx context.Context, article *core.WikiArticle, kbChanged []core.Document) []core.Document {
	seen := map[string]bool{}
	docs := articleCitedDocs(ctx, article)
	for _, doc := range docs {
		seen[doc.ID] = true
	}
	for _, doc := range kbChanged {
		if !seen[doc.ID] {
			seen[doc.ID] = true
			docs = append(docs, doc)
		}
	}
	return docs
}

// regenerateStaleArticle runs the single-page mode of the §5.1 pipeline
// and records an auto-updated version. The live article content and its
// status are deliberately left alone: the output is a pending-review
// version, publishing stays human (D1).
func regenerateStaleArticle(ctx context.Context, llm llms.Model, article *core.WikiArticle, docs []core.Document, lang string) error {
	if len(docs) == 0 {
		return fmt.Errorf("no source documents to regenerate from")
	}
	opts := generationOptions{}
	opts.applyDefaults()
	// the KB-level language wins over the global generation setting
	if lang != "" {
		opts.Lang = lang
	}

	candidate := pageCandidate{
		Title:    article.Title,
		PageType: article.PageType,
	}
	if candidate.PageType == "" {
		candidate.PageType = core.WikiPageTypeConcept
	}
	for i := range docs {
		candidate.DocRefs = append(candidate.DocRefs, i+1)
	}

	usage := &llmUsage{}
	page, err := draftPage(ctx, llm, candidate, docs, opts, usage)
	if err != nil {
		return err
	}

	summary := fmt.Sprintf("sources changed: %d cited document(s), regenerated by freshness check; confidence %s",
		len(page.sources), page.confidence)
	return writeAutoUpdatedVersion(article, page.content, summary)
}

// writeAutoUpdatedVersion snapshots regenerated content without touching
// the live article (design doc §5.3).
func writeAutoUpdatedVersion(article *core.WikiArticle, content, summary string) error {
	ctx := orm.NewContext()
	ctx.DirectAccess()
	orm.WithModel(ctx, &core.WikiVersion{})

	v := &core.WikiVersion{
		ArticleID:     article.ID,
		Version:       nextVersionNumber(article.ID),
		ChangeType:    core.WikiChangeAutoUpdated,
		ChangeSummary: summary,
		Content:       content,
		CreatedBy:     article.GetOwnerID(),
	}
	if err := orm.Create(ctx, v); err != nil {
		return err
	}
	if v.Version >= versionHardCap {
		pruneOldVersions(article.ID)
	}
	return nil
}

/* ---------------- source-material fingerprint ---------------- */

// mergedDocsFingerprint hashes the exact material a regeneration would
// consume: document ids + full content, order-independent. Two sweeps
// seeing the same material must not regenerate twice.
func mergedDocsFingerprint(docs []core.Document) string {
	if len(docs) == 0 {
		return ""
	}
	contents := make(map[string]string, len(docs))
	ids := make([]string, 0, len(docs))
	for i := range docs {
		if docs[i].ID == "" {
			continue
		}
		ids = append(ids, docs[i].ID)
		contents[docs[i].ID] = docs[i].Content
	}
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids)
	h := sha256.New()
	for _, id := range ids {
		h.Write([]byte(id))
		h.Write([]byte{0})
		h.Write([]byte(contents[id]))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// readArticleSourceFingerprint returns the fingerprint stored at the last
// successful regeneration, or "" when never regenerated (or kv unavailable
// — a missing store degrades to always-regenerate, never to data loss).
func readArticleSourceFingerprint(articleID string) string {
	defer func() {
		if r := recover(); r != nil {
			log.Warnf("wiki: freshness fingerprint read unavailable, kv not ready: %v", r)
		}
	}()
	value, err := kv.GetValue(freshnessKVBucket, []byte("fp/"+articleID))
	if err != nil || len(value) == 0 {
		return ""
	}
	return string(value)
}

func writeArticleSourceFingerprint(articleID, fp string) {
	defer func() {
		if r := recover(); r != nil {
			log.Warnf("wiki: freshness fingerprint write skipped, kv unavailable: %v", r)
		}
	}()
	if err := kv.AddValue(freshnessKVBucket, []byte("fp/"+articleID), []byte(fp)); err != nil {
		log.Warnf("wiki: freshness fingerprint write failed for %s: %v", articleID, err)
	}
}

/* ---------------- watermark ---------------- */

// readFreshnessWatermark returns the last sweep time; the first run only
// looks back one interval so a fresh install doesn't regenerate history.
func readFreshnessWatermark() time.Time {
	value, err := kv.GetValue(freshnessKVBucket, []byte(freshnessWatermarkKey))
	if err != nil || len(value) == 0 {
		return time.Now().Add(-freshnessDefaultLookback)
	}
	var watermark time.Time
	if err := util.FromJSONBytes(value, &watermark); err != nil {
		return time.Now().Add(-freshnessDefaultLookback)
	}
	return watermark
}

func writeFreshnessWatermark(t time.Time) {
	if t.IsZero() {
		return
	}
	value, err := util.ToJSONBytes(t)
	if err != nil {
		return
	}
	// recover-guard: the kv handler is registered by the storage module at
	// boot; a missing handler must not take the task loop down
	defer func() {
		if r := recover(); r != nil {
			log.Warnf("wiki: freshness watermark write skipped, kv unavailable: %v", r)
		}
	}()
	if err := kv.AddValue(freshnessKVBucket, []byte(freshnessWatermarkKey), value); err != nil {
		log.Warnf("wiki: freshness watermark write failed: %v", err)
	}
}
