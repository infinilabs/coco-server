/* Copyright © INFINI Ltd. All rights reserved.
 * Web: https://infinilabs.com
 * Email: hello#infini.ltd */

package wiki

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	log "github.com/cihub/seelog"
	"github.com/tmc/langchaingo/llms"

	"infini.sh/coco/core"
	httprouter "infini.sh/framework/core/api/router"
	"infini.sh/framework/core/elastic"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/core/security"
	"infini.sh/framework/core/task"
	"infini.sh/framework/core/util"
)

/* Knowledge governance (lexiang-inspired, D1-bound): a scheduled scanner
 * inspects knowledge bases and files governance proposals — stale pages with
 * a pending auto-updated version, LLM-confirmed duplicates, contradictions
 * between live content and its regenerated draft, low-quality published
 * pages and articles missing from the TOC tree.
 *
 * The scanner only proposes. Every fix (apply a regenerated version, merge a
 * duplicate, archive, re-tree) stays a human decision on the queue — the
 * governance twin of the "AI drafts, humans publish" rule.
 */

const (
	governanceTaskID             = "wiki-governance-scan"
	governanceDefaultInterval    = "24h"
	governanceMaxKBs             = 1000
	governanceMaxArticlesPerKB   = 10000
	governanceMaxProposalsPerRun = 100
	governanceMaxDuplicatePairs  = 20
	// entityShellProposalsPerRun caps how many bare-shell entity proposals
	// one sweep may file per KB — a KB imported with hundreds of unenriched
	// entities must not flood the queue in a single pass; the next sweep
	// (24h cadence) picks up the rest, and adoption resolves them steadily
	entityShellProposalsPerRun = 10
	// entityEnrichDismissCoolDown is how long a dismissed entity_enrich
	// finding stays quiet before a still-bare shell resurfaces. Dismiss means
	// "I decided not to enrich this now" — the sweep's idempotency key only
	// tracks open rows, so without this a dismissal re-files the identical
	// finding on the very next 24h pass (dismiss does not change the shell).
	entityEnrichDismissCoolDown = 7 * 24 * time.Hour
)

func init() {
	registerGovernanceTask()
}

func registerGovernanceTask() {
	interval := strings.TrimSpace(os.Getenv("WIKI_GOVERNANCE_INTERVAL"))
	switch strings.ToLower(interval) {
	case "":
		interval = governanceDefaultInterval
	case "off", "disabled", "0":
		return
	}
	task.RegisterScheduleTask(task.ScheduleTask{
		ID:          governanceTaskID,
		Group:       "wiki",
		Description: "Wiki governance scan: file stale/duplicate/conflict/low-quality/orphan proposals for human review",
		Interval:    interval,
		Singleton:   true,
		Task:        governanceCheck,
	})
}

// governanceLLM resolves the judge model; package var so tests can stub it.
// A nil-capable error is expected on unconfigured systems — the scan then
// degrades to the heuristic detectors only.
var governanceLLM = func() (llms.Model, error) {
	return resolveLanguageLLM("", "")
}

func governanceCheck(ctx context.Context) {
	llm, llmErr := governanceLLM()
	if llmErr != nil {
		// no model configured: heuristics still run, LLM confirmation waits
		log.Infof("wiki: governance scan running in heuristic-only mode, %v", llmErr)
	}
	stats := governanceSweep(ctx, llm)
	log.Infof("wiki: governance scan filed %d proposals (%d duplicates confirmed, %d conflicts detected)",
		stats.filed, stats.duplicates, stats.conflicts)
}

type governanceStats struct {
	filed      int
	duplicates int
	conflicts  int
}

