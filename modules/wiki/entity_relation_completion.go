/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package wiki

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	log "github.com/cihub/seelog"
	httprouter "infini.sh/framework/core/api/router"

	"infini.sh/coco/core"
	llmmodule "infini.sh/coco/modules/llm"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/core/util"
)

/* KB-level entity relation completion (DESIGN-kb-relation-completion.md).
 *
 * Relations are a property of the KB's settled entity pool, not of either
 * ingestion path: extract_entities produces them per-document before the KB
 * has coalesced (dangling/cross-KB edges), and compile/promote never
 * produces them at all. This pass runs against the settled pool — candidate
 * pairs come from article KeyEntities co-occurrence (same topic ⇒ likely
 * related), judged directionally by the LLM under the ontology vocabulary,
 * sanitized and written with KB-closed targets. Idempotent: an existing
 * (target, relation) edge is never duplicated.
 */

const (
	relationCompletionMaxCandidates = 1000
	relationCompletionMinConfidence  = 0.7
	relationCompletionTTL            = 150 * time.Second
)

// relationPair is one undirected candidate pair of KB entities.
type relationPair struct {
	a *core.WikiEntity
	b *core.WikiEntity
}

// relationJudgement is the LLM's directional decision for one pair.
type relationJudgement struct {
	Relation   string  `json:"relation"`
	Confidence float64 `json:"confidence"`
	From       string  `json:"from"` // "a" | "b" — the relation's source
}

