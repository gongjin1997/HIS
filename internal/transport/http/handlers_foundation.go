package httptransport

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/kinstall/kinstall/internal/usecase/foundation"
	"github.com/kinstall/kinstall/pkg/platform/httpx"
)

// ============================================================================
// Domain 7 HTTP Handlers: BasicOM Ops Jobs, SoftStore CAS & Native Go OCI Engine
// ============================================================================

func (s *Server) handleListOpsScripts(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Foundation.ListOpsScripts(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateOpsScript(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		ScriptName   string           `json:"scriptName"`
		Interpreter  string           `json:"interpreter"`
		Content      string           `json:"content"`
		Description  string           `json:"description"`
		ParamsSchema []map[string]any `json:"paramsSchema"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 600<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	scr, err := s.d.Foundation.CreateOpsScript(r.Context(), tc, scope, req.ScriptName, req.Interpreter, req.Content, req.Description, req.ParamsSchema)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, scr)
}

func (s *Server) handleDeleteOpsScript(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if err := s.d.Foundation.DeleteOpsScript(r.Context(), scope, chi.URLParam(r, "scriptId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleRunBasicOMScript(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req foundation.RunScriptJobInput
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 128<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	job, err := s.d.Foundation.RunBasicOMScriptJob(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, job)
}

func (s *Server) handleRunBasicOMTransfer(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req foundation.RunFileTransferInput
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	job, err := s.d.Foundation.RunBasicOMFileTransferJob(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, job)
}

func (s *Server) handleRunTCPProbe(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req foundation.RunTCPProbeInput
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	job, err := s.d.Foundation.RunTCPProbeJob(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, job)
}

func (s *Server) handleListBasicOMJobs(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.d.Foundation.ListBasicOMJobs(r.Context(), scope, limit)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleGetBasicOMJob(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	job, err := s.d.Foundation.GetBasicOMJob(r.Context(), scope, chi.URLParam(r, "jobId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, job)
}

func (s *Server) handleBasicOMMonthlyStats(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Foundation.GetBasicOMMonthlyStats(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

// SoftStore CAS Streaming Upload / Download & Fail-Closed Verify
func (s *Server) handleUploadArtifactCAS(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	ct := r.Header.Get("Content-Type")
	var (
		filename    string
		contentType string
		reader      io.Reader
	)
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<20)
		if err := r.ParseMultipartForm(32 << 20); err != nil { // #nosec G120 -- request body explicitly capped via http.MaxBytesReader above
			httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "解析上传表单失败: "+err.Error(), nil)
			return
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "缺少上传文件字段 file", nil)
			return
		}
		defer func() { _ = f.Close() }()
		filename = hdr.Filename
		contentType = hdr.Header.Get("Content-Type")
		reader = f
	} else {
		filename = strings.TrimSpace(r.URL.Query().Get("filename"))
		if filename == "" {
			filename = strings.TrimSpace(r.Header.Get("X-Artifact-Filename"))
		}
		contentType = ct
		reader = r.Body
	}
	art, err := s.d.Foundation.UploadArtifactCAS(r.Context(), tc, scope, filename, contentType, reader)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, art)
}

func (s *Server) handleDownloadArtifactCAS(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	art, f, err := s.d.Foundation.OpenArtifactDownload(r.Context(), scope, chi.URLParam(r, "fileId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", art.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", art.Filename))
	w.Header().Set("X-Artifact-SHA256", art.SHA256)
	if art.Ed25519Sig != "" {
		w.Header().Set("X-Artifact-Ed25519-Sig", art.Ed25519Sig)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) handleListArtifactsDetailed(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Foundation.ListArtifactFilesDetailed(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleListArtifactReleases(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Foundation.ListArtifactReleases(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleVerifyArtifactFailClosed(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		ExpectedSHA256 string `json:"expectedSha256"`
	}
	if r.ContentLength > 0 {
		_, _ = httpx.DecodeStrictJSON(w, r, &req, 32<<10)
	}
	art, err := s.d.Foundation.VerifyArtifactFailClosed(r.Context(), tc, scope, chi.URLParam(r, "fileId"), req.ExpectedSHA256)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, art)
}

// Native Go OCI Registry & Push Jobs
func (s *Server) handleListOCIRegistries(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Foundation.ListOCIRegistries(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateOCIRegistry(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		Name        string `json:"name"`
		RegistryURL string `json:"registryUrl"`
		Username    string `json:"username"`
		Password    string `json:"password"`
		InsecureTLS bool   `json:"insecureTls"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	reg, err := s.d.Foundation.CreateOCIRegistry(r.Context(), tc, scope, req.Name, req.RegistryURL, req.Username, req.Password, req.InsecureTLS)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, reg)
}

func (s *Server) handleListOCIJobs(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Foundation.ListOCIJobs(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleRunOCIPush(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req foundation.RunOCIPushInput
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	job, err := s.d.Foundation.RunOCIPushJob(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, job)
}
