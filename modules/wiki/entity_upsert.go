/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package wiki

import (
	"fmt"
	"strings"

	"infini.sh/coco/core"
	"infini.sh/framework/core/log"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/core/security"
	"infini.sh/framework/core/util"
)

/* entity upsert: the single write entry every entity writer converges on.
 * Before this, three paths hand-rolled four invariants inconsistently —
 * promote skipped on any same-name hit (freezing bare shells forever),
 * createEntity minted a random id (so the name-anchored id could never
 * find the legacy shell) and neither had a quality gate, while extraction
 * did the right thing (anchored id + fold-in merge) but duplicated the
 * logic. One primitive, four invariants:
 *
 *   1. identity anchoring — id = AnchoredEntityID(kbID, name), so writers
 *      racing on the same name converge on one row;
 *   2. fold-in, not skip — a same-name hit merges the incoming
 *      description/sources/aliases/properties into the existing row (empty
 *      fields fill, existing values win, status only rises), so a legacy
 *      bare shell self-heals instead of freezing;
 *   3. quality gate — a folded result with neither description nor sources
 *      is dropped (DropIfBare) or surfaced for enrichment (FileEnrichIfBare)
 *      instead of silently frozen;
 *   4. idempotent create — a version_conflict on create falls back to a
 *      re-lookup + merge so concurrent writers never leave twins.
 */

// EntityUpsertInput is the partial view one writer contributes for an entity.
type EntityUpsertInput struct {
	KbID        string
	Name        string
	Type        string
	Subtype     string
	Aliases     []string
	Properties  map[string]interface{}
	Description string
	Sources     []core.WikiSourceReference
	Relations   []core.WikiEntityRelation
	Status      string
	Confidence  float64

	// DropIfBare drops the write when the folded result has neither a
	// description nor any source (宁缺毋滥): a bare shell would freeze
	// forever because every later pass finds it and skips. Promotion uses
	// this — it must never land an ungrounded row.
	DropIfBare bool

	// FileEnrichIfBare lands the proposed row AND files an entity_enrich
	// governance proposal when the folded result is bare. The one-click
	// repair flow uses this so a name-only entity surfaces for enrichment
	// immediately instead of waiting for the 24h sweep.
	FileEnrichIfBare bool
}

// EntityUpsertResult reports what the upsert did.
type EntityUpsertResult struct {
	Entity  *core.WikiEntity
	Created bool
}

// EntityUpsert folds an incoming partial view into the entity pool. The
// returned result is nil (no error) only when DropIfBare rejected the write.
func EntityUpsert(ctx *orm.Context, in EntityUpsertInput) (*EntityUpsertResult, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, fmt.Errorf("entity name is required")
	}
	orm.WithModel(ctx, &core.WikiEntity{})

	// fold into an existing row: name first, then aliases (an incoming alias
	// may resolve to a different entity's name, as extraction already does)
	if existing := FindEntityByNameOrAlias(ctx, in.Name, "", in.KbID); existing != nil {
		return entityUpsertMerge(ctx, existing, in)
	}
	for _, alias := range in.Aliases {
		alias = strings.TrimSpace(alias)
		if alias == "" {
			continue
		}
		if existing := FindEntityByNameOrAlias(ctx, alias, "", in.KbID); existing != nil {
			return entityUpsertMerge(ctx, existing, in)
		}
	}

	// no existing row: build a new one
	typ := strings.TrimSpace(in.Type)
	if typ == "" {
		typ = "concept"
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = core.WikiEntityProposed
	}
	e := &core.WikiEntity{
		KbID:        in.KbID,
		Type:        typ,
		Subtype:     strings.TrimSpace(in.Subtype),
		Name:        in.Name,
		Aliases:     dedupAliases(in.Aliases, in.Name),
		Properties:  in.Properties,
		Description: strings.TrimSpace(in.Description),
		Sources:     in.Sources,
		Relations:   in.Relations,
		Status:      status,
		Confidence:  in.Confidence,
	}

	// quality gate: a bare shell has nothing grounding what the entity even is
	bare := strings.TrimSpace(e.Description) == "" && len(e.Sources) == 0
	if bare && in.DropIfBare {
		log.Warnf("wiki entity upsert: drop [%s] (no grounded description or source)", in.Name)
		return nil, nil
	}

	// identity anchoring: promotion and extraction must land on ONE row
	e.SetID(core.AnchoredEntityID(in.KbID, in.Name))

	if err := entityUpsertWrite(ctx, e, in.KbID, true); err != nil {
		// a concurrent writer created the row first — fold instead of failing
		if strings.Contains(err.Error(), "version_conflict") {
			if winner := FindEntityByNameOrAlias(ctx, in.Name, "", in.KbID); winner != nil {
				return entityUpsertMerge(ctx, winner, in)
			}
		}
		return nil, err
	}

	if bare && in.FileEnrichIfBare {
		FileEntityGovernanceProposal(in.KbID, e, core.WikiGovernanceEntityEnrich,
			fmt.Sprintf("实体「%s」缺少描述与来源，无法参与搜索与引用", e.Name),
			util.MapStr{"name": e.Name, "type": e.Type})
	}
	return &EntityUpsertResult{Entity: e, Created: true}, nil
}

