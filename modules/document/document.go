/* Copyright © INFINI LTD. All rights reserved.
 * Web: https://infinilabs.com
 * Email: hello#infini.ltd */

package document

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	log "github.com/cihub/seelog"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"infini.sh/coco/core"
	"infini.sh/coco/modules/common"
	"infini.sh/coco/modules/connector"
	httprouter "infini.sh/framework/core/api/router"
	"infini.sh/framework/core/elastic"
	"infini.sh/framework/core/global"
	"infini.sh/framework/core/orm"
	"infini.sh/framework/core/security"
	"infini.sh/framework/core/util"
)

// s3Config defines S3 configuration.
//
// This is defined locally to avoid circular import with
// plugins/connectors/s3.
type s3Config struct {
	Endpoint        string `config:"endpoint"`
	AccessKeyID     string `config:"access_key_id"`
	SecretAccessKey string `config:"secret_access_key"`
	Bucket          string `config:"bucket"`
	UseSSL          bool   `config:"use_ssl"`
}

// getStringFromMap safely extracts a string from a map
func getStringFromMap(m map[string]interface{}, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// getBoolFromMap safely extracts a bool from a map
func getBoolFromMap(m map[string]interface{}, key string) bool {
	if v, ok := m[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return false
}

// enqueueForIndexing re-queues a document into the enrichment pipeline;
// swappable in tests to observe the write-path closure without a queue backend.
var enqueueForIndexing = common.EnqueueForIndexing

func (h *APIHandler) createDoc(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	var obj = &core.Document{}
	err := h.DecodeJSON(req, obj)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ctx := orm.NewContextWithParent(req.Context())
	ctx.Refresh = orm.WaitForRefresh

	// Write-path closure (W0): API-created documents enter the enrichment
	// pipeline like connector-sourced ones — otherwise they are never
	// chunked, summarized, tagged or embedded. Content-bearing documents
	// only; a metadata-only record has nothing to enrich.
	enrichable := obj != nil && strings.TrimSpace(obj.Content) != ""
	if enrichable {
		obj.Status = core.DocumentStatusIndexing
	}
	err = orm.Create(ctx, obj)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if enrichable {
		if err := enqueueForIndexing(obj); err != nil {
			log.Warnf("failed to enqueue document [%s] for enrichment: %v", obj.ID, err)
		}
	}

	h.WriteCreatedOKJSON(w, obj.ID)
}

// enqueueIfEnrichable pushes a freshly written document onto the indexing
// queue when it carries content worth enriching. Failures are logged, never
// fatal: the document is already persisted, the queue retry is an
// enhancement, not a transaction.
func enqueueIfEnrichable(obj *core.Document) {
	if obj == nil || strings.TrimSpace(obj.Content) == "" {
		return
	}
	if err := enqueueForIndexing(obj); err != nil {
		log.Warnf("failed to enqueue document [%s] for enrichment: %v", obj.ID, err)
	}
}

// document content enough to invalidate the stored chunks and embeddings.
// documentContentChanged reports whether an incoming edit changes the
// document content enough to invalidate the stored chunks and embeddings.
// Only fingerprint-bearing new content counts: blank or too-short payloads
// (UI partial updates) never trigger a reprocess.
func documentContentChanged(old, next *core.Document) bool {
	if next == nil {
		return false
	}
	hash, _, ok := contentFingerprint(next.Content)
	if !ok {
		return false
	}
	return hash != old.ContentHash
}

func (h *APIHandler) getDoc(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	id := ps.MustGetParameter("doc_id")

	obj := core.Document{}
	obj.ID = id
	ctx := orm.NewContextWithParent(req.Context())
	ctx.Set(orm.SharingEnabled, true)
	ctx.Set(orm.SharingResourceType, "document")
	exists, err := orm.GetV2(ctx, &obj)
	if !exists || err != nil {
		h.WriteJSON(w, util.MapStr{
			"_id":   id,
			"found": false,
		}, http.StatusNotFound)
		return
	}

	RefineDocument(req.Context(), &obj)

	// Field-level tier for the detail path: the response here is a decoded
	// object, not an ES _source exclude, so restricted fields are stripped
	// from the map instead — same policy definition as documentSourceExcludes
	// (see field_access.go).
	source := util.MapStr{}
	util.MustFromJSONBytes(util.MustToJSONBytes(obj), &source)
	if reqUser, err := security.GetUserFromRequest(req); err == nil && reqUser != nil {
		common.RemoveRestrictedFields(source, reqUser.Roles)
	}

	h.WriteJSON(w, util.MapStr{
		"found":   true,
		"_id":     id,
		"_source": source,
	}, 200)
}

func (h *APIHandler) getDocRawContent(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	id := ps.MustGetParameter("doc_id")

	obj := core.Document{}
	obj.ID = id
	ctx := orm.NewContextWithParent(req.Context())
	ctx.Set(orm.SharingEnabled, true)
	ctx.Set(orm.SharingResourceType, "document")
	exists, err := orm.GetV2(ctx, &obj)
	if err != nil {
		h.WriteError(w, fmt.Sprintf("failed to acquire the document: %v", err), http.StatusInternalServerError)
		return
	}

	if !exists {
		h.WriteJSON(w, util.MapStr{
			"_id":   id,
			"found": false,
		}, http.StatusNotFound)
		return
	}

	// Handle empty URL
	if obj.URL == "" {
		h.WriteError(w, "document has no URL", http.StatusBadRequest)
		return
	}

	// Check if URL is raw content or external URL
	if obj.Metadata["raw_content_returns_file"] == true {
		datasourceID := obj.Source.ID
		datasource, err := common.GetDatasourceConfig(ctx, datasourceID)
		if err != nil {
			h.WriteError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		connectorID := datasource.Connector.ConnectorID

		var (
			reader   io.ReadSeeker
			closer   io.Closer
			mimeType string
			fileName string
			modTime  time.Time
		)

		defer func() {
			if closer != nil {
				closer.Close()
			}
		}()

		switch connectorID {
		case "s3":
			// Extract S3 configuration
			connectorConfig, ok := datasource.Connector.Config.(map[string]interface{})
			if !ok {
				h.WriteError(w, "failed to parse S3 config: invalid config type", http.StatusInternalServerError)
				return
			}
			cfg := s3Config{
				Endpoint:        getStringFromMap(connectorConfig, "endpoint"),
				AccessKeyID:     getStringFromMap(connectorConfig, "access_key_id"),
				SecretAccessKey: getStringFromMap(connectorConfig, "secret_access_key"),
				Bucket:          getStringFromMap(connectorConfig, "bucket"),
				UseSSL:          getBoolFromMap(connectorConfig, "use_ssl"),
			}

			if cfg.Endpoint == "" || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || cfg.Bucket == "" {
				h.WriteError(w, "s3 config is invalid: missing required fields", http.StatusInternalServerError)
				return
			}

			// Create minio client
			client, err := minio.New(cfg.Endpoint, &minio.Options{
				Creds:  credentials.NewStaticV4(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
				Secure: cfg.UseSSL,
			})
			if err != nil {
				h.WriteError(w, fmt.Sprintf("failed to create S3 client: %v", err), http.StatusInternalServerError)
				return
			}

			// Extract objectKey from document URL using net/url
			// URL format: http(s)://endpoint/bucket/objectKey
			u, err := url.Parse(obj.URL)
			if err != nil {
				h.WriteError(w, fmt.Sprintf("invalid S3 URL format: %s", obj.URL), http.StatusBadRequest)
				return
			}
			// u.Path will be like "/bucket/objectKey", trim the leading "/bucket/"
			prefix := "/" + cfg.Bucket + "/"
			if !strings.HasPrefix(u.Path, prefix) {
				h.WriteError(w, fmt.Sprintf("S3 URL path does not match bucket: %s", obj.URL), http.StatusBadRequest)
				return
			}
			objectKey := strings.TrimPrefix(u.Path, prefix)

			// Get object stream (does not download content yet)
			objStream, err := client.GetObject(req.Context(), cfg.Bucket, objectKey, minio.GetObjectOptions{})
			if err != nil {
				h.WriteError(w, fmt.Sprintf("failed to get S3 object: %v", err), http.StatusInternalServerError)
				return
			}

			// Get object metadata
			info, err := objStream.Stat()
			if err != nil {
				if objStream != nil {
					objStream.Close()
				}
				log.Error(fmt.Sprintf("failed to get S3 object: %v, %v, %v, %v", cfg.Bucket, objectKey, id, err), http.StatusInternalServerError)
				// Check if it's a 404
				if minio.ToErrorResponse(err).Code == "NoSuchKey" {
					if h.fallbackToCapturedContent(w, req, &obj, filepath.Base(objectKey)) {
						return
					}
					h.WriteJSON(w, util.MapStr{
						"_id":   id,
						"found": false,
					}, http.StatusNotFound)
					return
				}
				h.WriteError(w, fmt.Sprintf("failed to stat S3 object: %v", err), http.StatusInternalServerError)
				return
			}

			reader = objStream
			closer = objStream
			mimeType = info.ContentType
			fileName = filepath.Base(objectKey)
			modTime = info.LastModified

		case "local_fs":
			// Stream from local filesystem
			fileLocalPath := obj.URL

			// Open file
			file, err := os.Open(fileLocalPath)
			if err != nil {
				if os.IsNotExist(err) {
					// The source file is gone (e.g. the local file backing a
					// local_fs datasource was deleted). Fall back to the
					// already-ingested body rather than a bare 404 — the
					// captured text is a strictly better preview.
					if h.fallbackToCapturedContent(w, req, &obj, filepath.Base(fileLocalPath)) {
						return
					}
					h.WriteJSON(w, util.MapStr{
						"_id":   id,
						"found": false,
					}, http.StatusNotFound)
				} else {
					h.WriteError(w, fmt.Sprintf("failed to open file: %v", err), http.StatusInternalServerError)
				}
				return
			}

			// Get file info
			fileInfo, err := file.Stat()
			if err != nil {
				file.Close()
				h.WriteError(w, fmt.Sprintf("failed to stat file: %v", err), http.StatusInternalServerError)
				return
			}

			reader = file
			closer = file
			fileName = filepath.Base(fileLocalPath)
			modTime = fileInfo.ModTime()

		default:
			h.WriteError(w, fmt.Sprintf("unsupported connector: %s", connectorID), http.StatusBadRequest)
			return
		}

		if closer != nil {
			defer closer.Close()
		}

		if mimeType == "" {
			// Fall back to detecting Content-Type from object key extension
			mimeType = mime.TypeByExtension(filepath.Ext(fileName))
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}
		}
		w.Header().Set("Content-Type", mimeType)

		// Set Content-Disposition
		disposition := "attachment"
		if strings.HasPrefix(mimeType, "image/") ||
			strings.HasPrefix(mimeType, "video/") ||
			strings.HasPrefix(mimeType, "audio/") ||
			mimeType == "application/pdf" {
			disposition = "inline"
		}
		w.Header().Set("Content-Disposition", disposition+"; filename=\""+fileName+"\"")

		// Stream file content using http.ServeContent (handles range requests, etc.)
		http.ServeContent(w, req, fileName, modTime, reader)

	} else {
		// The document URL points to an external resource. Instead of issuing a
		// 302 redirect (which becomes opaque and unreadable cross-origin), return
		// the target URL as JSON so the caller can decide how to open it.
		w.Header().Set("X-Document-Redirect", "true")
		w.Header().Set("Access-Control-Expose-Headers", "X-Document-Redirect")
		h.WriteJSON(w, util.MapStr{
			"url": obj.URL,
		}, http.StatusOK)
	}
}

// fallbackToCapturedContent streams the already-ingested document body as the
// raw-content response when the source file behind the URL has gone missing
// (e.g. the local file backing a local_fs datasource was deleted, or an S3
// object was removed after ingestion). For text/markdown sources the captured
// body is the full text; for richer formats it is the extracted text, which is
// still a strictly better preview than a bare 404. Reports false when there is
// no captured body to fall back to, so the caller can proceed with its 404.
func (h *APIHandler) fallbackToCapturedContent(w http.ResponseWriter, req *http.Request, obj *core.Document, hint string) bool {
	body := strings.TrimSpace(obj.Content)
	if body == "" {
		return false
	}

	contentType := "text/plain; charset=utf-8"
	if ctype, _ := obj.Metadata["content_type"].(string); ctype == "markdown" {
		contentType = "text/markdown; charset=utf-8"
	}

	name := hint
	if name == "" {
		name = filepath.Base(obj.URL)
	}
	if name == "" || name == "." || name == "/" {
		name = obj.Title
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", "inline; filename=\""+name+"\"")
	_, _ = io.WriteString(w, body)
	return true
}

func (h *APIHandler) updateDoc(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	id := ps.MustGetParameter("doc_id")
	ctx := orm.NewContextWithParent(req.Context())

	obj := core.Document{}
	err := h.DecodeJSON(req, &obj)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	//protect
	obj.ID = id
	ctx.Refresh = orm.WaitForRefresh
	ctx.Set(orm.SharingEnabled, true)
	ctx.Set(orm.SharingResourceType, "document")

	//update share context
	ctx.Set(orm.SharingCheckingResourceCategoryEnabled, true)
	ctx.Set(orm.SharingResourceCategoryType, "datasource")
	ctx.Set(orm.SharingResourceCategoryFilterField, "source.id")
	ctx.Set(orm.SharingResourceCategoryID, obj.Source.ID)
	ctx.Set(orm.SharingResourceParentPath, obj.Category)
	ctx.Set(orm.SharingCheckingInheritedRulesEnabled, true)

	// Write-path closure (W0): fetch the stored document with the same
	// sharing semantics the save enforces, so a real content change can be
	// detected before saving — stale chunks and embeddings must not
	// outlive the edit that invalidated them.
	old := core.Document{}
	old.ID = id
	oldCtx := orm.NewContextWithParent(req.Context())
	oldCtx.Set(orm.SharingEnabled, true)
	oldCtx.Set(orm.SharingResourceType, "document")
	oldCtx.Set(orm.SharingCheckingResourceCategoryEnabled, true)
	oldCtx.Set(orm.SharingResourceCategoryType, "datasource")
	oldCtx.Set(orm.SharingResourceCategoryFilterField, "source.id")
	oldCtx.Set(orm.SharingResourceCategoryID, obj.Source.ID)
	oldCtx.Set(orm.SharingCheckingInheritedRulesEnabled, true)
	oldExists, oldErr := orm.GetV2(oldCtx, &old)
	contentChanged := oldErr == nil && oldExists && documentContentChanged(&old, &obj)

	err = orm.Save(ctx, &obj)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Metadata-only edits (same content fingerprint) never re-enter the
	// pipeline — flipping `disabled` or retitling must stay free. A real
	// content change flips the lifecycle back to indexing before the
	// re-enqueue (the in-flight state is visible on the record itself).
	if contentChanged {
		obj.Status = core.DocumentStatusIndexing
		obj.ErrorMessage = ""
		if err := orm.Save(ctx, &obj); err != nil {
			log.Warnf("failed to mark document [%s] as indexing after content edit: %v", obj.ID, err)
		}
		if err := enqueueForIndexing(&obj); err != nil {
			log.Warnf("failed to enqueue document [%s] for reprocessing after content edit: %v", obj.ID, err)
		}
	}

	h.WriteUpdatedOKJSON(w, obj.ID)
}

// reprocessDoc re-runs the enrichment pipeline for one document (W1):
// clears the derived artifacts (chunks/summary/insights), flips the
// lifecycle back to indexing and re-enters the indexing queue. Idempotent
// guard: a completed document with an unchanged content fingerprint is
// skipped unless force=true — event-driven callers rely on the guard,
// explicit re-runs (parameter/model change) pass force.
func (h *APIHandler) reprocessDoc(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	id := ps.MustGetParameter("doc_id")
	force := isTruthlyQuery(req.URL.Query().Get("force"))

	ctx := orm.NewContextWithParent(req.Context())
	ctx.Set(orm.SharingEnabled, true)
	ctx.Set(orm.SharingResourceType, "document")

	obj := core.Document{}
	obj.ID = id
	exists, err := orm.GetV2(ctx, &obj)
	if err != nil || !exists {
		h.WriteOpRecordNotFoundJSON(w, id)
		return
	}

	if !force && obj.Status == core.DocumentStatusCompleted && obj.ContentHash != "" {
		h.WriteJSON(w, util.MapStr{
			"_id":    id,
			"result": "skipped",
			"reason": "completed with unchanged content fingerprint; pass force=true to re-run anyway",
		}, 200)
		return
	}

	obj.Chunks = nil
	obj.Summary = ""
	obj.AiInsights = core.AiInsights{}
	// Clear Processed too: the consumer's alreadyEnriched gate drops any
	// queued message whose stored copy is Processed with the same content
	// hash — leaving the flag set means a force re-run is silently swallowed
	// there, the document sits in `indexing` forever and derived artifacts
	// (covers, embeddings) never regenerate. Observed live: 45 force-requeued
	// images never reprocessed until this flag was cleared.
	obj.Processed = false
	obj.Status = core.DocumentStatusIndexing
	obj.ErrorMessage = ""
	ctx.Refresh = orm.WaitForRefresh
	if err := orm.Save(ctx, &obj); err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if err := enqueueForIndexing(&obj); err != nil {
		h.WriteError(w, fmt.Sprintf("re-queued for processing but enqueue failed: %v", err), http.StatusInternalServerError)
		return
	}

	h.WriteJSON(w, util.MapStr{
		"_id":    id,
		"result": "reprocessing",
	}, 200)
}

// reprocessDatasourceDocs batch-reprocesses every document of a datasource
// (W1): same semantics per document as the single-doc endpoint, including
// the unchanged-fingerprint skip — a batch blast must not re-ingest a whole
// library just because one doc needs it. Capped for safety.
const reprocessBatchCap = 2000

func (h *APIHandler) reprocessDatasourceDocs(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	datasourceID := ps.MustGetParameter("id")
	force := isTruthlyQuery(req.URL.Query().Get("force"))

	ctx := orm.NewContextWithParent(req.Context())
	ctx.DirectAccess()

	reprocessed, skipped, total := 0, 0, 0
	for from := 0; from < reprocessBatchCap; from += 100 {
		// Pagination must live inside the RawQuery DSL: the ORM's RawQuery
		// path (elastic.Client.QueryDSL) sends the DSL as-is and ignores
		// q.From/q.Size, so without an explicit "size" ES defaults to 10 and
		// the `len(docs) < 100` break below ended the batch after one page.
		page, err := core.RewriteQueryWithFilter(nil, util.MapStr{
			"bool": util.MapStr{
				"filter": []util.MapStr{
					{"term": util.MapStr{"source.id": datasourceID}},
				},
			},
		})
		if err != nil {
			h.WriteError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		pageObj := util.MapStr{}
		if err := util.FromJSONBytes(page, &pageObj); err != nil {
			h.WriteError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		pageObj["from"] = from
		pageObj["size"] = 100
		q := orm.Query{}
		q.RawQuery = util.MustToJSONBytes(pageObj)

		docs := []core.Document{}
		if err, _ = orm.SearchWithJSONMapper(&docs, &q); err != nil {
			h.WriteError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if len(docs) == 0 {
			break
		}
		for i := range docs {
			total++
			doc := docs[i]
			if !force && doc.Status == core.DocumentStatusCompleted && doc.ContentHash != "" {
				skipped++
				continue
			}
			doc.Chunks = nil
			doc.Summary = ""
			doc.AiInsights = core.AiInsights{}
			// Clear Processed for the same reason the single-doc endpoint
			// does: the consumer's alreadyEnriched gate drops any queued
			// message whose stored copy is Processed with the same content
			// hash. Observed live: a force batch on a datasource left all
			// ten of its documents parked in `indexing` forever.
			doc.Processed = false
			doc.Status = core.DocumentStatusIndexing
			doc.ErrorMessage = ""
			ctx.Refresh = orm.WaitForRefresh
			if err := orm.Save(ctx, &doc); err != nil {
				log.Warnf("failed to reset document [%s] for reprocessing: %v", doc.ID, err)
				skipped++
				continue
			}
			if err := enqueueForIndexing(&doc); err != nil {
				log.Warnf("failed to enqueue document [%s] for reprocessing: %v", doc.ID, err)
				skipped++
				continue
			}
			reprocessed++
		}
		if len(docs) < 100 {
			break
		}
	}

	h.WriteJSON(w, util.MapStr{
		"datasource_id": datasourceID,
		"result":        "ok",
		"total":         total,
		"reprocessed":   reprocessed,
		"skipped":       skipped,
		"truncated":     total >= reprocessBatchCap,
	}, 200)
}

// docTimeline returns the processing lifecycle view (W1/W13a): terminal
// status, last error, embedding model identity and the capped run history.
func (h *APIHandler) docTimeline(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	id := ps.MustGetParameter("doc_id")

	ctx := orm.NewContextWithParent(req.Context())
	ctx.Set(orm.SharingEnabled, true)
	ctx.Set(orm.SharingResourceType, "document")

	obj := core.Document{}
	obj.ID = id
	exists, err := orm.GetV2(ctx, &obj)
	if err != nil || !exists {
		h.WriteOpRecordNotFoundJSON(w, id)
		return
	}

	runs := obj.Metadata["pipeline_runs"]
	if runs == nil {
		runs = []interface{}{}
	}
	h.WriteJSON(w, util.MapStr{
		"_id":             id,
		"status":          obj.Status,
		"processed":       obj.Processed,
		"error_message":   obj.ErrorMessage,
		"embedding_model": obj.EmbeddingModel,
		"pipeline_runs":   runs,
	}, 200)
}

func isTruthlyQuery(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func (h *APIHandler) deleteDoc(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	id := ps.MustGetParameter("doc_id")

	obj := core.Document{}
	obj.ID = id
	ctx := orm.NewContextWithParent(req.Context())

	ctx.Refresh = orm.WaitForRefresh
	err := orm.Delete(ctx, &obj)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// W11 liaison: the curated layer marks citing articles stale
	common.FireDocumentDeleted(id)

	h.WriteDeletedOKJSON(w, obj.ID)
}

func (h *APIHandler) searchDocs(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	//handle url query args, convert to query builder
	builder, err := orm.NewQueryBuilderFromRequest(req, "title", "summary", "combined_fulltext")
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Omit these fields. The frontend does not need them, and they are large enough
	// to slow us down. Role-based field restrictions stack on top (field_access.go).
	if reqUser, err := security.GetUserFromRequest(req); err == nil && reqUser != nil {
		builder.Exclude(documentSourceExcludes(reqUser.Roles)...)
	} else {
		builder.Exclude(documentSourceExcludes(nil)...)
	}
	builder.EnableBodyBytes()
	if len(builder.Sorts()) == 0 {
		builder.SortBy(orm.Sort{Field: "created", SortType: orm.DESC})
	}

	ctx := orm.NewContextWithParent(req.Context())
	view := h.GetParameter(req, "view")
	//view := "list"
	sourceIDs := builder.GetFilterValues("source.id")

	pathHierarchy := false
	//apply datasource filter //TODO datasource may support multi ids
	if len(sourceIDs) == 1 {
		ctx1 := orm.NewContext()
		ctx1.DirectReadAccess()
		ctx1.PermissionScope(security.PermissionScopePlatform)

		sourceIDArray, ok := sourceIDs[0].([]interface{})
		if ok {
			sourceID, ok := sourceIDArray[0].(string)
			if ok {
				ds, err := common.GetDatasourceConfig(ctx1, sourceID)
				if err != nil {
					panic(err)
				}
				if ds != nil {
					// pseudo connectors (e.g. manual_upload for KB uploads) have no
					// connector record — degrade to default path handling, not a 500
					conn, err := connector.GetConnectorByID(ds.Connector.ConnectorID)
					if err == nil && conn != nil && conn.PathHierarchy {
						pathHierarchy = true
					}

					ctx.Set(orm.SharingCheckingResourceCategoryEnabled, true)
					ctx.Set(orm.SharingResourceCategoryType, "datasource")
					ctx.Set(orm.SharingResourceCategoryFilterField, "source.id")
					ctx.Set(orm.SharingResourceCategoryID, ds.ID)
				}
			}
		}
	}

	//TODO cache
	var pathStr = "/"
	pathFilterStr := h.GetParameter(req, "path")
	if pathFilterStr != "" {
		array := []string{}
		err = util.FromJson(pathFilterStr, &array)
		if err != nil {
			panic(err)
		}
		if len(array) > 0 {
			pathStr = common.GetFullPathForCategories(array)
		}
	}

	//path str
	if view != "list" && pathHierarchy && pathStr != "" {
		builder.Filter(orm.TermQuery("_system.parent_path", pathStr))
		log.Trace("adding path hierarchy filter: ", pathStr)
		ctx.Set(orm.SharingResourceParentPath, pathStr)
	} else {
		//apply path filter to list view too
		if pathStr != "/" {
			builder.Filter(orm.TermQuery("_system.parent_path", pathStr))
			log.Trace("adding path hierarchy filter: ", pathStr)
			ctx.Set(orm.SharingResourceParentPath, pathStr)
		}
	}

	orm.WithModel(ctx, &core.Document{})
	ctx.Set(orm.SharingEnabled, true)
	ctx.Set(orm.SharingResourceType, "document")
	ctx.Set(orm.SharingCheckingInheritedRulesEnabled, true)

	res, err := orm.SearchV2(ctx, builder)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	result := elastic.SearchResponseWithMeta[core.Document]{}
	util.MustFromJSONBytes(res.Payload.([]byte), &result)

	// same-content copies collapse onto the highest-ranked hit with a
	// "N more copies" note (D1.5), same as the app-search path
	result.Hits.Hits = foldDuplicateHits(result.Hits.Hits, dismissedPairsCached(req.Context()))

	nDocs := len(result.Hits.Hits)
	if nDocs > 0 {
		for i := range result.Hits.Hits {
			RefineDocument(req.Context(), &result.Hits.Hits[i].Source)
		}
	}

	h.WriteJSON(w, result, 200)
}

func (h *APIHandler) batchDeleteDoc(w http.ResponseWriter, req *http.Request, ps httprouter.Params) {
	var ids []string
	err := h.DecodeJSON(req, &ids)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if len(ids) == 0 {
		h.WriteError(w, "document ids can not be empty", http.StatusBadRequest)
		return
	}

	builder, err := orm.NewQueryBuilderFromRequest(req, "title", "summary", "combined_fulltext")
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	builder.Filter(orm.TermsQuery("id", ids))

	ctx := orm.NewContextWithParent(req.Context())
	orm.WithModel(ctx, &core.Document{})

	_, err = orm.DeleteByQuery(ctx, builder)
	if err != nil {
		h.WriteError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// the framework's delete-by-query does not forward a refresh flag —
	// without an explicit refresh the UI's immediate re-list still sees the
	// deleted rows until the engine's refresh interval elapses
	if client := elastic.GetClientNoPanic(global.MustLookupString(elastic.GlobalSystemElasticsearchID)); client != nil {
		if rerr := client.Refresh(orm.GetIndexName(&core.Document{})); rerr != nil {
			log.Warnf("document index refresh after batch delete failed: %v", rerr)
		}
	}

	// W11 liaison: every deleted document marks its citing articles stale
	for _, id := range ids {
		common.FireDocumentDeleted(id)
	}

	h.WriteAckOKJSON(w)
}
