/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infinilabs.com
 * Email: hello#infini.ltd */

package system

import (
	"net/http"

	"infini.sh/coco/core"
	"infini.sh/coco/modules/assistant/service"
	"infini.sh/coco/modules/common"
	"infini.sh/coco/modules/llm"
	"infini.sh/framework/core/api"
	httprouter "infini.sh/framework/core/api/router"
	"infini.sh/framework/core/global"
	"infini.sh/framework/core/security"
	"infini.sh/framework/core/util"
)

type APIHandler struct {
	api.Handler
}

const Category = "coco"
const Resource = "system"

func init() {

	readPermission := security.GetSimplePermission(Category, Resource, string(security.Read))
	updatePermission := security.GetSimplePermission(Category, Resource, string(security.Update))

	security.GetOrInitPermissionKey(readPermission)
	security.GetOrInitPermissionKey(updatePermission)

	// Register the framework instance-ops permissions whose routes coco actually
	// serves (queue/config/stats/task/elasticsearch/pipeline/debug/files). The
	// framework's canonical registration lives in the reverseclient module,
	// which coco does not load, so these were enforced by RequirePermission but
	// never surfaced in the permission list / role editor. Keystore, sqlite
	// backup, logs, setting and easysearch:cluster are deliberately omitted —
	// those modules are not loaded here, so their routes 404.
	security.GetOrInitPermissionKeys(
		security.PermissionSystemStatsRead,
		security.PermissionSystemQueueRead,
		security.PermissionSystemQueueUpdate,
		security.PermissionSystemQueueDelete,
		security.PermissionSystemConfigRead,
		security.PermissionSystemConfigUpdate,
		security.PermissionSystemConfigDelete,
		security.PermissionSystemPipelineRead,
		security.PermissionSystemPipelineCreate,
		security.PermissionSystemPipelineUpdate,
		security.PermissionSystemPipelineDelete,
		security.PermissionSystemTaskRead,
		security.PermissionSystemTaskUpdate,
		security.PermissionSystemTaskDelete,
		security.PermissionSystemFilesRead,
		security.PermissionSystemFilesDelete,
		security.PermissionSystemElasticsearchRead,
		security.PermissionSystemDebugRead,
	)

	handler := APIHandler{}
	api.HandleUIMethod(api.GET, "/provider/_info", handler.providerInfo, api.AllowPublicAccess())
	api.HandleUIMethod(api.POST, "/setup/_initialize", handler.setupInitialize, api.AllowPublicAccess())
	//
	api.HandleUIMethod(api.POST, "/setup/_initialize/default_model", handler.setupInitializeDefaultModel, api.RequireLogin(), api.RequirePermission(updatePermission), api.RequirePermission(llm.UpdateLLMPermission))

	api.HandleUIMethod(api.OPTIONS, "/settings", handler.getServerSettings, api.RequirePermission(readPermission), api.Feature(core.FeatureCORS))
	api.HandleUIMethod(api.GET, "/settings", handler.getServerSettings, api.RequirePermission(readPermission), api.Feature(core.FeatureCORS), api.Feature(core.FeatureMaskSensitiveField),
		api.Feature(core.FeatureRemoveSensitiveField))
	api.HandleUIMethod(api.PUT, "/settings", handler.updateServerSettings, api.RequirePermission(updatePermission))

	// live probes of the external dependencies the document pipeline needs
	// (tika, libreoffice, poppler, chrome) plus the configured engine health
	api.HandleUIMethod(api.GET, "/environment/_check", handler.checkEnvironment, api.RequirePermission(readPermission))

	//list all icons for connectors
	api.HandleUIMethod(api.GET, "/icons/list", handler.getIcons, api.AllowPublicAccess())

	//browser-friendly guide for the MCP endpoint; the JSON-RPC protocol itself
	//is served by the framework streamable-HTTP server on the same path (POST)
	api.HandleUIMethod(api.GET, "/mcp", handler.serveMCPHelpPage, api.RequireLogin())

	api.RegisterAppSetting("setup_required", func() interface{} {
		return !isSetupDone()
	})

	api.RegisterAppSetting("search_settings", func() interface{} {
		info := common.AppConfig()
		// search is the product's core entry — a fresh instance (no saved
		// section) has it enabled by default so /search is reachable without
		// the operator first visiting settings. An explicit saved.Enabled=false
		// is an operator decision and is respected.
		settings := core.SearchSettings{Enabled: true}
		if info.SearchSettings != nil {
			saved := *info.SearchSettings
			settings.Enabled = saved.Enabled
			settings.SearchType = saved.SearchType
			settings.WikiProjection = saved.WikiProjection
			settings.ChunkRoute = saved.ChunkRoute
			// presentation switches the search page consumes client-side:
			// aggregations off must strip the rail's category/time filters there
			// too, and the per-dimension list prunes individual rail filters.
			// Keep this whitelist tight — the endpoint is public (pre-login).
			settings.AggregationsDisabled = saved.AggregationsDisabled
			settings.AggregationFieldsDisabled = saved.AggregationFieldsDisabled
		}
		// the app's own search page always renders the built-in fullscreen
		// widget (edited in the search settings tab) — ignore any stale saved
		// reference to another integration so the UI and the page can never
		// point at different configs
		settings.Integration = core.DefaultSearchIntegrationID
		return settings
	})

	// branding: readable pre-login so the login page and the search home can
	// pick up logo/title/theme colors without authentication
	api.RegisterAppSetting("appearance", func() interface{} {
		info := common.AppConfig()
		return info.Appearance
	})

}

func (h *APIHandler) providerInfo(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {

	output := util.MapStr{}

	info := common.AppConfig()
	json := util.MustToJSONBytes(&info.ServerInfo)
	err := util.FromJSONBytes(json, &output)
	if err != nil {
		panic(err)
	}

	overallHealthType := global.Env().GetOverallHealth()
	obj := util.MapStr{
		"status": overallHealthType.ToString(),
	}

	services := global.Env().GetServicesHealth()
	if len(services) > 0 {
		obj["services"] = services
	}

	output["health"] = obj

	stats := util.MapStr{}
	claims, _ := security.ValidateLogin(w, req)
	if claims != nil {
		count, err := service.CountAssistants()
		if err != nil {
			panic(err)
		}
		stats["assistant_count"] = count
	}
	output["stats"] = stats

	h.WriteJSON(w, output, 200)
}