// governanceSweep is the testable core: per KB it runs the detectors and
// files proposals that don't already have an open twin (same article + type).
func governanceSweep(ctx context.Context, llm llms.Model) governanceStats {
	stats := governanceStats{}

	open := openProposalKeys(ctx)
	kbs := governanceKBs(ctx)
	for i := range kbs {
		if stats.filed >= governanceMaxProposalsPerRun {
			break
		}
		kb := &kbs[i]
		// entity pool health runs before the article gates: an entity-only
		// KB (datasource bound, compile pending) still needs the shell audit
		stats.filed += sweepEntityShells(orm.NewContextWithParent(ctx), kb)
		articles := kbArticles(ctx, kb.ID)
		if len(articles) == 0 {
			continue
		}
		inTree := tocArticleSet(ctx, kb.ID)

		// retroactive cleanup: orphan proposals anchored on DRAFT pages are
		// noise (drafts await human review; the tree is for published
		// knowledge) — retire them so the queue stays actionable
		sweepDraftOrphans(orm.NewContextWithParent(ctx), kb.ID, articles)
		// toc integrity: drop nodes pointing at articles that no longer
		// exist, so the left navigation never 404s
		sweepDeadTocNodes(orm.NewContextWithParent(ctx), kb.ID, articles)

		file := func(article *core.WikiArticle, pType, reason string, evidence util.MapStr) {
			if stats.filed >= governanceMaxProposalsPerRun {
				return
			}
			key := article.ID + "|" + pType
			if open[key] {
				return
			}
			if fileProposal(kb, article, pType, reason, evidence) {
				open[key] = true
				stats.filed++
			}
		}

		for j := range articles {
			article := &articles[j]

			// pending freshness output: a newer auto-updated version awaits review
			if pending := pendingAutoUpdate(ctx, article); pending != 0 {
				pType, reason := core.WikiGovernanceStale,
					fmt.Sprintf("cited sources changed; auto-updated version %d is awaiting review", pending)
				if llm != nil {
					if contradicts, why := conflictJudge(ctx, llm, article, pending); contradicts {
						pType, reason = core.WikiGovernanceConflict,
							fmt.Sprintf("regenerated version %d contradicts live content: %s", pending, why)
						stats.conflicts++
					}
				}
				file(article, pType, reason, util.MapStr{"pending_version": pending})
			}

			// published but thin: low confidence or no citation backlinks
			if article.Status == core.WikiArticlePublished &&
				(article.Confidence == "low" || len(article.Sources) == 0) {
				why := "no citation backlinks"
				if article.Confidence == "low" {
					why = "generation confidence is low"
				}
				file(article, core.WikiGovernanceLowQuality,
					fmt.Sprintf("published page is weak: %s", why),
					util.MapStr{"confidence": article.Confidence, "sources": len(article.Sources)})
			}

			// not reachable through the KB tree — published/reviewed pages
			// only: drafts await human review anyway, filing an orphan for
			// every pipeline stub floods the queue with non-actions
			if !inTree[article.ID] && article.Status != core.WikiArticleDraft {
				file(article, core.WikiGovernanceOrphan,
					"article is not referenced by any node of the knowledge-base tree",
					nil)
			}

			// impact policy (LLM-wiki P3): long-idle, never-cited pages
			// become archive candidates — the counterweight to
			// "wiki never rolls back" growth
			if article.Status == core.WikiArticlePublished {
				if idle, why := impactArchiveCandidate(article, time.Now()); idle {
					evidence := util.MapStr{}
					if article.Impact != nil {
						evidence["answer_hits"] = article.Impact.AnswerHits
						if article.Impact.LastUsedAt != nil {
							evidence["last_used_at"] = article.Impact.LastUsedAt.Format(time.RFC3339)
						}
					}
					file(article, core.WikiGovernanceImpactArchive, why, evidence)
				}
			}
		}

		// duplicates need the LLM judge; candidate pairs come from title overlap
		if llm != nil {
			for _, pair := range duplicateCandidates(articles) {
				if stats.filed >= governanceMaxProposalsPerRun {
					break
				}
				dup, reason, err := duplicateJudge(ctx, llm, pair)
				if err != nil {
					log.Debugf("wiki: governance duplicate judge failed: %v", err)
					continue
				}
				if !dup {
					continue
				}
				key := pair[0].ID + "|" + core.WikiGovernanceDuplicate
				if open[key] {
					continue
				}
				evidence := util.MapStr{"duplicate_of": util.MapStr{"id": pair[1].ID, "title": pair[1].Title}}
				if hint := duplicatePriorityHint(ctx, kb.ID, &pair[0], &pair[1]); hint != "" {
					evidence["priority_hint"] = hint
				}
				if fileProposal(kb, &pair[0], core.WikiGovernanceDuplicate, reason, evidence) {
					open[key] = true
					stats.filed++
					stats.duplicates++
				}
			}
		}
	}
	driftStats := schemaDriftScan(ctx)
	stats.filed += driftStats

	return stats
}

// schemaDriftScan files drift proposals for entities whose type is no
// longer declared in the ontology vocabulary — schema edits can orphan
// types silently, and every downstream consumer (validation, relation
// checks, cards) degrades for those entities. LLM confirmation does not
// apply here: the vocabulary mismatch is deterministic. Anchored per
// entity+type so re-scans stay idempotent.
func schemaDriftScan(ctx context.Context) int {
	// the declared type names from the tenant-level schema (KB overrides
	// refine it, the tenant vocabulary is the shared floor)
	declared := map[string]bool{}
	if doc := loadOntologySchema(ctx, ontologyTenantScope); doc != nil {
		for i := range doc.EntityTypes {
			declared[strings.ToLower(doc.EntityTypes[i].Name)] = true
		}
	}
	if len(declared) == 0 {
		return 0
	}

	octx := orm.NewContext()
	octx.DirectReadAccess()
	orm.WithModel(octx, &core.WikiEntity{})
	res, err := orm.SearchV2(octx, orm.NewQuery().Size(500))
	if err != nil {
		return 0
	}
	entities, _, derr := elastic.DecodeHits[core.WikiEntity](res)
	if derr != nil {
		return 0
	}

	filed := 0
	seen := map[string]bool{}
	for i := range entities {
		e := &entities[i]
		if e.Type == "" || declared[strings.ToLower(e.Type)] || seen[e.ID+"|"+e.Type] {
			continue
		}
		seen[e.ID+"|"+e.Type] = true

		// entities are tenant-scoped (no KbID) — the drift proposal anchors
		// to the entity itself; if it has a curated article, that article's
		// KB carries the notification
		proposal := &core.WikiGovernanceProposal{
			Type:         core.WikiGovernanceDrift,
			Status:       core.WikiGovernanceOpen,
			ArticleTitle: e.Name,
			Reason:       fmt.Sprintf("entity type %q is no longer declared in the ontology vocabulary", e.Type),
		}
		proposal.ID = core.AnchoredProposalID("drift:"+e.ID+":"+e.Type, core.WikiGovernanceDrift, 1)
		proposal.Evidence = util.MapStr{
			"entity_id":   e.ID,
			"entity_type": e.Type,
			"entity_name": e.Name,
			"cascade":     "schema-drift",
		}
		pctx := orm.NewContext()
		pctx.DirectAccess()
		if cerr := orm.Create(pctx, proposal); cerr != nil {
			log.Debugf("wiki: drift proposal create failed for [%s]: %v", e.Name, cerr)
			continue
		}

		// notify via the linked article's KB owner when one exists
		if e.ArticleID != "" {
			if kb := kbOfArticle(e.ArticleID); kb != nil && kb.GetOwnerID() != "" {
				notifyOwner(kb.GetOwnerID(), "article", e.ArticleID, "governance",
					fmt.Sprintf("词表漂移:实体 %q 的类型 %q 已不在本体词表中", e.Name, e.Type))
			}
		}
		filed++
	}
	return filed
}

