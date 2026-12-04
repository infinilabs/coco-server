const permission = {
  // 📁 Document
  document: 'Document',
  'coco#document/create': 'Create Document',
  'coco#document/read': 'Read Document',
  'coco#document/update': 'Update Document',
  'coco#document/delete': 'Delete Document',
  'coco#document/search': 'Search Document',

  // 📎 Attachment
  attachment: 'Attachment',
  'coco#attachment/create': 'Create Attachment',
  'coco#attachment/read': 'Read Attachment',
  'coco#attachment/update': 'Update Attachment',
  'coco#attachment/delete': 'Delete Attachment',
  'coco#attachment/search': 'Search Attachment',

  // 🔗 Integration
  integration: 'Integration',
  'coco#integration/create': 'Create Integration',
  'coco#integration/read': 'Read Integration',
  'coco#integration/update': 'Update Integration',
  'coco#integration/delete': 'Delete Integration',
  'coco#integration/search': 'Search Integration',
  'coco#integration/view_suggest_topics': 'View Suggested Topics',
  'coco#integration/update_suggest_topics': 'Update Suggested Topics',

  // 🔌 Connector
  connector: 'Connector',
  'coco#connector/create': 'Create Connector',
  'coco#connector/read': 'Read Connector',
  'coco#connector/update': 'Update Connector',
  'coco#connector/delete': 'Delete Connector',
  'coco#connector/search': 'Search Connector',

  // 🧩 Model Provider
  model_provider: 'Model Provider',
  'coco#model_provider/create': 'Create Model Provider',
  'coco#model_provider/read': 'Read Model Provider',
  'coco#model_provider/update': 'Update Model Provider',
  'coco#model_provider/delete': 'Delete Model Provider',
  'coco#model_provider/search': 'Search Model Provider',

  // 💬 Session
  session: 'Session',
  'coco#session/create': 'Create Session',
  'coco#session/read': 'Read Session',
  'coco#session/update': 'Update Session',
  'coco#session/delete': 'Delete Session',
  'coco#session/search': 'Search Session',
  'coco#session/view_single_session_history': 'View Single Session History',
  'coco#session/view_all_session_history': 'View All Session History',

  // 🧠 Assistant
  assistant: 'AI Assistant',
  'coco#assistant/create': 'Create AI Assistant',
  'coco#assistant/read': 'Read AI Assistant',
  'coco#assistant/update': 'Update AI Assistant',
  'coco#assistant/delete': 'Delete AI Assistant',
  'coco#assistant/search': 'Search AI Assistant',
  'coco#assistant/ask': 'Ask AI Assistant',
  'coco#assistant/quick_ai_access': 'Quick AI Access',

  // 🗃️ Datasource
  datasource: 'Datasource',
  'coco#datasource/create': 'Create Datasource',
  'coco#datasource/read': 'Read Datasource',
  'coco#datasource/update': 'Update Datasource',
  'coco#datasource/delete': 'Delete Datasource',
  'coco#datasource/search': 'Search Datasource',

  // 🌐 Gateway Instance
  gateway_instance: 'Gateway Instance',
  'coco#gateway_instance/read': 'Read Gateway Instance',
  'coco#gateway_instance/search': 'Search Gateway Instance',
  'coco#gateway_instance/update': 'Update Gateway Instance',
  'coco#gateway_instance/delete': 'Delete Gateway Instance',

  // 🧠 Memory
  memory: 'Memory',
  'coco#memory/create': 'Create Memory',
  'coco#memory/read': 'Read Memory',
  'coco#memory/update': 'Update Memory',
  'coco#memory/delete': 'Delete Memory',

  // 🔎 Remote Search (RSA)
  rsa: 'Remote Search (RSA)',
  'coco#rsa/create': 'Create Remote Source',
  'coco#rsa/read': 'Read Remote Source',
  'coco#rsa/update': 'Update Remote Source',
  'coco#rsa/delete': 'Delete Remote Source',
  'coco#rsa/search': 'Search Remote Source',
  'coco#rsa/debug': 'Debug Remote Source',

  // 🧩 Skill
  skill: 'Skill',
  'coco#skill/create': 'Create Skill',
  'coco#skill/read': 'Read Skill',
  'coco#skill/update': 'Update Skill',
  'coco#skill/delete': 'Delete Skill',
  'coco#skill/search': 'Search Skill',

  // 🧱 MCP Server
  mcp_server: 'MCP Server',
  'coco#mcp_server/create': 'Create MCP Server',
  'coco#mcp_server/read': 'Read MCP Server',
  'coco#mcp_server/update': 'Update MCP Server',
  'coco#mcp_server/delete': 'Delete MCP Server',
  'coco#mcp_server/search': 'Search MCP Server',

  // 🔗 MCP Endpoint
  endpoint: 'MCP Endpoint',
  'mcp#endpoint/create': 'Create MCP Endpoint',
  'mcp#endpoint/read': 'Read MCP Endpoint',
  'mcp#endpoint/delete': 'Delete MCP Endpoint',

  // 🛒 Store Extensions
  'store:extensions': 'Store Extensions',
  'coco#store:extensions/create': 'Create Extension',
  'coco#store:extensions/install': 'Install Extension',
  'coco#store:extensions/read': 'Read Extension',
  'coco#store:extensions/update': 'Update Extension',
  'coco#store:extensions/delete': 'Delete Extension',
  'coco#store:extensions/search': 'Search Extensions',
  'coco#store:extensions/reindex': 'Reindex Extensions',

  'clashx:proxy': 'Proxy',
  'generic#clashx:proxy/read': 'Read Proxy',
  'generic#clashx:proxy/update': 'Update Proxy',

  // ⚙️ System
  system: 'System',
  'coco#system/read': 'Read System Config',
  'coco#system/update': 'Update System Config',

  // 🖥️ System Ops (framework instance ops)
  'system:stats': 'System Stats',
  'generic#system:stats/read': 'Read System Stats',
  'system:queue': 'System Queue',
  'generic#system:queue/read': 'Read System Queue',
  'generic#system:queue/update': 'Update System Queue',
  'generic#system:queue/delete': 'Delete System Queue',
  'system:config': 'System Config',
  'generic#system:config/read': 'Read System Config',
  'generic#system:config/update': 'Update System Config',
  'generic#system:config/delete': 'Delete System Config',
  'system:pipeline': 'System Pipeline',
  'generic#system:pipeline/read': 'Read System Pipeline',
  'generic#system:pipeline/create': 'Create System Pipeline',
  'generic#system:pipeline/update': 'Update System Pipeline',
  'generic#system:pipeline/delete': 'Delete System Pipeline',
  'system:task': 'System Task',
  'generic#system:task/read': 'Read System Task',
  'generic#system:task/update': 'Update System Task',
  'generic#system:task/delete': 'Delete System Task',
  'system:files': 'Local Data Files',
  'generic#system:files/read': 'Read Local Data Files',
  'generic#system:files/delete': 'Delete Local Data Files',
  'system:elasticsearch': 'Cluster Metadata',
  'generic#system:elasticsearch/read': 'Read Cluster Metadata',
  'system:debug': 'System Debug',
  'generic#system:debug/read': 'Read System Debug Info',

  // 🧭 Search
  search: 'Search',
  'coco#search/search': 'Execute Search',
  'coco#search/studio': 'Search Lab',
  'coco#search/ops': 'Search Ops',

  // 🔐 Generic Security
  'security:role': 'Role',
  'generic#security:role/create': 'Create Role',
  'generic#security:role/read': 'Read Role',
  'generic#security:role/update': 'Update Role',
  'generic#security:role/delete': 'Delete Role',
  'generic#security:role/search': 'Search Role',

  'security:permission': 'Permission',
  'generic#security:permission/read': 'Read Permission',

  'entity:card': 'Entity Card',
  'generic#entity:card/read': 'Read Entity Card',

  'entity:label': 'Entity Label',
  'generic#entity:label/read': 'Read Entity Label',

  'sharing': 'Sharing',
  'generic#sharing/read': 'Read Sharing',
  'generic#sharing/create': 'Create Sharing',
  'generic#sharing/update': 'Update Sharing',
  'generic#sharing/delete': 'Delete Sharing',
  'generic#sharing/search': 'Search Sharing',

  'security:authorization': 'Authorization',
  'generic#security:authorization/read': 'Read Authorization',
  'generic#security:authorization/create': 'Create Authorization',
  'generic#security:authorization/update': 'Update Authorization',
  'generic#security:authorization/delete': 'Delete Authorization',
  'generic#security:authorization/search': 'Search Authorization',

  'security:principal': 'Principal',
  'generic#security:principal/update': 'Update Principal',
  'generic#security:principal/search': 'Search Principal',

  'security:user': 'User',
  'generic#security:user/create': 'Create User',
  'generic#security:user/read': 'Read User',
  'generic#security:user/update': 'Update User',
  'generic#security:user/delete': 'Delete User',
  'generic#security:user/search': 'Search User',

  'security:auth:api-token': 'API Token',
  'generic#security:auth:api-token/create': 'Create API Token',
  'generic#security:auth:api-token/update': 'Update API Token',
  'generic#security:auth:api-token/delete': 'Delete API Token',
  'generic#security:auth:api-token/search': 'Search API Token',

  'security:team': 'Team',
  'generic#security:team/create': 'Create Team',
  'generic#security:team/read': 'Read Team',
  'generic#security:team/update': 'Update Team',
  'generic#security:team/delete': 'Delete Team',

  'license': 'License',
  'generic#license/info': 'View License Info',
  'generic#license/apply': 'Apply License',

  'pipeline': 'Pipeline',
  'generic#pipeline/admin': 'Manage Pipeline Tasks',
  'generic#pipeline/create': 'Create Pipeline',
  'generic#pipeline/read': 'Read Pipeline',
  'generic#pipeline/update': 'Update Pipeline',
  'generic#pipeline/delete': 'Delete Pipeline',
  'generic#pipeline/search': 'Search Pipeline',

  // 📚 Wiki
  wiki_workspace: 'Workspace',
  'coco#wiki_workspace/create': 'Create Workspace',
  'coco#wiki_workspace/read': 'Read Workspace',
  'coco#wiki_workspace/update': 'Update Workspace',
  'coco#wiki_workspace/delete': 'Delete Workspace',
  'coco#wiki_workspace/search': 'Search Workspace',

  wiki_kb: 'Knowledge Base',
  'coco#wiki_kb/create': 'Create Knowledge Base',
  'coco#wiki_kb/read': 'Read Knowledge Base',
  'coco#wiki_kb/update': 'Update Knowledge Base',
  'coco#wiki_kb/delete': 'Delete Knowledge Base',
  'coco#wiki_kb/search': 'Search Knowledge Base',

  wiki_article: 'Article',
  'coco#wiki_article/create': 'Create Article',
  'coco#wiki_article/read': 'Read Article',
  'coco#wiki_article/update': 'Update Article',
  'coco#wiki_article/delete': 'Delete Article',
  'coco#wiki_article/search': 'Search Article',

  wiki_bookmark: 'Bookmark',
  'coco#wiki_bookmark/create': 'Create Bookmark',
  'coco#wiki_bookmark/read': 'Read Bookmark',
  'coco#wiki_bookmark/update': 'Update Bookmark',
  'coco#wiki_bookmark/delete': 'Delete Bookmark',
  'coco#wiki_bookmark/search': 'Search Bookmark',

  wiki_comment: 'Comment',
  'coco#wiki_comment/create': 'Create Comment',
  'coco#wiki_comment/read': 'Read Comment',
  'coco#wiki_comment/update': 'Update Comment',
  'coco#wiki_comment/delete': 'Delete Comment',
  'coco#wiki_comment/search': 'Search Comment',

  wiki_entity: 'Entity',
  'coco#wiki_entity/create': 'Create Entity',
  'coco#wiki_entity/read': 'Read Entity',
  'coco#wiki_entity/update': 'Update Entity',
  'coco#wiki_entity/delete': 'Delete Entity',
  'coco#wiki_entity/search': 'Search Entity',

  wiki_governance: 'Governance',
  'coco#wiki_governance/create': 'Create Governance Proposal',
  'coco#wiki_governance/read': 'Read Governance Proposal',
  'coco#wiki_governance/update': 'Update Governance Proposal',
  'coco#wiki_governance/delete': 'Delete Governance Proposal',
  'coco#wiki_governance/search': 'Search Governance Proposal',

  wiki_like: 'Like',
  'coco#wiki_like/create': 'Like',
  'coco#wiki_like/read': 'Read Like',
  'coco#wiki_like/update': 'Update Like',
  'coco#wiki_like/delete': 'Unlike',
  'coco#wiki_like/search': 'Search Like',

  wiki_notification: 'Notification',
  'coco#wiki_notification/create': 'Create Notification',
  'coco#wiki_notification/read': 'Read Notification',
  'coco#wiki_notification/update': 'Update Notification',
  'coco#wiki_notification/delete': 'Delete Notification',
  'coco#wiki_notification/search': 'Search Notification',

  // 🧭 Others
  cancel_session: 'Cancel Session'
};

export default permission;
