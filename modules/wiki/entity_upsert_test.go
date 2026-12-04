/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package wiki

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"infini.sh/coco/core"
	"infini.sh/framework/core/elastic"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/modules/sqlite"
)

var upsertStoreOnce sync.Once

func upsertSetup(t *testing.T) {
	t.Helper()
	upsertStoreOnce.Do(func() {
		handler := &sqlite.SQLiteORM{Config: sqlite.SQLiteConfig{
			Enabled: true,
			DBPath:  filepath.Join(t.TempDir(), "wiki-entity-upsert.db"),
		}}
		if err := handler.Open(); err != nil {
			panic(err)
		}
		for _, s := range []struct {
			model interface{}
			index string
		}{
			{core.WikiEntity{}, "wiki-entity-upsert"},
			{core.WikiKnowledgeBase{}, "wiki-kb-upsert"},
			{core.WikiGovernanceProposal{}, "wiki-proposal-upsert"},
		} {
			if err := handler.RegisterSchemaWithName(s.model, s.index); err != nil {
				panic(err)
			}
		}
		orm.Register("sqlite-wiki-entity-upsert-test", handler)
	})
}

func upsertCtx() *orm.Context {
	ctx := orm.NewContext()
	ctx.DirectAccess()
	ctx.Refresh = orm.WaitForRefresh
	return ctx
}