// kbOfArticle resolves the owning KB of an article (best-effort).
func kbOfArticle(articleID string) *core.WikiKnowledgeBase {
	ctx := orm.NewContext()
	ctx.DirectReadAccess()
	orm.WithModel(ctx, &core.WikiArticle{})
	a := core.WikiArticle{}
	a.ID = articleID
	exists, err := orm.GetV2(ctx, &a)
	if err != nil || !exists || a.KbID == "" {
		return nil
	}
	kctx := orm.NewContext()
	kctx.DirectReadAccess()
	orm.WithModel(kctx, &core.WikiKnowledgeBase{})
	kb := core.WikiKnowledgeBase{}
	kb.ID = a.KbID
	exists, err = orm.GetV2(kctx, &kb)
	if err != nil || !exists {
		return nil
	}
	return &kb
}

/* ---------------- detectors ---------------- */

// duplicateCandidates returns same-KB title pairs that share enough tokens
// to be worth an LLM look (cheap pre-filter, cap per run).
func duplicateCandidates(articles []core.WikiArticle) [][2]core.WikiArticle {
	tokensOf := func(title string) map[string]bool {
		out := map[string]bool{}
		for _, field := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
			return r != '_' && r != '-' && !('a' <= r && r <= 'z') && !('0' <= r && r <= '9')
		}) {
			if len(field) > 1 {
				out[field] = true
			}
		}
		return out
	}

	var pairs [][2]core.WikiArticle
	for i := range articles {
		if len(pairs) >= governanceMaxDuplicatePairs {
			break
		}
		ti := tokensOf(articles[i].Title)
		if len(ti) == 0 {
			continue
		}
		for j := i + 1; j < len(articles); j++ {
			tj := tokensOf(articles[j].Title)
			shared := 0
			for token := range tj {
				if ti[token] {
					shared++
				}
			}
			// two shared tokens or one side fully contained
			if shared >= 2 || (shared > 0 && (shared == len(ti) || shared == len(tj))) {
				pairs = append(pairs, [2]core.WikiArticle{articles[i], articles[j]})
				break
			}
		}
	}
	return pairs
}

// duplicateJudge asks the model whether two pages cover the same subject.
func duplicateJudge(ctx context.Context, llm llms.Model, pair [2]core.WikiArticle) (bool, string, error) {
	snippet := func(a core.WikiArticle) string {
		s := a.Summary
		if s == "" {
			s = a.Content
		}
		if len(s) > 500 {
			s = s[:500]
		}
		return s
	}
	prompt := fmt.Sprintf(
		"Two wiki pages from the same knowledge base may cover the same subject.\n\n"+
			"Page A title: %s\nPage A summary: %s\n\n"+
			"Page B title: %s\nPage B summary: %s\n\n"+
			"Decide whether they are near-duplicates that should be merged (same subject), "+
			"or complementary pages about related but distinct subjects.\n"+
			`Return ONLY JSON: {"duplicate":true/false,"reason":"short justification"}`,
		pair[0].Title, snippet(pair[0]), pair[1].Title, snippet(pair[1]))
	raw, err := callLLM(ctx, llm, "You are a knowledge-governance judge. Answer with JSON only.", prompt, &llmUsage{})
	if err != nil {
		return false, "", err
	}
	var verdict struct {
		Duplicate bool   `json:"duplicate"`
		Reason    string `json:"reason"`
	}
	if err := decodeLLMJSON(raw, &verdict); err != nil {
		return false, "", err
	}
	if !verdict.Duplicate {
		return false, "", nil
	}
	reason := verdict.Reason
	if reason == "" {
		reason = fmt.Sprintf("covers the same subject as %q", pair[1].Title)
	}
	return true, reason, nil
}

// conflictJudge asks whether a pending regenerated version contradicts the
// live page (a fact change) or merely extends it.
func conflictJudge(ctx context.Context, llm llms.Model, article *core.WikiArticle, version int) (bool, string) {
	live := article.Content
	if len(live) > 1500 {
		live = live[:1500]
	}
	updated := versionContent(ctx, article.ID, version)
	if updated == "" {
		return false, ""
	}
	if len(updated) > 1500 {
		updated = updated[:1500]
	}
	prompt := fmt.Sprintf(
		"A wiki page has a regenerated draft version awaiting review.\n\n"+
			"=== CURRENT LIVE CONTENT ===\n%s\n\n"+
			"=== REGENERATED DRAFT ===\n%s\n\n"+
			"Does the draft CONTRADICT the live content (states different facts about the same thing), "+
			"or does it merely extend/update it consistently?\n"+
			`Return ONLY JSON: {"conflict":true/false,"reason":"short justification"}`,
		live, updated)
	raw, err := callLLM(ctx, llm, "You are a knowledge-governance judge. Answer with JSON only.", prompt, &llmUsage{})
	if err != nil {
		return false, ""
	}
	var verdict struct {
		Conflict bool   `json:"conflict"`
		Reason   string `json:"reason"`
	}
	if err := decodeLLMJSON(raw, &verdict); err != nil {
		return false, ""
	}
	return verdict.Conflict, verdict.Reason
}

