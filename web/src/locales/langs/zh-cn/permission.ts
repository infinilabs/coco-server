const permission = {
  // 📁 文档
  document: '文档',
  'coco#document/create': '创建文档',
  'coco#document/read': '读取文档',
  'coco#document/update': '更新文档',
  'coco#document/delete': '删除文档',
  'coco#document/search': '搜索文档',

  // 📎 附件
  attachment: '附件',
  'coco#attachment/create': '创建附件',
  'coco#attachment/read': '读取附件',
  'coco#attachment/update': '更新附件',
  'coco#attachment/delete': '删除附件',
  'coco#attachment/search': '搜索附件',

  // 🔗 集成
  integration: '集成',
  'coco#integration/create': '创建集成',
  'coco#integration/read': '读取集成',
  'coco#integration/update': '更新集成',
  'coco#integration/delete': '删除集成',
  'coco#integration/search': '搜索集成',
  'coco#integration/view_suggest_topics': '查看推荐主题',
  'coco#integration/update_suggest_topics': '更新推荐主题',

  // 🔌 连接器
  connector: '连接器',
  'coco#connector/create': '创建连接器',
  'coco#connector/read': '读取连接器',
  'coco#connector/update': '更新连接器',
  'coco#connector/delete': '删除连接器',
  'coco#connector/search': '搜索连接器',

  // 🧩 模型提供商
  model_provider: '模型提供商',
  'coco#model_provider/create': '创建模型提供商',
  'coco#model_provider/read': '读取模型提供商',
  'coco#model_provider/update': '更新模型提供商',
  'coco#model_provider/delete': '删除模型提供商',
  'coco#model_provider/search': '搜索模型提供商',

  // 💬 会话
  session: '会话',
  'coco#session/create': '创建会话',
  'coco#session/read': '读取会话',
  'coco#session/update': '更新会话',
  'coco#session/delete': '删除会话',
  'coco#session/search': '搜索会话',
  'coco#session/view_single_session_history': '查看单个会话历史',
  'coco#session/view_all_session_history': '查看所有会话历史',

  // 🧠 AI 助手
  assistant: 'AI 助手',
  'coco#assistant/create': '创建 AI 助手',
  'coco#assistant/read': '读取 AI 助手',
  'coco#assistant/update': '更新 AI 助手',
  'coco#assistant/delete': '删除 AI 助手',
  'coco#assistant/search': '搜索 AI 助手',
  'coco#assistant/ask': '提问 AI 助手',
  'coco#assistant/quick_ai_access': '快速访问',

  // 🗃️ 数据源
  datasource: '数据源',
  'coco#datasource/create': '创建数据源',
  'coco#datasource/read': '读取数据源',
  'coco#datasource/update': '更新数据源',
  'coco#datasource/delete': '删除数据源',
  'coco#datasource/search': '搜索数据源',

  // 🌐 接入实例
  gateway_instance: '接入实例',
  'coco#gateway_instance/read': '读取接入实例',
  'coco#gateway_instance/search': '搜索接入实例',
  'coco#gateway_instance/update': '更新接入实例',
  'coco#gateway_instance/delete': '删除接入实例',

  // 🧠 长期记忆
  memory: '长期记忆',
  'coco#memory/create': '创建记忆',
  'coco#memory/read': '读取记忆',
  'coco#memory/update': '更新记忆',
  'coco#memory/delete': '删除记忆',

  // 🔎 远程联查 (RSA)
  rsa: '远程联查 (RSA)',
  'coco#rsa/create': '创建联查数据源',
  'coco#rsa/read': '读取联查数据源',
  'coco#rsa/update': '更新联查数据源',
  'coco#rsa/delete': '删除联查数据源',
  'coco#rsa/search': '搜索联查数据源',
  'coco#rsa/debug': '调试联查数据源',

  // 🧩 技能
  skill: '技能',
  'coco#skill/create': '创建技能',
  'coco#skill/read': '读取技能',
  'coco#skill/update': '更新技能',
  'coco#skill/delete': '删除技能',
  'coco#skill/search': '搜索技能',

  // 🧱 MCP 服务
  mcp_server: 'MCP 服务',
  'coco#mcp_server/create': '创建 MCP 服务',
  'coco#mcp_server/read': '读取 MCP 服务',
  'coco#mcp_server/update': '更新 MCP 服务',
  'coco#mcp_server/delete': '删除 MCP 服务',
  'coco#mcp_server/search': '搜索 MCP 服务',

  // 🔗 MCP 端点
  endpoint: 'MCP 端点',
  'mcp#endpoint/create': '创建 MCP 端点',
  'mcp#endpoint/read': '读取 MCP 端点',
  'mcp#endpoint/delete': '删除 MCP 端点',

  // 🛒 扩展商店
  'store:extensions': '扩展商店',
  'coco#store:extensions/create': '创建扩展',
  'coco#store:extensions/install': '安装扩展',
  'coco#store:extensions/read': '读取扩展',
  'coco#store:extensions/update': '更新扩展',
  'coco#store:extensions/delete': '删除扩展',
  'coco#store:extensions/search': '搜索扩展',
  'coco#store:extensions/reindex': '重新索引扩展',

  'clashx:proxy': '网络代理',
  'generic#clashx:proxy/read': '读取网络代理',
  'generic#clashx:proxy/update': '更新网络代理',

  // ⚙️ 系统
  system: '系统',
  'coco#system/read': '读取系统配置',
  'coco#system/update': '更新系统配置',

  // 🖥️ 系统运维（框架实例运维）
  'system:stats': '系统统计',
  'generic#system:stats/read': '读取系统统计',
  'system:queue': '系统队列',
  'generic#system:queue/read': '读取系统队列',
  'generic#system:queue/update': '更新系统队列',
  'generic#system:queue/delete': '删除系统队列',
  'system:config': '系统配置',
  'generic#system:config/read': '读取系统配置',
  'generic#system:config/update': '更新系统配置',
  'generic#system:config/delete': '删除系统配置',
  'system:pipeline': '系统管道',
  'generic#system:pipeline/read': '读取系统管道',
  'generic#system:pipeline/create': '创建系统管道',
  'generic#system:pipeline/update': '更新系统管道',
  'generic#system:pipeline/delete': '删除系统管道',
  'system:task': '系统任务',
  'generic#system:task/read': '读取系统任务',
  'generic#system:task/update': '更新系统任务',
  'generic#system:task/delete': '删除系统任务',
  'system:files': '本地数据文件',
  'generic#system:files/read': '读取本地数据文件',
  'generic#system:files/delete': '删除本地数据文件',
  'system:elasticsearch': '集群元数据',
  'generic#system:elasticsearch/read': '读取集群元数据',
  'system:debug': '系统调试',
  'generic#system:debug/read': '读取系统调试信息',

  // 🧭 搜索
  search: '搜索',
  'coco#search/search': '执行搜索',
  'coco#search/studio': '检索实验室',
  'coco#search/ops': '检索运营',

  // 🔐 通用安全
  'security:role': '角色',
  'generic#security:role/create': '创建角色',
  'generic#security:role/read': '读取角色',
  'generic#security:role/update': '更新角色',
  'generic#security:role/delete': '删除角色',
  'generic#security:role/search': '搜索角色',

  'security:permission': '权限',
  'generic#security:permission/read': '读取权限',

  'entity:card': '实体卡片',
  'generic#entity:card/read': '读取实体卡片',

  'entity:label': '实体标签',
  'generic#entity:label/read': '读取实体标签',

  'sharing': '资源分享',
  'generic#sharing/read': '读取资源分享',
  'generic#sharing/create': '创建资源分享',
  'generic#sharing/update': '更新资源分享',
  'generic#sharing/delete': '删除资源分享',
  'generic#sharing/search': '搜索资源分享',

  'security:authorization': '授权',
  'generic#security:authorization/read': '读取授权',
  'generic#security:authorization/create': '创建授权',
  'generic#security:authorization/update': '更新授权',
  'generic#security:authorization/delete': '删除授权',
  'generic#security:authorization/search': '搜索授权',

  'security:principal': '对象主体',
  'generic#security:principal/update': '更新对象主体',
  'generic#security:principal/search': '搜索对象主体',
  
  'security:user': '用户',
  'generic#security:user/create': '创建用户',
  'generic#security:user/read': '读取用户',
  'generic#security:user/update': '更新用户',
  'generic#security:user/delete': '删除用户',
  'generic#security:user/search': '搜索用户',

  'security:auth:api-token': 'API Token',
  'generic#security:auth:api-token/create': '创建 API Token',
  'generic#security:auth:api-token/update': '更新 API Token',
  'generic#security:auth:api-token/delete': '删除 API Token',
  'generic#security:auth:api-token/search': '搜索 API Token',

  'security:team': '团队',
  'generic#security:team/create': '创建团队',
  'generic#security:team/read': '读取团队',
  'generic#security:team/update': '更新团队',
  'generic#security:team/delete': '删除团队',

  'license': '授权',
  'generic#license/info': '查看授权信息',
  'generic#license/apply': '更新授权',

  'pipeline': 'Pipeline',
  'generic#pipeline/admin': '管理 Pipeline 任务',
  'generic#pipeline/create': '创建 Pipeline',
  'generic#pipeline/read': '读取 Pipeline',
  'generic#pipeline/update': '更新 Pipeline',
  'generic#pipeline/delete': '删除 Pipeline',
  'generic#pipeline/search': '搜索 Pipeline',

  // 📚 Wiki 知识库
  wiki_workspace: '工作空间',
  'coco#wiki_workspace/create': '创建工作空间',
  'coco#wiki_workspace/read': '读取工作空间',
  'coco#wiki_workspace/update': '更新工作空间',
  'coco#wiki_workspace/delete': '删除工作空间',
  'coco#wiki_workspace/search': '搜索工作空间',

  wiki_kb: '知识库',
  'coco#wiki_kb/create': '创建知识库',
  'coco#wiki_kb/read': '读取知识库',
  'coco#wiki_kb/update': '更新知识库',
  'coco#wiki_kb/delete': '删除知识库',
  'coco#wiki_kb/search': '搜索知识库',

  wiki_article: '文章',
  'coco#wiki_article/create': '创建文章',
  'coco#wiki_article/read': '读取文章',
  'coco#wiki_article/update': '更新文章',
  'coco#wiki_article/delete': '删除文章',
  'coco#wiki_article/search': '搜索文章',

  wiki_bookmark: '书签',
  'coco#wiki_bookmark/create': '创建书签',
  'coco#wiki_bookmark/read': '读取书签',
  'coco#wiki_bookmark/update': '更新书签',
  'coco#wiki_bookmark/delete': '删除书签',
  'coco#wiki_bookmark/search': '搜索书签',

  wiki_comment: '评论',
  'coco#wiki_comment/create': '创建评论',
  'coco#wiki_comment/read': '读取评论',
  'coco#wiki_comment/update': '更新评论',
  'coco#wiki_comment/delete': '删除评论',
  'coco#wiki_comment/search': '搜索评论',

  wiki_entity: '实体',
  'coco#wiki_entity/create': '创建实体',
  'coco#wiki_entity/read': '读取实体',
  'coco#wiki_entity/update': '更新实体',
  'coco#wiki_entity/delete': '删除实体',
  'coco#wiki_entity/search': '搜索实体',

  wiki_governance: '治理',
  'coco#wiki_governance/create': '创建治理提案',
  'coco#wiki_governance/read': '读取治理提案',
  'coco#wiki_governance/update': '更新治理提案',
  'coco#wiki_governance/delete': '删除治理提案',
  'coco#wiki_governance/search': '搜索治理提案',

  wiki_like: '点赞',
  'coco#wiki_like/create': '点赞',
  'coco#wiki_like/read': '读取点赞',
  'coco#wiki_like/update': '更新点赞',
  'coco#wiki_like/delete': '取消点赞',
  'coco#wiki_like/search': '搜索点赞',

  wiki_notification: '通知',
  'coco#wiki_notification/create': '创建通知',
  'coco#wiki_notification/read': '读取通知',
  'coco#wiki_notification/update': '更新通知',
  'coco#wiki_notification/delete': '删除通知',
  'coco#wiki_notification/search': '搜索通知',

  // 🧭 其他
  cancel_session: '取消会话'
};

export default permission;
