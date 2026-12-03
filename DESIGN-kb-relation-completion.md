# KB 级实体关系独立补全 — 设计方案

> 状态：提案（待评审）
> 关联：实体链路三重断裂排查（2026-12-02）、抽取链路三 bug 修复（82d9cd27/ad351564）、悬空边修复四件套（75a4905f/d1dac253）

## 1. 背景与问题

实体关系（`WikiEntityRelation`）当前由两条摄入链路「顺带」产出，但都不该是它的产出源：

| 链路 | 产实体 | 产关系 | 结构性问题 |
|---|---|---|---|
| 数据源同步 `extract_entities` | ✅ | ✅（脏） | 时机错配（KB 未成型）、视角错配（逐文档）、生命周期错配（原始提及 ≠ 规范实体） |
| 知识编译 `promoteTopicEntities` | ✅ | ❌（`EntityUpsertInput.Relations` 未传） | 单页归纳视角，`KeyEntities` 只有名字，无关系线索 |

结果：实体列表里「有的有关系、有的没有」，且 extract 产的关系质量差（实测 17 条边仅 2 条指向本 KB，6 条跨 KB、6 条 kb-less、2 条悬空；24 条 `product` 的 `relates_to` 违规边）。

**结论**：关系是「实体池」层面的资产，需要 KB 成型后的全局视角 + 词表约束。应把它从两条摄入链路剥离，交给一个独立的 KB 级 pass。

## 2. 设计目标与原则

1. **单点产关系**：关系只由一个 KB 级步骤产，消除双链路不对称。
2. **词表约束贯穿**：复用 `SanitizeEntityAgainstSchema`，只允许词表声明的关系类型 + target_type。
3. **KB 范围封闭**：关系 target 强制为本 KB 内实体（`TermQuery("kb_id", kbID)`），杜绝跨 KB 污染与悬空。
4. **幂等可重跑**：dedup by `(target_id + relation + provenance)`，重跑不重复产；已确认边不覆盖。
5. **人工可审**：新产关系走治理/人工 review，不静默覆盖人工已审过的边。

## 3. 架构定位

```
[数据源同步 extract]  ──实体──┐
                             ├──> KB 实体池（reconcile 收敛）──┐
[知识编译 promote]  ──实体──┘                                ├──> KB 级关系补全 ──关系──> 图谱/实体tab
[本体词表 schema]  ──────────────────────────────────────────┘      （候选对→LLM→sanitize→写边）
```

关系补全消费「已收敛的实体池」+「词表」，输出「词表合法、KB 封闭的关系边」。它不碰实体身份、不碰描述/sources，只做关系这一个维度。

## 4. 触发时机

| 触发 | 形式 | 说明 |
|---|---|---|
| **主触发（增量）** | 编译提案 `applyTopicProposal` 收尾，`promoteTopicEntities`（其内部已 `ReconcileEntityTwins`）之后 | 只对「本轮新 promote 的实体」生成候选对，成本可控 |
| **手动触发（全量）** | `POST /wiki/kb/:id/_complete_relations`（对齐 `relinkKBMentions` 先例） | 全 KB 实体补全，幂等 |
| **可选** | 数据源绑 KB / 词表变更后 | 词表变了，重跑以套新约束 |

建议先落手动 API 验证质量，再挂自动增量。

## 5. 候选对生成（成本控制核心）

全 KB 实体两两组合是 O(n²)，不可行。候选对从「已有共现信号」生成，LLM 只对候选对做关系类型判断：

1. **文章共现**：同一篇文章的 `KeyEntities`（编译已把它们归到同一主题）两两配对——最强信号。
2. **共享文档**：`mentions` 边指向同一篇文档的实体对（实体 A/B 都提及文章 D）。
3. **已有关系增强**：extract 已产的关系边作为「已确认边」直接跳过（或作为 LLM 的强先验），不重复抽。

候选对去重、排除已确认边后，交给 LLM 三分类：`{relation, confidence}` / `null`（无关系）/ `uncertain`（低置信，弃）。

**增量策略**：只对「新实体 × 全体」+「新实体 × 新实体」生成候选对，已判断过的对用 badger 指纹缓存（对齐 compile 的缓存手法）。

## 6. 关系抽取流程