// pendingAutoUpdate returns the newest auto-updated version number that is
// newer than the live article's last update, or 0 when nothing is pending.
func pendingAutoUpdate(ctx context.Context, article *core.WikiArticle) int {
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiVersion{})

	builder := orm.NewQuery().Size(1).
		Filter(orm.TermQuery("article_id", article.ID), orm.TermQuery("change_type", core.WikiChangeAutoUpdated)).
		SortBy(orm.Sort{Field: "version", SortType: orm.DESC})
	res, err := orm.SearchV2(ormCtx, builder)
	if err != nil {
		return 0
	}
	versions, _, err := elastic.DecodeHits[core.WikiVersion](res)
	if err != nil || len(versions) == 0 {
		return 0
	}
	v := versions[0]
	if article.Updated != nil && v.Created != nil && v.Created.Before(*article.Updated) {
		return 0 // already folded into the live content
	}
	return v.Version
}

// versionContent returns one version's snapshot body (empty when missing).
func versionContent(ctx context.Context, articleID string, version int) string {
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiVersion{})

	builder := orm.NewQuery().Size(1).
		Filter(orm.TermQuery("article_id", articleID), orm.TermQuery("version", version))
	res, err := orm.SearchV2(ormCtx, builder)
	if err != nil {
		return ""
	}
	versions, _, err := elastic.DecodeHits[core.WikiVersion](res)
	if err != nil || len(versions) == 0 {
		return ""
	}
	return versions[0].Content
}

/* ---------------- data access ---------------- */

func governanceKBs(ctx context.Context) []core.WikiKnowledgeBase {
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiKnowledgeBase{})
	res, err := orm.SearchV2(ormCtx, orm.NewQuery().Size(governanceMaxKBs))
	if err != nil {
		log.Warnf("wiki: governance kb scan failed: %v", err)
		return nil
	}
	kbs, _, err := elastic.DecodeHits[core.WikiKnowledgeBase](res)
	if err != nil {
		return nil
	}
	return kbs
}

func kbArticles(ctx context.Context, kbID string) []core.WikiArticle {
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiArticle{})
	res, err := orm.SearchV2(ormCtx, orm.NewQuery().Size(governanceMaxArticlesPerKB).
		Filter(orm.TermQuery("kb_id", kbID)))
	if err != nil {
		log.Warnf("wiki: governance article scan failed: %v", err)
		return nil
	}
	articles, _, err := elastic.DecodeHits[core.WikiArticle](res)
	if err != nil {
		return nil
	}
	return articles
}

// tocArticleSet walks the KB tree and collects every article id reachable
// from it (orphan = present as article, absent from this set).
func tocArticleSet(ctx context.Context, kbID string) map[string]bool {
	out := map[string]bool{}
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiToc{})
	res, err := orm.SearchV2(ormCtx, orm.NewQuery().Size(1).
		Filter(orm.TermQuery("kb_id", kbID)))
	if err != nil {
		return out
	}
	tocs, _, err := elastic.DecodeHits[core.WikiToc](res)
	if err != nil || len(tocs) == 0 {
		return out
	}
	var walk func(nodes []core.WikiTocNode)
	walk = func(nodes []core.WikiTocNode) {
		for _, node := range nodes {
			if node.ArticleID != "" {
				out[node.ArticleID] = true
			}
			walk(node.Children)
		}
	}
	walk(tocs[0].Nodes)
	return out
}

// openProposalKeys loads "articleID|type" for every open proposal so the
// sweep stays idempotent across runs.
func openProposalKeys(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiGovernanceProposal{})
	res, err := orm.SearchV2(ormCtx, orm.NewQuery().Size(10000).
		Filter(orm.TermQuery("status", core.WikiGovernanceOpen)))
	if err != nil {
		return out
	}
	proposals, _, err := elastic.DecodeHits[core.WikiGovernanceProposal](res)
	if err != nil {
		return out
	}
	for _, p := range proposals {
		out[p.ArticleID+"|"+p.Type] = true
	}
	return out
}

// dismissedEntityEnrichKeys returns the entity ids whose entity_enrich
// proposal was dismissed within the cool-down window. The sweep honors a
// dismissal: the open-only idempotency key above re-files the identical
// bare-shell finding every pass (dismiss does not change the shell), so the
// cool-down is the only thing standing between a dismissal and re-spam.
// After the window a still-bare shell resurfaces (it never self-healed).
func dismissedEntityEnrichKeys(ctx context.Context, coolDown time.Duration) map[string]bool {
	out := map[string]bool{}
	ormCtx := orm.NewContextWithParent(ctx)
	ormCtx.DirectReadAccess()
	orm.WithModel(ormCtx, &core.WikiGovernanceProposal{})
	res, err := orm.SearchV2(ormCtx, orm.NewQuery().Size(10000).
		Filter(orm.TermQuery("type", core.WikiGovernanceEntityEnrich),
			orm.TermQuery("status", core.WikiGovernanceDismissed)))
	if err != nil {
		return out
	}
	proposals, _, err := elastic.DecodeHits[core.WikiGovernanceProposal](res)
	if err != nil {
		return out
	}
	cutoff := time.Now().Add(-coolDown)
	for _, p := range proposals {
		if p.ResolvedAt != nil && p.ResolvedAt.After(cutoff) {
			out[p.ArticleID] = true
		}
	}
	return out
}