// entityUpsertMerge folds in into an existing row (name/alias already
// resolved). A type clash — the incoming type differs from the existing one,
// case-insensitive — is surfaced to the governance queue as an
// entity_conflict proposal instead of silently keeping the existing type, so
// a human can decide whether to re-type or split (extraction already does
// this; the upsert path was missing it). The existing type wins the fold
// regardless; the proposal only records the disagreement.
func entityUpsertMerge(ctx *orm.Context, existing *core.WikiEntity, in EntityUpsertInput) (*EntityUpsertResult, error) {
	inType := strings.ToLower(strings.TrimSpace(in.Type))
	if existing.Type != "" && inType != "" && !strings.EqualFold(existing.Type, inType) {
		FileEntityGovernanceProposal(in.KbID, existing, core.WikiGovernanceEntityConflict,
			fmt.Sprintf("实体「%s」类型冲突：现有类型为 %q，新写入建议类型为 %q", existing.Name, existing.Type, inType),
			util.MapStr{"existing_type": existing.Type, "extracted_type": inType})
	}
	mergeEntityUpsert(existing, in)
	if err := entityUpsertWrite(ctx, existing, in.KbID, false); err != nil {
		return nil, err
	}
	return &EntityUpsertResult{Entity: existing, Created: false}, nil
}

// RaiseEntityStatus lifts e.Status to target when target ranks strictly
// higher in the review lifecycle — the single status discipline every
// entity writer shares (proposed < reviewed < published). "retired" is
// terminal: it ranks below proposed so a bare rank comparison would revive
// it; the guard forbids that — a retired entity is archived working data
// no automated writer may resurrect. Returns whether the status changed.
func RaiseEntityStatus(e *core.WikiEntity, target string) bool {
	if e == nil || target == "" || e.Status == "retired" {
		return false
	}
	if entityStatusRank[target] > entityStatusRank[e.Status] {
		e.Status = target
		return true
	}
	return false
}

// mergeEntityUpsert folds the incoming partial view into an existing row.
// Empty fields fill (existing wins), aliases/sources/relations dedup-append,
// and status only rises — the core of the self-heal: a legacy bare shell hit
// by a later promotion/extraction gains its description and sources.
func mergeEntityUpsert(existing *core.WikiEntity, in EntityUpsertInput) {
	if strings.TrimSpace(existing.Description) == "" && strings.TrimSpace(in.Description) != "" {
		existing.Description = strings.TrimSpace(in.Description)
	}
	if strings.TrimSpace(existing.Type) == "" && strings.TrimSpace(in.Type) != "" {
		existing.Type = strings.TrimSpace(in.Type)
	}
	if strings.TrimSpace(existing.Subtype) == "" && strings.TrimSpace(in.Subtype) != "" {
		existing.Subtype = strings.TrimSpace(in.Subtype)
	}
	for _, a := range dedupAliases(in.Aliases, in.Name) {
		if a != "" && !strings.EqualFold(a, existing.Name) && !util.AnyInArrayEquals(existing.Aliases, a) {
			existing.Aliases = append(existing.Aliases, a)
		}
	}
	if existing.Properties == nil {
		existing.Properties = map[string]interface{}{}
	}
	for k, v := range in.Properties {
		if k == "" || v == nil || v == "" {
			continue
		}
		if _, ok := existing.Properties[k]; !ok {
			existing.Properties[k] = v
		}
	}
	for _, s := range in.Sources {
		if s.DocID == "" || hasSourceDoc(existing.Sources, s.DocID) {
			continue
		}
		existing.Sources = append(existing.Sources, s)
	}
	seenRel := map[string]bool{}
	for _, r := range existing.Relations {
		seenRel[relationEdgeKey(r)] = true
	}
	for _, r := range in.Relations {
		if r.TargetID == "" || seenRel[relationEdgeKey(r)] {
			continue
		}
		seenRel[relationEdgeKey(r)] = true
		existing.Relations = append(existing.Relations, r)
	}
	RaiseEntityStatus(existing, in.Status)
	if in.Confidence > existing.Confidence {
		existing.Confidence = in.Confidence
	}
}

// entityUpsertWrite persists a row with the same context discipline the
// promotion path established: a background caller (auto-approve sweep) has no
// session user, so it falls back to a direct write owned by the KB owner;
// an HTTP caller keeps sharing scoped. create=true additionally assigns the
// owner on the new row.
func entityUpsertWrite(ctx *orm.Context, e *core.WikiEntity, kbID string, create bool) error {
	cctx := orm.NewContextWithParent(ctx)
	if sessionUser, uerr := security.GetUserFromContext(cctx.Context); uerr != nil || sessionUser == nil {
		cctx.DirectAccess()
		if create {
			if ownerID := kbOwnerID(ctx, kbID); ownerID != "" {
				e.SetSystemValue(orm.OwnerIDKey, ownerID)
			}
		}
	} else {
		cctx.Set(orm.SharingEnabled, true)
		cctx.Set(orm.SharingResourceType, entityResource)
	}
	cctx.Refresh = orm.WaitForRefresh
	if create {
		return orm.Create(cctx, e)
	}
	return orm.Update(cctx, e)
}

func hasSourceDoc(sources []core.WikiSourceReference, docID string) bool {
	for _, s := range sources {
		if s.DocID == docID {
			return true
		}
	}
	return false
}

func relationEdgeKey(r core.WikiEntityRelation) string {
	return r.TargetID + "|" + r.Relation + "|" + r.Provenance
}

// dedupAliases trims, de-dupes and strips the entity's own name from an alias
// list so the pool never records "name" as its own alias.
func dedupAliases(aliases []string, name string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(aliases))
	for _, a := range aliases {
		a = strings.TrimSpace(a)
		if a == "" || seen[a] || strings.EqualFold(a, name) {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}