```
候选对 (A, B, A.desc, B.desc, A 类型词表关系+target_type)
   │
   └─> LLM：判断 A→B 是否构成词表声明的关系
         输出 {relation, target_type, confidence} 或 null
   │
   └─> 词表校验（SanitizeEntityAgainstSchema）
         未声明关系 / target_type 不符 / cardinality 溢出 → drop
   │
   └─> 写边（KB 封闭 + dedup + provenance=补全轮次标识）
```

**LLM 输入要点**（对齐 `vocabularySection` 的思路）：
- 只注入该实体类型在词表里声明的关系名 + target_type 约束，禁止自由发挥泛化 `relates_to`（这正是 extract 抽脏的根源）。
- 提供 A/B 的 description 与类型，避免仅凭名字臆断。
- 明确「无关系是合法输出」，降低幻觉边。

## 7. 词表约束与写边（复用件）

写边逻辑直接复用/抽取 `writeRelationEdges`（processor.go:662）的成熟部分，改三处：

| 原 extract 行为 | 新 KB 级补全行为 |
|---|---|
| `byName`（batch 内 name→entity）resolve target | `scanEntities(TermQuery("kb_id", kbID))` 严格限 KB |
| provenance = 来源文档 ID | provenance = 补全轮次标识（可追溯、可回滚） |
| 逐文档触发 | KB 级批量触发 |

其余 `prune 悬空 → sanitize → dedup → orm.Update` 流程原样复用。

## 8. 存量脏边收敛

现有 extract 产的脏边（跨 KB、悬空、违规 `relates_to`）分两步清：

1. **违规边**：跑一次 `SanitizeEntityAgainstSchema` 清理未声明关系（当前 reprocess 已逐步自愈）。
2. **跨 KB / 悬空边**：跑一次 target 校验，drop 非本 KB target（`entityTypeByID` 查不到或 kb_id ≠ 本 KB）。

提供一个 `POST /wiki/kb/:id/_prune_relations` 手动清理口，或随数据源 reprocess 自愈。

## 9. 可复用 / 改造 / 退役清单

| 现有代码 | 处置 |
|---|---|
| `SanitizeEntityAgainstSchema`（ontology_schema.go:684） | ✅ 直接复用（词表校验） |
| `ReconcileEntityTwins`（entity_reconcile.go:59） | ✅ 直接复用（补全前收敛身份） |
| `scanEntities` + `TermQuery("kb_id")` | ✅ 直接复用（KB 封闭扫描） |
| `entityTypeByID` | ✅ 直接复用（target 类型查） |
| `retargetEdgeList` / `mergeEntityRows`（entity_merge.go） | ✅ 直接复用（边维护通用件） |
| `decorateRelationEdge` | ✅ 直接复用（图谱展示装饰） |
| `writeRelationEdges`（processor.go:662） | 🔧 抽取为通用 `writeKbRelationEdges`，改 target 解析为 KB 封闭 |
| `relinkKBMentions`（ontology_schema.go:866） | 📖 作为 KB 级回补先例参照 |
| extract 的 `writeRelationEdges` 调用 + 悬空边 prune | ⏳ 若决定砍数据源级抽关系，退役；否则保留（仍在产脏） |

## 10. 风险与成本

- **LLM 成本**：候选对 × prompt，靠「共现信号 + 增量 + 缓存」控住；全量补全时需设每轮上限。
- **apply 延迟**：挂 `applyTopicProposal` 收尾会增加编译提案 apply 时间，需异步化或设上限。
- **准确率**：关系抽取本质是语义判断，必须走 proposed 状态 + 人工 review，不能 auto-approve。

## 11. 分阶段落地

1. **阶段一**：抽 `writeKbRelationEdges` 通用件 + 手动 API `_complete_relations`（先验证质量）。
2. **阶段二**：挂到 `applyTopicProposal` 收尾（增量，只对新 promote 实体）。
3. **阶段三**：存量清理 `_prune_relations` + 评估是否退役 extract 关系写边。

## 12. 待定问题（提 medcl）

1. 数据源级 extract 是否**彻底不产关系**（只抽实体+描述+sources）？还是保留但降权？
2. 关系补全的 LLM 用哪个 model？置信度阈值多少算「确定」？
3. 全量补全的成本预算（每 KB 候选对上限）？
4. 补全产的关系，provenance 用「轮次标识」还是「支撑文档 ID」更利于追溯/回滚？