// proposalAnchorState reads the anchor's history for one proposal type: the
// row still open under the anchor, if any (the row a new report folds into),
// and how many rows exist (the generation the next filing claims). The open
// row is found by scan, not by sort position — rows filed in the same
// timestamp tick sort ambiguously, and the fold-or-refile decision must not
// depend on which one the store happens to return first. Sized for sanity,
// not completeness — beyond a century of refiling the same anchor the
// generation simply pins.
func proposalAnchorState(ctx *orm.Context, anchor, pType string) (open *core.WikiGovernanceProposal, generation int) {
	ctx.DirectReadAccess()
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})
	res, err := orm.SearchV2(ctx, orm.NewQuery().Size(100).
		Filter(orm.TermQuery("article_id", anchor), orm.TermQuery("type", pType)).
		SortBy(orm.Sort{Field: "created", SortType: orm.DESC}))
	if err != nil {
		return nil, 0
	}
	hits, _, err := elastic.DecodeHits[core.WikiGovernanceProposal](res)
	if err != nil || len(hits) == 0 {
		return nil, 0
	}
	for i := range hits {
		if hits[i].Status == core.WikiGovernanceOpen {
			open = &hits[i]
			break
		}
	}
	return open, len(hits)
}

// fileProposal persists one proposal and notifies the KB owner; best-effort
// beyond the create itself. The row id is anchored to article+type with a
// generation: concurrent filings of the same anchor collapse onto one row,
// while a refile after resolution opens the next generation and keeps the
// resolved rows as history.
func fileProposal(kb *core.WikiKnowledgeBase, article *core.WikiArticle, pType, reason string, evidence util.MapStr) bool {
	ctx := orm.NewContext()
	ctx.DirectAccess()
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})

	// self-contained idempotency: an open twin means the queue already
	// carries this finding (the sweep's open-map short-circuits the common
	// path, this check makes the function safe on its own)
	openTwin, generation := proposalAnchorState(ctx, article.ID, pType)
	if openTwin != nil {
		return false
	}

	proposal := &core.WikiGovernanceProposal{
		KbID:         kb.ID,
		ArticleID:    article.ID,
		ArticleTitle: article.Title,
		Type:         pType,
		Status:       core.WikiGovernanceOpen,
		Reason:       reason,
		Evidence:     evidence,
	}
	proposal.ID = core.AnchoredProposalID(article.ID, pType, generation+1)
	if err := orm.Create(ctx, proposal); err != nil {
		log.Warnf("wiki: governance proposal create failed: %v", err)
		return false
	}
	notifyOwner(kb.GetOwnerID(), "article", article.ID, "governance",
		fmt.Sprintf("Governance: %s — %q (%s)", governanceTypeLabel(pType), article.Title, reason))
	return true
}

// sweepDraftOrphans retires open orphan proposals whose article has since
// become (or always was) a draft — the queue must not nag about pages that
// are still awaiting their human review.
func sweepDraftOrphans(ctx *orm.Context, kbID string, articles []core.WikiArticle) {
	// this sweep runs from a background task: the caller's child context
	// carries no session user, and NewContextWithParent does not inherit
	// the parent's flags — set both directly or the security hooks panic
	ctx.DirectAccess()
	draftByID := map[string]bool{}
	for i := range articles {
		if articles[i].Status == core.WikiArticleDraft {
			draftByID[articles[i].ID] = true
		}
	}
	if len(draftByID) == 0 {
		return
	}
	// the child context carries no model either (see note above) — bind the
	// proposal schema explicitly for the search below
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})
	res, err := orm.SearchV2(ctx, orm.NewQuery().Size(1000).
		Filter(orm.TermQuery("kb_id", kbID),
			orm.TermQuery("type", core.WikiGovernanceOrphan),
			orm.TermQuery("status", core.WikiGovernanceOpen)))
	if err != nil || res == nil {
		return
	}
	open, _, derr := elastic.DecodeHits[core.WikiGovernanceProposal](res)
	if derr != nil {
		return
	}
	now := time.Now()
	retired := 0
	for i := range open {
		if !draftByID[open[i].ArticleID] {
			continue
		}
		open[i].Status = core.WikiGovernanceDismissed
		open[i].ResolvedAt = &now
		if open[i].Evidence == nil {
			open[i].Evidence = util.MapStr{}
		}
		open[i].Evidence["dismissed_reason"] = "draft pages are exempt from the tree requirement"
		if err := orm.Update(ctx, &open[i]); err != nil {
			log.Debugf("wiki: draft orphan dismiss failed for [%s]: %v", open[i].ID, err)
			continue
		}
		retired++
	}
	if retired > 0 {
		log.Infof("wiki: governance sweep dismissed %d draft-page orphan proposals for kb [%s]", retired, kbID)
	}
}

