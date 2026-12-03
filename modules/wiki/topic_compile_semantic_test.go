/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infini.ltd */

package wiki

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"infini.sh/coco/core"
)

// mockEmbedding returns orthogonal vectors keyed by the leading name of the
// reduced-key text, so same-subject keys are cosine-1 and different subjects
// are cosine-0.
type mockEmbedding struct{}

func (m *mockEmbedding) CreateEmbedding(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		name := strings.SplitN(t, "\n", 2)[0]
		switch {
		case strings.Contains(name, "考勤") || strings.Contains(name, "加班"):
			out[i] = []float32{1, 0, 0, 0}
		case strings.Contains(name, "保密") || strings.Contains(name, "安全"):
			out[i] = []float32{0, 1, 0, 0}
		case strings.Contains(name, "个税"):
			out[i] = []float32{0, 0, 1, 0}
		default:
			out[i] = []float32{0, 0, 0, 1}
		}
	}
	return out, nil
}

func injectSemanticMock(t *testing.T) {
	t.Helper()
	setupCompileOpsKV(t) // registers the in-memory kv handler the embedding cache needs
	oldResolve := topicResolveEmbeddingModelFn
	oldClient := topicEmbeddingClientFn
	t.Cleanup(func() {
		topicResolveEmbeddingModelFn = oldResolve
		topicEmbeddingClientFn = oldClient
	})
	topicResolveEmbeddingModelFn = func() *core.ModelId {
		return &core.ModelId{ProviderID: "p", ID: "emb"}
	}
	topicEmbeddingClientFn = func(*core.ModelId) (embeddingClient, error) {
		return &mockEmbedding{}, nil
	}
}

func TestClusterTopicsSemanticGroupsBySimilarity(t *testing.T) {
	injectSemanticMock(t)
	reduced := []ReducedKey{
		{Kind: "concept", Name: "考勤制度", Statements: []ReducedStatement{
			{DocID: "d1", Text: "考勤打卡规则"}, {DocID: "d1", Text: "考勤异常处理"}, {DocID: "d1", Text: "考勤月度汇总"},
		}},
		{Kind: "concept", Name: "加班管理", Statements: []ReducedStatement{
			{DocID: "d2", Text: "加班审批流程"}, {DocID: "d2", Text: "加班时长计算"}, {DocID: "d2", Text: "加班调休规则"},
		}},
		{Kind: "concept", Name: "保密制度", Statements: []ReducedStatement{
			{DocID: "d3", Text: "保密等级划分"}, {DocID: "d3", Text: "保密协议签署"}, {DocID: "d3", Text: "保密违规处理"},
		}},
		{Kind: "concept", Name: "信息安全", Statements: []ReducedStatement{
			{DocID: "d4", Text: "安全基线配置"}, {DocID: "d4", Text: "安全审计要求"}, {DocID: "d4", Text: "安全事件响应"},
		}},
		{Kind: "concept", Name: "个税扣除", Statements: []ReducedStatement{
			{DocID: "d5", Text: "个税专项扣除"}, {DocID: "d5", Text: "个税申报流程"}, {DocID: "d5", Text: "个税汇算清缴"},
		}},
	}
	clusters, err := clusterTopicsSemantic(context.Background(), reduced, 30)
	if err != nil {
		t.Fatalf("semantic cluster: %v", err)
	}
	if len(clusters) != 3 {
		t.Fatalf("expected 3 topics, got %d", len(clusters))
	}

	groupOf := func(name string) *topicCluster {
		for _, c := range clusters {
			for _, k := range c.Keys {
				if k.Name == name {
					return c
				}
			}
		}
		return nil
	}

	ca, jb := groupOf("考勤制度"), groupOf("加班管理")
	if ca == nil || jb == nil || ca != jb {
		t.Errorf("考勤制度 and 加班管理 must share a cluster")
	}
	bm, aq := groupOf("保密制度"), groupOf("信息安全")
	if bm == nil || aq == nil || bm != aq {
		t.Errorf("保密制度 and 信息安全 must share a cluster")
	}
	if ca != nil && bm != nil && ca == bm {
		t.Errorf("考勤 cluster must differ from 保密 cluster")
	}
	gs := groupOf("个税扣除")
	if gs == nil || gs == ca || gs == bm {
		t.Errorf("个税扣除 must be its own cluster")
	}
}

func TestClusterTopicsSemanticSplitsOversizedCluster(t *testing.T) {
	injectSemanticMock(t)
	// 10 same-subject keys across 10 distinct docs: without the per-cluster
	// doc cap they would all collapse into one giant page.
	reduced := make([]ReducedKey, 10)
	for i := range reduced {
		reduced[i] = ReducedKey{
			Kind: "concept",
			Name: fmt.Sprintf("制度%d", i),
			Statements: []ReducedStatement{
				{DocID: fmt.Sprintf("d%d", i), Text: "制度条文一"},
				{DocID: fmt.Sprintf("d%d", i), Text: "制度条文二"},
				{DocID: fmt.Sprintf("d%d", i), Text: "制度条文三"},
			},
		}
	}
	clusters, err := clusterTopicsSemantic(context.Background(), reduced, 30)
	if err != nil {
		t.Fatalf("semantic cluster: %v", err)
	}
	if len(clusters) < 2 {
		t.Fatalf("expected ≥2 clusters (oversized cluster must split), got %d", len(clusters))
	}
	for _, c := range clusters {
		if len(c.Docs) > topicClusterMaxDocs {
			t.Errorf("cluster docs=%d exceeds cap %d", len(c.Docs), topicClusterMaxDocs)
		}
	}
}
