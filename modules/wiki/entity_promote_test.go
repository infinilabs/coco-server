/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package wiki

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"infini.sh/coco/core"
	"infini.sh/framework/core/elastic"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/modules/sqlite"
)

var promoteStoreOnce sync.Once

func promoteSetup(t *testing.T) {
	t.Helper()
	promoteStoreOnce.Do(func() {
		handler := &sqlite.SQLiteORM{Config: sqlite.SQLiteConfig{
			Enabled: true,
			DBPath:  filepath.Join(t.TempDir(), "wiki-entity-promote.db"),
		}}
		if err := handler.Open(); err != nil {
			panic(err)
		}
		for _, s := range []struct {
			model interface{}
			index string
		}{
			{core.WikiEntity{}, "wiki-entity-promote"},
			{core.WikiArticle{}, "wiki-article-promote"},
			{core.WikiKnowledgeBase{}, "wiki-kb-promote"},
		} {
			if err := handler.RegisterSchemaWithName(s.model, s.index); err != nil {
				panic(err)
			}
		}
		orm.Register("sqlite-wiki-entity-promote-test", handler)
	})
}

func TestPromoteTopicEntities(t *testing.T) {
	promoteSetup(t)
	kb := &core.WikiKnowledgeBase{}
	kb.ID = "kb-promote"
	propagationWrite(t, kb)

	// pre-existing entity: "美心集团" already in the pool — promotion must
	// absorb rather than stack a twin
	existing := &core.WikiEntity{}
	existing.ID = "ent-promote-existing"
	existing.KbID = kb.ID
	existing.Name = "美心集团"
	existing.Type = "organization"
	existing.Status = core.WikiEntityReviewed
	existing.Aliases = []string{"Maxim's"}
	propagationWrite(t, existing)

	ctx := orm.NewContext()
	ctx.DirectAccess()

	types := map[string]string{"奇华月饼": "product", "美心集团": "organization"}
	claims := []compileStatement{
		{DocID: "d1", Claim: "奇华月饼是美心集团旗下的港式月饼品牌，主打低端市场"},
		{DocID: "d2", Claim: "与美心集团无关的其他主张"},
	}
	descs := entityDescriptionsFromStatements(
		[]string{"美心集团", "奇华月饼", "陈锡培"}, claims, "奇华月饼专题摘要")
	sources := entitySourcesFromStatements(
		[]string{"美心集团", "奇华月饼", "陈锡培"}, claims, map[string]string{"d1": "月饼文档", "d2": "其他文档"})
	n := promoteTopicEntities(ctx, kb.ID, []string{"美心集团", "奇华月饼", "  ", "陈锡培"}, types, descs, sources)
	// 美心集团 exists (skipped), 奇华月饼 typed product, 陈锡培 untyped → concept
	assert.Equal(t, 2, n)

	// typed entity landed with the LLM type
	typed := findKBEntityByNameOrAlias(ctx, "奇华月饼", kb.ID)
	require.NotNil(t, typed, "typed entity must be promoted")
	assert.Equal(t, "product", typed.Type)
	assert.Equal(t, core.WikiEntityProposed, typed.Status)
	// grounded description: the first claim naming the entity, not the
	// later unrelated one
	assert.Equal(t, "奇华月饼是美心集团旗下的港式月饼品牌，主打低端市场", typed.Description)
	// grounded sources: every claim naming the entity contributes its doc
	require.Len(t, typed.Sources, 1, "奇华月饼 must carry the naming doc as source")
	assert.Equal(t, "d1", typed.Sources[0].DocID)
	assert.Equal(t, "月饼文档", typed.Sources[0].Title)

	// untyped entity fell back to concept (person typing absent in this
	// test because the map lacks the name — fallback covers LLM misses)
	fallback := findKBEntityByNameOrAlias(ctx, "陈锡培", kb.ID)
	require.NotNil(t, fallback, "untyped entity must still be promoted")
	assert.Equal(t, "concept", fallback.Type)

	// duplicate guard: re-running the same promotion is a no-op
	n2 := promoteTopicEntities(ctx, kb.ID, []string{"美心集团", "奇华月饼", "陈锡培"}, types, descs, sources)
	assert.Equal(t, 0, n2, "second run must absorb every name")

	// idempotent pool: exactly one row per name
	eres, err := orm.SearchV2(ctx, orm.NewQuery().Filter(orm.TermQuery("kb_id", kb.ID)).Size(10))
	require.NoError(t, err)
	pool, _, derr := elastic.DecodeHits[core.WikiEntity](eres)
	require.NoError(t, derr)
	assert.Len(t, pool, 3, "pool must stay one-row-per-concept")
}

// Last-resort guard: a name with neither a naming claim nor a summary
// fallback must NOT land as a description-less shell. A bare shell would
// freeze forever (the name guard skips it on every later promote/extract
// pass) and only clog the governance queue as an unfillable entity_enrich.
func TestPromoteTopicEntities_SkipsBareShell(t *testing.T) {
	promoteSetup(t)
	kb := &core.WikiKnowledgeBase{}
	kb.ID = "kb-promote-shell"
	propagationWrite(t, kb)

	ctx := orm.NewContext()
	ctx.DirectAccess()

	// empty description in the map (the entityDescriptionsFromStatements
	// result when a name has no claim and the summary fallback is empty)
	n := promoteTopicEntities(ctx, kb.ID, []string{"无素材概念"}, nil, map[string]string{"无素材概念": ""}, nil)
	assert.Equal(t, 0, n)
	assert.Nil(t, findKBEntityByNameOrAlias(ctx, "无素材概念", kb.ID), "bare shell must not be promoted")
}