// sweepDeadTocNodes prunes toc nodes whose article was deleted — the left
// navigation must never hold a link that 404s. Surviving empty folders are
// dropped too.
func sweepDeadTocNodes(ctx *orm.Context, kbID string, articles []core.WikiArticle) {
	alive := map[string]bool{}
	for i := range articles {
		alive[articles[i].ID] = true
	}
	ctx.DirectAccess()
	orm.WithModel(ctx, &core.WikiToc{})
	toc, found, err := findToc(ctx, kbID)
	if err != nil || !found {
		return
	}
	var prune func(nodes []core.WikiTocNode) []core.WikiTocNode
	prune = func(nodes []core.WikiTocNode) []core.WikiTocNode {
		out := make([]core.WikiTocNode, 0, len(nodes))
		for _, n := range nodes {
			if n.ArticleID != "" && !alive[n.ArticleID] {
				continue
			}
			n.Children = prune(n.Children)
			out = append(out, n)
		}
		return out
	}
	kept := prune(toc.Nodes)
	if len(kept) == len(toc.Nodes) {
		return
	}
	toc.Nodes = kept
	if err := orm.Update(ctx, toc); err != nil {
		log.Warnf("wiki: toc integrity prune failed for kb [%s]: %v", kbID, err)
		return
	}
	log.Infof("wiki: governance sweep pruned %d dead toc nodes for kb [%s]", len(toc.Nodes)-len(kept), kbID)
}

// sweepEntityShells audits one KB's entity pool: logs a one-line health
// summary and files entity_enrich proposals for bare shells — entities
// carrying neither a description nor any source provenance. Shells used to
// sit silently forever: the search route already filters them out as recall
// noise, but the graph and the entity tab kept showing them (live case: 19
// promoted shells nobody noticed for weeks). Filing makes them visible and
// one-click adoptable from an unbound same-name entity when one exists.
func sweepEntityShells(ctx *orm.Context, kb *core.WikiKnowledgeBase) int {
	readCtx := orm.NewContextWithParent(ctx)
	readCtx.DirectReadAccess()
	orm.WithModel(readCtx, &core.WikiEntity{})

	res, err := orm.SearchV2(readCtx, orm.NewQuery().Size(1000).
		Filter(orm.TermQuery("kb_id", kb.ID)))
	if err != nil {
		log.Warnf("wiki: entity health scan failed for kb [%s]: %v", kb.ID, err)
		return 0
	}
	entities, _, derr := elastic.DecodeHits[core.WikiEntity](res)
	if derr != nil {
		log.Warnf("wiki: entity health scan decode failed for kb [%s]: %v", kb.ID, derr)
		return 0
	}

	dismissed := dismissedEntityEnrichKeys(ctx, entityEnrichDismissCoolDown)
	noDesc, noSources, filed := 0, 0, 0
	for i := range entities {
		e := &entities[i]
		hasDesc := strings.TrimSpace(e.Description) != ""
		hasSources := len(e.Sources) > 0
		if !hasDesc {
			noDesc++
		}
		if !hasSources {
			noSources++
		}
		// bare shell: nothing grounds what this entity even is — neither a
		// description nor a source document reference. An unbound same-name
		// twin (legacy kb-less rows from the pre-binding era) may carry the
		// text; the apply action adopts it, otherwise a human writes one.
		if hasDesc || hasSources || filed >= entityShellProposalsPerRun {
			continue
		}
		// honor a recent dismissal: the operator already decided not to
		// enrich this shell, and dismissal does not change it — re-filing
		// the identical finding on the next pass is noise, not signal
		if dismissed[e.ID] {
			continue
		}
		if FileEntityGovernanceProposal(kb.ID, e, core.WikiGovernanceEntityEnrich,
			fmt.Sprintf("实体「%s」缺少描述与来源，无法参与搜索与引用", e.Name),
			util.MapStr{"name": e.Name, "type": e.Type}) {
			filed++
		}
	}
	log.Infof("wiki: entity health [%s/%s]: %d entities, %d without description, %d without sources, %d shell proposals filed",
		kb.Name, kb.ID, len(entities), noDesc, noSources, filed)
	return filed
}

func governanceTypeLabel(pType string) string {
	switch pType {
	case core.WikiGovernanceStale:
		return "stale page"
	case core.WikiGovernanceDuplicate:
		return "possible duplicate"
	case core.WikiGovernanceConflict:
		return "conflicting update"
	case core.WikiGovernanceLowQuality:
		return "low quality"
	case core.WikiGovernanceOrphan:
		return "orphaned page"
	case core.WikiGovernanceArticleRefresh:
		return "refresh after entity edit"
	case core.WikiGovernanceTreeOrganize:
		return "目录组织建议"
	case core.WikiGovernancePatternCreate:
		return " distilled pattern (new)"
	case core.WikiGovernancePatternUpdate:
		return "distilled pattern (update)"
	case core.WikiGovernanceSkillCreate:
		return "distilled skill (new)"
	case core.WikiGovernanceSkillPatch:
		return "distilled skill (update)"
	case core.WikiGovernanceEntityEnrich:
		return "entity needs description"
	}
	return pType
}

/* ---------------- PUT /wiki/governance/:id/status ---------------- */

// governanceStatusTransitions is deliberately tiny: a proposal starts open
// and ends resolved or dismissed. Re-opening would fight the scanner's own
// idempotency key (same article+type stays open), so it is not offered.
var governanceStatusTransitions = map[string][]string{
	core.WikiGovernanceOpen: {core.WikiGovernanceResolved, core.WikiGovernanceDismissed},
}

func validateGovernanceStatus(status string) error {
	switch status {
	case core.WikiGovernanceOpen, core.WikiGovernanceResolved, core.WikiGovernanceDismissed:
		return nil
	}
	return fmt.Errorf("invalid governance status: %s", status)
}

