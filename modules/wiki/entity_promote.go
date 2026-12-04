package wiki

import (
	"strings"

	"infini.sh/coco/core"
	"infini.sh/framework/core/log"
	"infini.sh/framework/core/orm"
)

/* entity promotion: the compile pipeline carries key entities as plain
 * strings on articles ("KeyEntities chips"); this bridges them into the
 * ontology pool at proposal-apply time so the graph / lookup / MCP surfaces
 * see people, organizations and events without a hand-create step. The
 * ontology vocabulary (declared types, lenient degrade) and the duplicate
 * guard (name/alias absorption) are the same machinery the manual create
 * endpoint uses. */

// promoteTopicEntities folds an article's key entities into the KB's entity
// pool through the unified EntityUpsert: an existing row (name or alias
// match) is merged into — description/sources back-fill a legacy bare shell
// instead of freezing it — while new names land proposed with the LLM-typed
// ontology type (concept fallback). A name with no grounded description is
// dropped (DropIfBare) rather than frozen as a bare shell. Per-entity
// failures log and continue: promotion must never fail the governance apply.
// `sources` maps each name to the provenance refs that evidence it (see
// entitySourcesFromStatements) — the extract_entities path records per-
// document sources, and promotion must too, else a promoted row lands with
// an empty sources list and reads as "unproven" in the entity health faces.
func promoteTopicEntities(ctx *orm.Context, kbID string, names []string, types map[string]string, descriptions map[string]string, sources map[string][]core.WikiSourceReference) int {
	if kbID == "" || len(names) == 0 {
		return 0
	}
	created := 0
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		typ := strings.TrimSpace(types[name])
		if typ == "" {
			typ = "concept"
		}
		// vocabulary gate: undeclared types degrade to concept (lenient),
		// the same contract as the manual create endpoint
		probe := &core.WikiEntity{KbID: kbID, Type: typ, Name: name}
		if err := validateEntityForKB(ctx, probe, kbID); err != nil {
			if !degradeUndeclaredType(probe, kbID) {
				log.Warnf("wiki entity promotion: vocabulary reject [%s/%s]: %v", name, typ, err)
				continue
			}
			typ = probe.Type
		}
		// unified upsert: identity anchoring + fold-in merge + quality gate.
		// DropIfBare keeps the old 宁缺毋滥 contract — a name with no grounded
		// description is dropped rather than frozen as a bare shell.
		res, err := EntityUpsert(ctx, EntityUpsertInput{
			KbID:        kbID,
			Name:        name,
			Type:        typ,
			Description: descriptions[name],
			Sources:     sources[name],
			Status:      core.WikiEntityProposed,
			Confidence:  0.5,
			DropIfBare:  true,
		})
		if err != nil {
			log.Warnf("wiki entity promotion: upsert [%s/%s]: %v", name, typ, err)
			continue
		}
		if res != nil && res.Created {
			created++
		}
	}
	if created > 0 {
		log.Infof("wiki entity promotion: %d entity(ies) promoted into kb %s", created, kbID)
	}

	// twin reconcile: promote shells and pre-bind extraction rows coexist
	// when a datasource was ingested before KB binding (resolveKB found no
	// KB then) — the shell gets cited while relations/sources stay on the
	// kb-less twin and the graph loses its typed edges. Fold the twins in
	// after every promotion pass so identity converges without a pipeline
	// re-run. Idempotent: a clean pool short-circuits on the twin scan.
	rctx := orm.NewContextWithParent(ctx)
	rctx.DirectAccess()
	if n, rerr := ReconcileEntityTwins(rctx, kbID); rerr != nil {
		log.Warnf("wiki entity promotion: twin reconcile kb %s: %v", kbID, rerr)
	} else if n > 0 {
		log.Infof("wiki entity promotion: reconciled %d kb-less twin(s) into kb %s", n, kbID)
	}
	return created
}

// entityDescriptionsFromStatements grounds a one-sentence description for
// each promoted entity in the topic's own claims — the same philosophy as
// extract_entities' per-document summary, minus the LLM call: the apply
// path often runs inside the auto-approve sweep and must stay cheap and
// deterministic. The first claim naming the entity (case-insensitive)
// wins; names no claim mentions fall back to the topic's own summary. A
// name with neither (no naming claim AND an empty summary) is left empty —
// promoteTopicEntities then drops it (last-resort guard) rather than
// landing a bare shell.
func entityDescriptionsFromStatements(names []string, statements []compileStatement, fallback string) map[string]string {
	if len(names) == 0 {
		return nil
	}
	fallback = strings.TrimSpace(fallback)
	desc := make(map[string]string, len(names))
	for _, name := range names {
		n := strings.TrimSpace(name)
		if n == "" || desc[n] != "" {
			continue
		}
		lower := strings.ToLower(n)
		for _, st := range statements {
			claim := strings.TrimSpace(st.Claim)
			if claim == "" || !strings.Contains(strings.ToLower(claim), lower) {
				continue
			}
			desc[n] = claim
			break
		}
		// no claim names this entity: the topic summary is still grounded
		// provenance (KeyEntities were extracted from this very page) and
		// merge-extract deliberately never overwrites a non-empty
		// description, so leaving it blank would freeze the shell forever
		if desc[n] == "" && fallback != "" {
			desc[n] = fallback
		}
	}
	return desc
}

// entitySourcesFromStatements grounds each promoted entity's provenance in
// the statements that name it — the companion of
// entityDescriptionsFromStatements. Every claim naming the entity (case-
// insensitive) contributes its source document as a source reference, so a
// promoted entity traces back to the exact documents evidencing it, matching
// the extract_entities path's per-document sources. Sources dedup by DocID;
// statements with an empty DocID are skipped. A name no claim mentions (only
// a summary fallback grounds its description) yields no sources — that is
// the honest outcome: no statement evidences it by name.
func entitySourcesFromStatements(names []string, statements []compileStatement, docTitles map[string]string) map[string][]core.WikiSourceReference {
	if len(names) == 0 || len(statements) == 0 {
		return nil
	}
	sources := make(map[string][]core.WikiSourceReference, len(names))
	for _, name := range names {
		n := strings.TrimSpace(name)
		if n == "" || sources[n] != nil {
			continue
		}
		lower := strings.ToLower(n)
		seen := map[string]bool{}
		var refs []core.WikiSourceReference
		for _, st := range statements {
			if st.DocID == "" || seen[st.DocID] {
				continue
			}
			if !strings.Contains(strings.ToLower(st.Claim), lower) {
				continue
			}
			seen[st.DocID] = true
			refs = append(refs, core.WikiSourceReference{
				DocID:   st.DocID,
				Title:   docTitles[st.DocID],
				Excerpt: st.Excerpt,
			})
		}
		if len(refs) > 0 {
			sources[n] = refs
		}
	}
	return sources
}

// kbOwnerID reads the KB's system owner so background-promoted entities
// inherit it: sharing-scoped entity reads filter by owner, and an
// ownerless row would be invisible outside admin.
func kbOwnerID(ctx *orm.Context, kbID string) string {
	var kb core.WikiKnowledgeBase
	kb.SetID(kbID)
	rctx := orm.NewContextWithParent(ctx)
	rctx.DirectReadAccess()
	orm.WithModel(rctx, &core.WikiKnowledgeBase{})
	if exists, err := orm.GetV2(rctx, &kb); err != nil || !exists {
		return ""
	}
	if v, ok := kb.GetSystemValue(orm.OwnerIDKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
