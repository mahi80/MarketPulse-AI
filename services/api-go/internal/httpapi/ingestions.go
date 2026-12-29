package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/ingest"
)

// maxIngestUploadBytes caps one ingestion upload: the dataset files themselves
// are capped at 64 MiB by ingest, leaving room for the manifest and multipart
// boundaries.
const maxIngestUploadBytes = 65 << 20

// handleIngestionRun applies a licensed dataset delivery from a
// multipart/form-data body: a "manifest" part (JSON) and one "files" part per
// manifest file (matched by path or basename). ?dry_run=true plans the delivery
// and reports inserted/updated/unchanged counts without writing anything.
func (s *Server) handleIngestionRun(w http.ResponseWriter, r *http.Request) {
	dryRun := false
	if raw := r.URL.Query().Get("dry_run"); raw != "" {
		switch strings.ToLower(raw) {
		case "true", "1", "yes":
			dryRun = true
		case "false", "0", "no":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "query parameter 'dry_run' must be true or false"})
			return
		}
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxIngestUploadBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "upload too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "expected multipart/form-data with a 'manifest' part and 'files' parts: " + err.Error()})
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	manifest, err := readManifestPart(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	files := make(map[string][]byte)
	for _, fh := range r.MultipartForm.File["files"] {
		name := strings.TrimSpace(fh.Filename)
		if name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "uploaded 'files' part is missing a filename"})
			return
		}
		if _, dup := files[name]; dup {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("duplicate uploaded file %q", name)})
			return
		}
		if fh.Size > ingest.MaxFileBytes {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("uploaded file %q is too large (max %d bytes)", name, ingest.MaxFileBytes)})
			return
		}
		f, err := fh.Open()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("read uploaded file %q: %v", name, err)})
			return
		}
		data, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("read uploaded file %q: %v", name, err)})
			return
		}
		files[name] = data
	}

	rep, err := s.ingestFor(r).Run(ingest.Request{Manifest: manifest, Files: files, DryRun: dryRun, Actor: actorFor(r), TenantID: tenantIDFor(r)})
	if err != nil {
		switch {
		case errors.Is(err, ingest.ErrInvalidManifest), errors.Is(err, ingest.ErrRequest), errors.Is(err, ingest.ErrValidation):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		default:
			s.log.Error("ingestion_failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to persist dataset or receipt"})
		}
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// readManifestPart accepts the manifest either as a plain form field or as an
// uploaded file part named "manifest".
func readManifestPart(r *http.Request) ([]byte, error) {
	if vals := r.MultipartForm.Value["manifest"]; len(vals) > 0 {
		return []byte(vals[0]), nil
	}
	if fhs := r.MultipartForm.File["manifest"]; len(fhs) > 0 {
		f, err := fhs[0].Open()
		if err != nil {
			return nil, fmt.Errorf("read manifest part: %v", err)
		}
		defer f.Close()
		raw, err := io.ReadAll(f)
		if err != nil {
			return nil, fmt.Errorf("read manifest part: %v", err)
		}
		return raw, nil
	}
	return nil, errors.New("missing 'manifest' part")
}

func (s *Server) handleIngestionList(w http.ResponseWriter, r *http.Request) {
	list, err := s.ingestFor(r).Receipts()
	if err != nil {
		s.log.Error("ingestion_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list ingestion receipts"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ingestions": list})
}

func (s *Server) handleIngestionGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.ingestFor(r).Receipt(id)
	if err != nil {
		switch {
		case errors.Is(err, ingest.ErrRequest):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, ingest.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("receipt %q not found", id)})
		default:
			s.log.Error("ingestion_get_failed", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load ingestion receipt"})
		}
		return
	}
	writeJSON(w, http.StatusOK, rec)
}