// updateGovernanceStatus is the human gate of the queue: marking resolved or
// dismissed records who decided. Applying the actual fix (accepting a
// regenerated version, merging a duplicate, re-treeing an orphan) happens on
// the article face — this endpoint only retires the proposal (D1).
func (h *APIHandler) updateGovernanceStatus(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	proposalID := ps.ByName("id")

	var body struct {
		Status string `json:"status"`
	}
	if err := h.DecodeJSON(req, &body); err != nil {
		h.Error400(w, err.Error())
		return
	}
	if err := validateGovernanceStatus(body.Status); err != nil {
		h.Error400(w, err.Error())
		return
	}

	ctx := orm.NewContextWithParent(req.Context())
	ctx.DirectAccess()
	// two reviewers acting on the same queue must see each other's
	// transitions — both the read and the write wait for refresh
	ctx.Refresh = orm.WaitForRefresh
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})

	var proposal core.WikiGovernanceProposal
	proposal.SetID(proposalID)
	exists, err := orm.GetV2(ctx, &proposal)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !exists {
		h.WriteOpRecordNotFoundJSON(w, proposalID)
		return
	}
	if proposal.Status == body.Status {
		h.WriteUpdatedOKJSON(w, proposal.ID)
		return
	}
	if !util.AnyInArrayEquals(governanceStatusTransitions[proposal.Status], body.Status) {
		h.Error400(w, fmt.Sprintf("cannot transition governance status from %s to %s", proposal.Status, body.Status))
		return
	}

	proposal.Status = body.Status
	if user, err := security.GetUserFromRequest(req); err == nil && user != nil && user.UserID != "" {
		proposal.ResolvedBy = user.UserID
	}
	now := time.Now()
	proposal.ResolvedAt = &now
	if err := orm.Update(ctx, &proposal); err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// confirming the compiler's organization suggestion IS the human gate:
	// resolving a tree_organize proposal applies its proposed tree to the KB
	if body.Status == core.WikiGovernanceResolved && proposal.Type == core.WikiGovernanceTreeOrganize {
		if applied, err := applyTreeProposal(ctx, proposal.KbID, proposal.Evidence); err != nil {
			log.Warnf("wiki: tree proposal [%s] apply failed: %v", proposal.ID, err)
		} else if applied {
			log.Infof("wiki: tree proposal [%s] applied to kb [%s]", proposal.ID, proposal.KbID)
			actor := proposal.ResolvedBy
			if user, err := security.GetUserFromRequest(req); err == nil && user != nil {
				actor = user.UserID
			}
			recordProposalApplied(ctx, &proposal, actor, "目录已应用")
		}
	}
	// evolution log: a dismissal is a decision too — proposers read the log
	// so the same fix is not re-proposed forever
	if body.Status == core.WikiGovernanceDismissed {
		actor := proposal.ResolvedBy
		if user, err := security.GetUserFromRequest(req); err == nil && user != nil {
			actor = user.UserID
		}
		recordProposalDismissed(ctx, &proposal, actor)
	}
	h.WriteUpdatedOKJSON(w, proposal.ID)
}

// applyTreeProposal writes the confirmed tree from the proposal's evidence
// into the KB's TOC. Returns false when the evidence carries no tree.
// After the tree lands, every open orphan proposal of the KB retires as
// resolved — the confirmation IS the fix for the whole orphan batch.
func applyTreeProposal(ctx *orm.Context, kbID string, evidence util.MapStr) (bool, error) {
	raw, ok := evidence["tree"]
	if !ok {
		return false, nil
	}
	var nodes []core.WikiTocNode
	if err := util.FromJSONBytes(util.MustToJSONBytes(raw), &nodes); err != nil || len(nodes) == 0 {
		return false, err
	}
	ctx.DirectReadAccess()
	ctx.Refresh = orm.WaitForRefresh
	orm.WithModel(ctx, &core.WikiToc{})
	toc, found, err := findToc(ctx, kbID)
	if err != nil {
		return false, err
	}
	toc.KbID = kbID
	toc.Nodes = nodes
	if found {
		if err := orm.Update(ctx, toc); err != nil {
			return false, err
		}
	} else if err := orm.Create(ctx, toc); err != nil {
		return false, err
	}
	resolveOpenOrphans(ctx, kbID)
	return true, nil
}

// resolveOpenOrphans retires a KB's open orphan proposals (after a tree
// organization landed, "not in the tree" no longer describes reality).
func resolveOpenOrphans(ctx *orm.Context, kbID string) {
	res, err := orm.SearchV2(ctx, orm.NewQuery().Size(1000).
		Filter(orm.TermQuery("kb_id", kbID),
			orm.TermQuery("type", core.WikiGovernanceOrphan),
			orm.TermQuery("status", core.WikiGovernanceOpen)))
	if err != nil || res == nil {
		return
	}
	orphans, _, derr := elastic.DecodeHits[core.WikiGovernanceProposal](res)
	if derr != nil {
		return
	}
	now := time.Now()
	for i := range orphans {
		orphans[i].Status = core.WikiGovernanceResolved
		orphans[i].ResolvedAt = &now
		orphans[i].Evidence["applied"] = "目录已应用"
		if err := orm.Update(ctx, &orphans[i]); err != nil {
			log.Debugf("wiki: orphan auto-resolve failed for [%s]: %v", orphans[i].ID, err)
		}
	}
	if len(orphans) > 0 {
		log.Infof("wiki: tree organization resolved %d orphan proposals for kb [%s]", len(orphans), kbID)
	}
}