func TestEntityUpsert_CreateAnchored(t *testing.T) {
	upsertSetup(t)
	res, err := EntityUpsert(upsertCtx(), EntityUpsertInput{
		KbID: "kb-create", Name: "Kepler Checker", Type: "product",
		Description: "a checker", Confidence: 0.5,
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, res.Created)
	assert.Equal(t, core.AnchoredEntityID("kb-create", "Kepler Checker"), res.Entity.ID)
	assert.Equal(t, "product", res.Entity.Type)
	assert.Equal(t, core.WikiEntityProposed, res.Entity.Status)
	assert.Equal(t, "a checker", res.Entity.Description)
}

func TestEntityUpsert_FoldsIntoBareShell(t *testing.T) {
	upsertSetup(t)
	ctx := upsertCtx()
	const kb = "kb-fold"

	// a legacy bare shell: random id, no description, no sources
	shell := &core.WikiEntity{}
	shell.ID = "legacy-random-id"
	shell.KbID = kb
	shell.Name = "DeepSeek"
	shell.Type = "organization"
	shell.Status = core.WikiEntityProposed
	require.NoError(t, orm.Create(ctx, shell))

	res, err := EntityUpsert(ctx, EntityUpsertInput{
		KbID: kb, Name: "DeepSeek", Type: "organization",
		Description: "an AI research lab",
		Sources:     []core.WikiSourceReference{{DocID: "doc-1"}},
		Status:      core.WikiEntityProposed,
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.False(t, res.Created, "must fold into the legacy shell, not fork a twin")
	assert.Equal(t, "legacy-random-id", res.Entity.ID, "legacy id preserved so references stay valid")
	assert.Equal(t, "an AI research lab", res.Entity.Description, "description back-filled")
	assert.Len(t, res.Entity.Sources, 1, "source back-filled")

	all, err := orm.SearchV2(ctx, orm.NewQuery().Filter(orm.TermQuery("kb_id", kb)).Size(10))
	require.NoError(t, err)
	rows, _, err := elastic.DecodeHits[core.WikiEntity](all)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "pool stays one-row-per-concept")
}

func TestEntityUpsert_DropIfBare(t *testing.T) {
	upsertSetup(t)
	res, err := EntityUpsert(upsertCtx(), EntityUpsertInput{
		KbID: "kb-drop", Name: "no material", Type: "concept", DropIfBare: true,
	})
	require.NoError(t, err)
	assert.Nil(t, res, "a bare shell with DropIfBare must not land")
}

func TestEntityUpsert_FileEnrichIfBare(t *testing.T) {
	upsertSetup(t)
	ctx := upsertCtx()

	res, err := EntityUpsert(ctx, EntityUpsertInput{
		KbID: "kb-enrich", Name: "name-only", Type: "concept", FileEnrichIfBare: true,
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, res.Created)
	assert.Equal(t, core.WikiEntityProposed, res.Entity.Status)

	// an entity_enrich proposal is filed synchronously, not left to the sweep
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})
	gov, err := orm.SearchV2(ctx, orm.NewQuery().
		Filter(orm.TermQuery("article_id", res.Entity.ID)).Size(10))
	require.NoError(t, err)
	props, _, err := elastic.DecodeHits[core.WikiGovernanceProposal](gov)
	require.NoError(t, err)
	assert.Len(t, props, 1)
	assert.Equal(t, core.WikiGovernanceEntityEnrich, props[0].Type)
}

func TestEntityUpsert_StatusOnlyRises(t *testing.T) {
	upsertSetup(t)
	ctx := upsertCtx()
	const kb = "kb-status"

	published := &core.WikiEntity{}
	published.ID = "ent-pub"
	published.KbID = kb
	published.Name = "Acme"
	published.Type = "organization"
	published.Status = core.WikiEntityPublished
	require.NoError(t, orm.Create(ctx, published))

	res, err := EntityUpsert(ctx, EntityUpsertInput{
		KbID: kb, Name: "Acme", Type: "organization",
		Description: "a company", Status: core.WikiEntityProposed,
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.False(t, res.Created)
	assert.Equal(t, core.WikiEntityPublished, res.Entity.Status, "proposed must not downgrade published")
}

func TestDismissedEntityEnrichKeys_CoolDown(t *testing.T) {
	upsertSetup(t)
	ctx := upsertCtx()
	now := time.Now()

	write := func(id, anchor, status string, at time.Time) {
		p := &core.WikiGovernanceProposal{}
		p.ID = id
		p.ArticleID = anchor
		p.Type = core.WikiGovernanceEntityEnrich
		p.Status = status
		p.KbID = "kb-gov"
		p.ResolvedAt = &at
		require.NoError(t, orm.Create(ctx, p))
	}
	write("prop-recent", "ent-recent", core.WikiGovernanceDismissed, now)
	write("prop-stale", "ent-stale", core.WikiGovernanceDismissed, now.Add(-10*24*time.Hour))
	write("prop-resolved", "ent-resolved", core.WikiGovernanceResolved, now)

	dismissed := dismissedEntityEnrichKeys(ctx, 7*24*time.Hour)
	assert.True(t, dismissed["ent-recent"], "a recent dismissal must gate re-filing")
	assert.False(t, dismissed["ent-stale"], "a stale dismissal must expire")
	assert.False(t, dismissed["ent-resolved"], "resolved is not a dismissal")
}

func TestRaiseEntityStatus(t *testing.T) {
	e := &core.WikiEntity{Status: core.WikiEntityProposed}
	assert.True(t, RaiseEntityStatus(e, core.WikiEntityPublished))
	assert.Equal(t, core.WikiEntityPublished, e.Status)

	// never downgrade
	assert.False(t, RaiseEntityStatus(e, core.WikiEntityProposed))
	assert.Equal(t, core.WikiEntityPublished, e.Status)

	// retired is terminal: nothing revives it (rank 0 < proposed would
	// otherwise let a bare rank compare resurrect it)
	retired := &core.WikiEntity{Status: "retired"}
	assert.False(t, RaiseEntityStatus(retired, core.WikiEntityProposed))
	assert.Equal(t, "retired", retired.Status)

	// nil / empty target are no-ops
	assert.False(t, RaiseEntityStatus(nil, core.WikiEntityPublished))
	assert.False(t, RaiseEntityStatus(e, ""))
}

func TestEntityUpsert_TypeConflictFilesProposal(t *testing.T) {
	upsertSetup(t)
	ctx := upsertCtx()
	const kb = "kb-conflict"

	existing := &core.WikiEntity{}
	existing.ID = "ent-conf"
	existing.KbID = kb
	existing.Name = "Acme"
	existing.Type = "organization"
	existing.Status = core.WikiEntityReviewed
	require.NoError(t, orm.Create(ctx, existing))

	res, err := EntityUpsert(ctx, EntityUpsertInput{
		KbID: kb, Name: "Acme", Type: "product", Description: "a product line",
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.False(t, res.Created)
	assert.Equal(t, "organization", res.Entity.Type, "existing type wins the fold")

	// a conflict proposal is filed, carrying the extracted_type the apply
	// action reads (governance_apply.go: applyEntityConflictProposal)
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})
	gov, err := orm.SearchV2(ctx, orm.NewQuery().
		Filter(orm.TermQuery("article_id", "ent-conf")).Size(10))
	require.NoError(t, err)
	props, _, err := elastic.DecodeHits[core.WikiGovernanceProposal](gov)
	require.NoError(t, err)
	require.Len(t, props, 1)
	assert.Equal(t, core.WikiGovernanceEntityConflict, props[0].Type)
	assert.Equal(t, "product", props[0].Evidence["extracted_type"])

	// case-differing type is NOT a conflict (EqualFold, not !=)
	_, err = EntityUpsert(ctx, EntityUpsertInput{
		KbID: kb, Name: "Acme", Type: "Organization", Description: "updated",
	})
	require.NoError(t, err)

	// count entity_conflict proposals for this anchor: still exactly one —
	// the case-differing write must not file a second. (Unfiltered read +
	// in-memory filter: the sqlite test backend's TermQuery on article_id is
	// flaky across back-to-back writes, so count over the full set.)
	orm.WithModel(ctx, &core.WikiGovernanceProposal{})
	gov2, err := orm.SearchV2(ctx, orm.NewQuery().Size(100))
	require.NoError(t, err)
	props2, _, err := elastic.DecodeHits[core.WikiGovernanceProposal](gov2)
	require.NoError(t, err)
	conflicts := 0
	for _, p := range props2 {
		if p.ArticleID == "ent-conf" && p.Type == core.WikiGovernanceEntityConflict {
			conflicts++
		}
	}
	assert.Equal(t, 1, conflicts, "a case-differing type must not file a second conflict")
}