// runKbRelationCompletion runs one relation-completion pass over a KB's
// settled entity pool. `limit` (<=0 means unbounded, capped by
// relationCompletionMaxCandidates) bounds the candidate count so a quick
// verification run stays cheap. `job` is optional progress/cancel
// instrumentation (nil for synchronous fire-and-forget callers); the worker
// checks cancellation between candidate judgements.
func runKbRelationCompletion(ctx *orm.Context, kbID string, limit int, job *RelationCompletionJob) (util.MapStr, error) {
	model := llmmodule.ResolveModel(core.LLMTypeLanguage, nil)
	if model == nil {
		return nil, fmt.Errorf("no default language model configured")
	}
	doc := ResolveOntologySchema(ctx.Context, kbID)
	if doc == nil {
		return nil, fmt.Errorf("no ontology schema for kb %s", kbID)
	}
	entities, err := kbEntities(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if len(entities) < 2 {
		return util.MapStr{"candidates": 0, "judged": 0, "written": 0}, nil
	}
	pairs, err := candidateRelationPairs(ctx, kbID, entities)
	if err != nil {
		return nil, err
	}
	if limit > 0 && limit < len(pairs) {
		pairs = pairs[:limit]
	}
	if len(pairs) > relationCompletionMaxCandidates {
		pairs = pairs[:relationCompletionMaxCandidates]
	}
	if job != nil {
		job.Candidates = len(pairs)
		job.log("候选对: %d", len(pairs))
	}

	provenance := fmt.Sprintf("kb-relation-completion:%s:%d", kbID, time.Now().Unix())
	edges := map[string][]core.WikiEntityRelation{} // source id → fresh edges
	judged := 0
	for _, p := range pairs {
		if job != nil && job.cancelled() {
			break
		}
		if job != nil {
			job.Current = p.a.Name + " ↔ " + p.b.Name
		}
		from, to, relation, err := judgeEntityRelation(ctx.Context, model, doc, p.a, p.b)
		if err != nil {
			log.Debugf("wiki relation completion: judge %q ↔ %q failed: %v", p.a.Name, p.b.Name, err)
			continue
		}
		judged++
		if job != nil {
			job.Judged = judged
		}
		if from == nil || relation == "" {
			continue
		}
		edges[from.ID] = append(edges[from.ID], core.WikiEntityRelation{
			TargetID:   to.ID,
			TargetType: to.Type,
			Relation:   relation,
			Provenance: provenance,
		})
		// materialize the inverse side when the vocabulary declares one, so a
		// fact is stored bidirectionally (A part_of B ⇔ B has_part A) instead
		// of being left half-written for the next pass to skip. The inverse
		// edge goes through the same sanitize gate, so an inverse the target
		// type does not declare is dropped rather than written.
		if td := doc.typeDef(from.Type); td != nil {
			if rd := findRelationDef(td, relation); rd != nil && rd.Inverse != "" {
				edges[to.ID] = append(edges[to.ID], core.WikiEntityRelation{
					TargetID:   from.ID,
					TargetType: from.Type,
					Relation:   rd.Inverse,
					Provenance: provenance,
				})
			}
		}
	}

	written, err := applyKbRelationEdges(ctx, doc, edges)
	if err != nil {
		return nil, err
	}
	if job != nil {
		job.Written = written
	}
	log.Infof("wiki relation completion [%s]: %d candidates, %d judged, %d edges written", kbID, len(pairs), judged, written)
	return util.MapStr{
		"candidates": len(pairs),
		"judged":     judged,
		"written":    written,
	}, nil
}

// kbEntities scans a KB's settled entity pool.
func kbEntities(ctx *orm.Context, kbID string) ([]core.WikiEntity, error) {
	orm.WithModel(ctx, &core.WikiEntity{})
	builder := orm.NewQuery().Size(reconcileScanSize).Filter(orm.TermQuery("kb_id", kbID))
	return scanEntities(ctx, builder)
}

// candidateRelationPairs derives undirected candidate pairs from article
// KeyEntities co-occurrence: entities named as key entities of the same
// topic page are likely related. A pair is skipped only when both directions
// already carry an edge — a one-sided edge still yields the pair so the
// inverse relation can be filled in.
func candidateRelationPairs(ctx *orm.Context, kbID string, entities []core.WikiEntity) ([]relationPair, error) {
	byName := map[string]*core.WikiEntity{}
	existingDir := map[string]bool{} // "sourceID|targetID" — directed edge exists
	for i := range entities {
		e := &entities[i]
		byName[normalizeEntityName(e.Name)] = e
		for _, a := range e.Aliases {
			if a = strings.TrimSpace(a); a != "" {
				byName[normalizeEntityName(a)] = e
			}
		}
		for _, r := range e.Relations {
			if r.TargetID != "" {
				existingDir[dirKey(e.ID, r.TargetID)] = true
			}
		}
	}

	articles, err := kbHealthArticles(ctx, kbID)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var pairs []relationPair
	for i := range articles {
		var hit []*core.WikiEntity
		for _, ke := range articles[i].KeyEntities {
			if e := byName[normalizeEntityName(strings.TrimSpace(ke))]; e != nil {
				hit = append(hit, e)
			}
		}
		for x := 0; x < len(hit); x++ {
			for y := x + 1; y < len(hit); y++ {
				s, t := hit[x], hit[y]
				if s == t {
					continue
				}
				key := pairKey(s.ID, t.ID)
				if seen[key] {
					continue
				}
				// skip only when both directions already carry an edge — a
				// one-sided edge may still need its inverse filled in
				if existingDir[dirKey(s.ID, t.ID)] && existingDir[dirKey(t.ID, s.ID)] {
					continue
				}
				seen[key] = true
				pairs = append(pairs, relationPair{a: s, b: t})
			}
		}
	}
	return pairs, nil
}

func pairKey(a, b string) string {
	if a < b {
		return a + "|" + b
	}
	return b + "|" + a
}

// dirKey is the directed edge key: "sourceID|targetID".
func dirKey(sourceID, targetID string) string {
	return sourceID + "|" + targetID
}

// judgeEntityRelation asks the LLM whether a directed, vocabulary-declared
// relation holds between a and b (either direction). Returns the source and
// target of the accepted edge, or nils for "no relation". Low-confidence
// and undeclared answers are treated as no relation.
func judgeEntityRelation(ctx context.Context, model *core.ModelId, doc *OntologySchemaDoc, a, b *core.WikiEntity) (from, to *core.WikiEntity, relation string, err error) {
	aHints := declaredRelationHints(doc, a.Type)
	bHints := declaredRelationHints(doc, b.Type)
	log.Debugf("wiki relation completion: judge pair A=%s(%s,%v) B=%s(%s,%v)", a.Name, a.Type, aHints, b.Name, b.Type, bHints)
	if len(aHints) == 0 && len(bHints) == 0 {
		return nil, nil, "", nil
	}
	var constraint strings.Builder
	if len(aHints) > 0 {
		constraint.WriteString(fmt.Sprintf("A(%s) 可指向的关系: %s\n", a.Type, strings.Join(aHints, "、")))
	}
	if len(bHints) > 0 {
		constraint.WriteString(fmt.Sprintf("B(%s) 可指向的关系: %s\n", b.Type, strings.Join(bHints, "、")))
	}
	user := fmt.Sprintf(`判断以下两个实体之间是否存在本体关系。

实体 A（类型 %s）: %s
描述: %s

实体 B（类型 %s）: %s
描述: %s

关系约束（只能使用这些，且方向必须正确）:
%s
只输出一个 JSON 对象，不要输出任何其他内容：
- A 指向 B 有关系: {"relation":"关系名","from":"a","confidence":0.0到1.0}
- B 指向 A 有关系: {"relation":"关系名","from":"b","confidence":0.0到1.0}
- 无关系: {"relation":null,"from":"","confidence":0.0}`,
		a.Type, a.Name, orDash(a.Description),
		b.Type, b.Name, orDash(b.Description),
		constraint.String())

	raw, err := topicLLMCall(ctx, model, "你是知识库本体编辑，判断实体间关系并只输出 JSON。", user, relationCompletionTTL)
	if err != nil {
		return nil, nil, "", err
	}
	log.Debugf("wiki relation completion: LLM raw for A=%s B=%s: %s", a.Name, b.Name, strings.TrimSpace(raw))
	judge, err := extractJSONValue[relationJudgement](raw)
	if err != nil || judge == nil || judge.Relation == "" || judge.Confidence < relationCompletionMinConfidence {
		log.Debugf("wiki relation completion: A=%s B=%s -> no relation (parseErr=%v judge=%+v)", a.Name, b.Name, err, judge)
		return nil, nil, "", nil
	}
	switch judge.From {
	case "a":
		return a, b, judge.Relation, nil
	case "b":
		return b, a, judge.Relation, nil
	default:
		return nil, nil, "", nil
	}
}

// declaredRelationHints renders one type's declared outgoing relations as
// compact "name→target_type" hints for the LLM prompt.
func declaredRelationHints(doc *OntologySchemaDoc, typeName string) []string {
	typeDef := doc.typeDef(typeName)
	if typeDef == nil || len(typeDef.Relations) == 0 {
		return nil
	}
	hints := make([]string, 0, len(typeDef.Relations))
	for _, r := range typeDef.Relations {
		target := r.TargetType
		if target == "" || target == "*" {
			target = "any"
		}
		hints = append(hints, fmt.Sprintf("%s→%s", r.Name, target))
	}
	return hints
}

// applyKbRelationEdges persists the accepted edges: each source row is
// re-read fresh (concurrent passes may have touched it), new edges deduped
// against (target, relation), the accumulated set sanitized against the
// vocabulary, then updated. Returns the number of edges actually written —
// a row whose fresh edges are all stripped by the vocabulary is not a write.
func applyKbRelationEdges(ctx *orm.Context, doc *OntologySchemaDoc, edges map[string][]core.WikiEntityRelation) (int, error) {
	written := 0
	orm.WithModel(ctx, &core.WikiEntity{})
	for sourceID, newEdges := range edges {
		if len(newEdges) == 0 {
			continue
		}
		src := &core.WikiEntity{}
		src.SetID(sourceID)
		exists, err := orm.GetV2(ctx, src)
		if err != nil {
			return written, err
		}
		if !exists {
			continue
		}
		// append only genuinely new edges, remembering which we added so the
		// final count reflects edges that survived sanitization rather than
		// the number of rows touched.
		var added []core.WikiEntityRelation
		for _, e := range newEdges {
			if hasKbRelationEdge(src, e.TargetID, e.Relation) {
				continue
			}
			src.Relations = append(src.Relations, e)
			added = append(added, e)
		}
		if len(added) == 0 {
			continue
		}
		if dropped := SanitizeEntityAgainstSchema(ctx, src, doc); len(dropped) > 0 {
			log.Warnf("wiki relation completion: sanitize dropped from %q: %v", src.Name, dropped)
		}
		kept := 0
		for _, e := range added {
			if hasKbRelationEdge(src, e.TargetID, e.Relation) {
				kept++
			}
		}
		if kept == 0 {
			// every fresh edge was stripped by the vocabulary — nothing
			// changed, skip the pointless update
			continue
		}
		if err := orm.Update(ctx, src); err != nil {
			return written, err
		}
		written += kept
	}
	return written, nil
}

func hasKbRelationEdge(e *core.WikiEntity, targetID, relation string) bool {
	for _, r := range e.Relations {
		if r.TargetID == targetID && r.Relation == relation {
			return true
		}
	}
	return false
}

// POST /wiki/kb/:id/_complete_relations — kick off a relation-completion
// pass over the KB's settled entity pool (advisory, idempotent). The pass
// runs on a worker goroutine; poll GET /_complete_relations for progress
// and POST /_complete_relations/_cancel to trip it. `?limit=N` bounds the
// candidate count for a quick verification run.
func (h *APIHandler) completeKbRelations(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	kbID := ps.MustGetParameter("id")
	limit := 0
	if v := req.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}

	// pre-flight hard failures surface synchronously (no job is started):
	// a missing model or vocabulary would otherwise flip the job to failed
	// immediately and force the console to poll for it.
	if model := llmmodule.ResolveModel(core.LLMTypeLanguage, nil); model == nil {
		h.WriteError(w, "no default language model configured", http.StatusServiceUnavailable)
		return
	}
	if doc := ResolveOntologySchema(req.Context(), kbID); doc == nil {
		h.WriteError(w, fmt.Sprintf("no ontology schema for kb %s", kbID), http.StatusConflict)
		return
	}

	job, jerr := startRelationCompletionJob(kbID)
	if jerr != nil {
		h.WriteError(w, jerr.Error(), http.StatusConflict)
		return
	}
	cctx, cancel := context.WithCancel(context.Background())
	job.cancel = cancel

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Errorf("wiki relation completion: run panicked for kb [%s]: %v", kbID, r)
				job.finish("failed")
			}
		}()
		// the worker builds its own orm context off the cancellable parent
		// and explicitly grants access — NewContextWithParent does not carry
		// the request's orm flags/model, so this is mandatory for ES reads
		// and writes inside the pass.
		octx := orm.NewContextWithParent(cctx)
		octx.DirectAccess()
		stats, err := runKbRelationCompletion(octx, kbID, limit, job)
		if err != nil {
			if err == context.Canceled {
				log.Infof("wiki relation completion: kb [%s] run cancelled", kbID)
				return
			}
			log.Warnf("wiki relation completion: kb [%s] run failed: %v", kbID, err)
			job.finish("failed")
			return
		}
		if job.cancelled() {
			// cancelled mid-pass: Cancel() already set the status and
			// finished_at — don't clobber it with "done"
			return
		}
		job.finish("done")
		log.Infof("wiki relation completion: kb [%s] done — %v", kbID, stats)
	}()

	h.WriteOKJSON(w, util.MapStr{
		"result": "relation completion started",
		"kb_id":  kbID,
		"limit":  limit,
	})
}