// duplicatePriorityHint recommends which side of a duplicate pair to keep
// when the compile rules order sources (D6): resolve both articles' cited
// documents to their datasources and compare the best-ranked source each
// side cites. Empty when no priority list is configured or the sides tie —
// a recommendation, never an action (the human gate decides).
func duplicatePriorityHint(ctx context.Context, kbID string, a, b *core.WikiArticle) string {
	// the KB's schema override wins over the tenant default — a pair in a
	// KB with its own source priority must not be judged by tenant rules
	schema := loadOntologySchemaForKB(ctx, kbID)
	if schema == nil || schema.Rules == nil || len(schema.Rules.SourcePriority) == 0 {
		return ""
	}
	rules := schema.Rules

	docIDs := map[string]bool{}
	for _, article := range []*core.WikiArticle{a, b} {
		for _, src := range article.Sources {
			if src.DocID != "" {
				docIDs[src.DocID] = true
			}
		}
	}
	datasourceByDoc := docDatasources(ctx, docIDs)
	best := func(article *core.WikiArticle) (int, string) {
		best, key := 1<<30, ""
		for _, src := range article.Sources {
			ds := datasourceByDoc[src.DocID]
			if rank := rules.SourcePriorityRank(ds); rank < best {
				best, key = rank, ds
			}
		}
		return best, key
	}
	rankA, keyA := best(a)
	rankB, keyB := best(b)
	if rankA == rankB {
		return ""
	}
	if rankA < rankB {
		return fmt.Sprintf("prefer %q — cites higher-priority source %q", a.Title, keyA)
	}
	return fmt.Sprintf("prefer %q — cites higher-priority source %q", b.Title, keyB)
}

// docDatasources resolves document ids to their datasource ids (bounded,
// best-effort: unknown ids simply stay unresolved).
func docDatasources(ctx context.Context, docIDs map[string]bool) map[string]string {
	out := map[string]string{}
	if len(docIDs) == 0 {
		return out
	}
	ids := make([]string, 0, len(docIDs))
	for id := range docIDs {
		ids = append(ids, id)
	}
	if len(ids) > 200 {
		ids = ids[:200]
	}
	octx := orm.NewContextWithParent(ctx)
	octx.DirectReadAccess()
	orm.WithModel(octx, &core.Document{})
	res, err := orm.SearchV2(octx, orm.NewQuery().Size(len(ids)).
		Filter(orm.TermsQuery("id", ids)).
		Include("id", "source.id"))
	if err != nil {
		return out
	}
	docs, _, err := elastic.DecodeHits[core.Document](res)
	if err != nil {
		return out
	}
	for i := range docs {
		if docs[i].Source.ID != "" {
			out[docs[i].ID] = docs[i].Source.ID
		}
	}
	return out
}

// PUT /wiki/governance/_batch_status — review N proposals in one action:
// the same transition rules as the single-item PUT, applied per id. Items
// that cannot transition (unknown, already in the target state's face,
// illegal move) are counted as skipped, never fatal. tree_organize is
// refused here on purpose: resolving one APPLIES its tree, and applying
// trees in bulk is not a review action.
func (h *APIHandler) batchUpdateGovernanceStatus(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	var body struct {
		IDs    []string `json:"ids"`
		Status string   `json:"status"`
	}
	if err := h.DecodeJSON(req, &body); err != nil {
		h.Error400(w, err.Error())
		return
	}
	if err := validateGovernanceStatus(body.Status); err != nil {
		h.Error400(w, err.Error())
		return
	}
	if len(body.IDs) == 0 {
		h.Error400(w, "ids is empty")
		return
	}
	if len(body.IDs) > 2000 {
		h.Error400(w, "too many ids (cap 2000 per batch)")
		return
	}

	ctx := orm.NewContextWithParent(req.Context())
	ctx.DirectAccess()
	// two reviewers acting on the same queue must see each other's
	// transitions — both the read and the write wait for refresh
	ctx.Refresh = orm.WaitForRefresh
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})

	userID := ""
	if user, err := security.GetUserFromRequest(req); err == nil && user != nil {
		userID = user.UserID
	}
	now := time.Now()

	updated, unchanged, skipped := 0, 0, 0
	for _, id := range body.IDs {
		if strings.TrimSpace(id) == "" {
			skipped++
			continue
		}
		var proposal core.WikiGovernanceProposal
		proposal.SetID(id)
		exists, err := orm.GetV2(ctx, &proposal)
		if err != nil || !exists {
			skipped++
			continue
		}
		if proposal.Status == body.Status {
			unchanged++
			continue
		}
		if !util.AnyInArrayEquals(governanceStatusTransitions[proposal.Status], body.Status) || body.Status == core.WikiGovernanceResolved && proposal.Type == core.WikiGovernanceTreeOrganize {
			skipped++
			continue
		}
		proposal.Status = body.Status
		proposal.ResolvedBy = userID
		proposal.ResolvedAt = &now
		if err := orm.Update(ctx, &proposal); err != nil {
			skipped++
			continue
		}
		if body.Status == core.WikiGovernanceDismissed {
			recordProposalDismissed(ctx, &proposal, userID)
		}
		updated++
	}
	h.WriteOKJSON(w, util.MapStr{
		"updated":   updated,
		"unchanged": unchanged,
		"skipped":   skipped,
	})
}
