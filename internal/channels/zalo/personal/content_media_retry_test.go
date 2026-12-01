package personal

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// cdn answers the given statuses in order, then 200 with "IMG" for good.
func cdn(t *testing.T, statuses ...int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := int(hits.Add(1)) - 1
		if n < len(statuses) {
			w.WriteHeader(statuses[n])
			return
		}
		_, _ = w.Write([]byte("IMG"))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

var quickWaits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}

func TestGetAttachment_202ThenImage(t *testing.T) {
	// What Zalo's photo CDN did on 28/11: 202 first, the picture right after.
	srv, hits := cdn(t, http.StatusAccepted)
	resp, err := getAttachment(context.Background(), srv.Client(), srv.URL, quickWaits)
	if err != nil {
		t.Fatalf("want the image after one retry, got %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "IMG" || hits.Load() != 2 {
		t.Fatalf("body %q after %d requests, want IMG after 2", body, hits.Load())
	}
}

func TestGetAttachment_GatewayHiccups(t *testing.T) {
	srv, hits := cdn(t, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout)
	resp, err := getAttachment(context.Background(), srv.Client(), srv.URL, quickWaits)
	if err != nil {
		t.Fatalf("want the image on the 4th request, got %v", err)
	}
	resp.Body.Close()
	if hits.Load() != 4 {
		t.Fatalf("%d requests, want 4", hits.Load())
	}
}

func TestGetAttachment_GivesUpAfterLastWait(t *testing.T) {
	srv, hits := cdn(t, 202, 202, 202, 202, 202)
	_, err := getAttachment(context.Background(), srv.Client(), srv.URL, quickWaits)
	if err == nil || !strings.Contains(err.Error(), "download status 202") {
		t.Fatalf("want download status 202, got %v", err)
	}
	if hits.Load() != int32(len(quickWaits)+1) {
		t.Fatalf("%d requests, want %d", hits.Load(), len(quickWaits)+1)
	}
}

func TestGetAttachment_NoRetryOnGone(t *testing.T) {
	// A missing or forbidden file will not appear by waiting.
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
		srv, hits := cdn(t, status)
		_, err := getAttachment(context.Background(), srv.Client(), srv.URL, quickWaits)
		if err == nil || hits.Load() != 1 {
			t.Fatalf("status %d: err %v after %d requests, want an error after 1", status, err, hits.Load())
		}
	}
}

func TestGetAttachment_StopsWhenCancelled(t *testing.T) {
	srv, hits := cdn(t, 202, 202)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := getAttachment(ctx, srv.Client(), srv.URL, []time.Duration{time.Hour})
	if err == nil {
		t.Fatal("want an error from a cancelled context")
	}
	if hits.Load() > 1 {
		t.Fatalf("%d requests after cancel, want at most 1", hits.Load())
	}
}

func TestDownloadRetryWaitsStayShort(t *testing.T) {
	// The listener handles one message at a time; every message behind this
	// one waits as long as these pauses add up to.
	var total time.Duration
	for _, w := range downloadRetryWaits {
		total += w
	}
	if total > 6*time.Second {
		t.Fatalf("retry waits add up to %v; keep them at 6s or less", total)
	}
}
