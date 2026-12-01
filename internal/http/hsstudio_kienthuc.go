package http

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio"
	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
)

// hsStudioDocPath is where HS Studio pulls the approved project document.
// Like the webhook, it is opened to the Internet on its own.
const hsStudioDocPath = "GET /v1/integrations/hs-studio/kien-thuc/{slug}"

// HSStudioDocHandler serves the A&K document's approved version to HS Studio.
//
// The same key as the webhook: HS Studio sends it as a bearer token, and the
// answer is signed with it (X-HS-Ky) the way HS Studio signs its notices, so
// it can tell the file came from here unaltered. Only an approved version is
// ever served; a draft never leaves the gateway.
type HSStudioDocHandler struct {
	key   string
	slugs map[string]bool
	doc   *kienthuc.Doc
}

// NewHSStudioDocHandler serves doc under the given project slugs (HS Studio's
// names for A&K Tower). With no key or no document every pull gets 503.
func NewHSStudioDocHandler(key string, slugs []string, doc *kienthuc.Doc) *HSStudioDocHandler {
	m := map[string]bool{}
	for _, s := range slugs {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			m[s] = true
		}
	}
	return &HSStudioDocHandler{key: key, slugs: m, doc: doc}
}

func (h *HSStudioDocHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(hsStudioDocPath, h.handle)
}

func (h *HSStudioDocHandler) handle(w http.ResponseWriter, r *http.Request) {
	if h.key == "" || h.doc == nil {
		writeWebhookError(w, http.StatusServiceUnavailable, "not configured")
		return
	}
	want := "Bearer " + h.key
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
		slog.Warn("security.hs_studio_doc.bad_key", "remote", r.RemoteAddr, "slug", r.PathValue("slug"))
		h.doc.Pulled(http.StatusUnauthorized, "")
		writeWebhookError(w, http.StatusUnauthorized, "refused")
		return
	}
	slug := strings.ToLower(strings.TrimSpace(r.PathValue("slug")))
	if !h.slugs[slug] {
		h.doc.Pulled(http.StatusNotFound, "")
		writeWebhookError(w, http.StatusNotFound, "no document for this project")
		return
	}
	v := h.doc.Served()
	if v == nil {
		h.doc.Pulled(http.StatusServiceUnavailable, "")
		w.Header().Set("Retry-After", "3600")
		writeWebhookError(w, http.StatusServiceUnavailable, "no approved version yet")
		return
	}
	w.Header().Set("ETag", v.ETag)
	w.Header().Set("Cache-Control", "no-cache")
	if match := r.Header.Get("If-None-Match"); match != "" && etagMatches(match, v.ETag) {
		h.doc.Pulled(http.StatusNotModified, v.ETag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := []byte(v.MD)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Last-Modified", v.At.UTC().Format(http.TimeFormat))
	w.Header().Set(hsstudio.HeaderSignature, hsstudio.Sign(h.key, body))
	w.Header().Set("X-KT-Ban", strconv.Itoa(v.No))
	w.Header().Set("X-KT-Duyet", strings.TrimSpace(v.By+" "+v.At.Format("2006-01-02T15:04:05-07:00")))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	h.doc.Pulled(http.StatusOK, v.ETag)
	slog.Info("hs studio: document pulled", "version", v.No, "bytes", len(body))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func etagMatches(header, etag string) bool {
	for p := range strings.SplitSeq(header, ",") {
		p = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p), "W/"))
		if p == "*" || p == etag {
			return true
		}
	}
	return false
}
