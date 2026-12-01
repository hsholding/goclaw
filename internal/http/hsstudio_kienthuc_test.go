package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio"
	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
)

type docKV struct{ m map[string]string }

func (k *docKV) Get(_ context.Context, key string) (string, error) { return k.m[key], nil }
func (k *docKV) Set(_ context.Context, key, v string) error        { k.m[key] = v; return nil }

func docServer(t *testing.T, approved bool) (*httptest.Server, *kienthuc.Doc) {
	t.Helper()
	d := kienthuc.New(&docKV{m: map[string]string{}}, "HS0001", time.UTC)
	ctx := context.Background()
	if _, err := d.Seed(ctx, []kienthuc.Section{{Name: kienthuc.SectionFigures, Text: "- Nhận nhà: Quý I/2028."}}); err != nil {
		t.Fatal(err)
	}
	if approved {
		if _, err := d.Build(ctx, false); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Approve(ctx, "HS0001", "Phạm Thành"); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	NewHSStudioDocHandler("k3y", []string{"a-k"}, d).RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, d
}

func pull(t *testing.T, srv *httptest.Server, slug, key, etag string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/integrations/hs-studio/kien-thuc/"+slug, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestHSStudioDocPull(t *testing.T) {
	srv, d := docServer(t, true)
	if r := pull(t, srv, "a-k", "wrong", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", r.StatusCode)
	}
	if r := pull(t, srv, "other", "k3y", ""); r.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown project: %d", r.StatusCode)
	}
	r := pull(t, srv, "A-K", "k3y", "")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("pull: %d", r.StatusCode)
	}
	v := d.Served()
	if r.Header.Get("ETag") != v.ETag || r.Header.Get("X-KT-Ban") != "1" ||
		r.Header.Get(hsstudio.HeaderSignature) != hsstudio.Sign("k3y", []byte(v.MD)) ||
		r.Header.Get("Content-Type") != "text/markdown; charset=utf-8" {
		t.Fatalf("headers: %v", r.Header)
	}
	if r := pull(t, srv, "a-k", "k3y", v.ETag); r.StatusCode != http.StatusNotModified {
		t.Fatalf("same etag: %d", r.StatusCode)
	}
	if p := d.LastPull(); p == nil || p.Status != http.StatusNotModified {
		t.Fatalf("last pull: %+v", p)
	}
}

func TestHSStudioDocWithoutApprovalServesNothing(t *testing.T) {
	srv, _ := docServer(t, false)
	if r := pull(t, srv, "a-k", "k3y", ""); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("before approval: %d", r.StatusCode)
	}
}
