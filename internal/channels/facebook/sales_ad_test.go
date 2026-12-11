package facebook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
)

// fakeAdGraph answers the ad and post lookups like Meta does (shapes copied
// from a real v27 answer, 10/12/2026) and counts the ad lookups.
func fakeAdGraph(t *testing.T, fail *atomic.Bool) (*atomic.Int32, string) {
	t.Helper()
	var adCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/120251166717750497"):
			adCalls.Add(1)
			if fail != nil && fail.Load() {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Unsupported get request.","type":"GraphMethodException","code":100}}`))
				return
			}
			if f := r.URL.Query().Get("fields"); f != "name,adset{name},campaign{name},creative{effective_object_story_id,object_type}" {
				t.Errorf("fields = %q", f)
			}
			_, _ = w.Write([]byte(`{"name":"2 VIDEO KHÁNH 4.12 MES","adset":{"name":"KH_NAM_TRE_26-35_HCM_","id":"120251166717730497"},` +
				`"campaign":{"name":"#A-066 04.12.2026 Page HS - Camp AK KHÁNH 2 VIDEOS","id":"120251166717710497"},` +
				`"creative":{"effective_object_story_id":"310948635434048_122234837468307527","object_type":"VIDEO","id":"1114386878233724"},"id":"120251166717750497"}`))
		case strings.HasSuffix(r.URL.Path, "/310948635434048_122234837468307527"):
			_, _ = w.Write([]byte(`{"permalink_url":"https://www.facebook.com/reel/1465944965735349/","id":"310948635434048_122234837468307527"}`))
		default:
			_, _ = w.Write([]byte(`{"id":"999","data":[]}`))
		}
	}))
	t.Cleanup(srv.Close)
	return &adCalls, srv.URL
}

func TestGetAdInfoReadsNameSetCampaignAndLink(t *testing.T) {
	_, base := fakeAdGraph(t, nil)
	g := newFakeGraph(t, http.NotFoundHandler())
	swapGraphBase(t, base)
	info, err := g.GetAdInfo(context.Background(), "120251166717750497")
	if err != nil {
		t.Fatal(err)
	}
	want := fbsales.AdInfo{Name: "2 VIDEO KHÁNH 4.12 MES", AdSet: "KH_NAM_TRE_26-35_HCM_",
		Campaign: "#A-066 04.12.2026 Page HS - Camp AK KHÁNH 2 VIDEOS", Link: "https://www.facebook.com/reel/1465944965735349/", Video: true}
	if info != want {
		t.Fatalf("got %+v\nwant %+v", info, want)
	}
	if _, err := g.GetAdInfo(context.Background(), "12/../me"); err == nil {
		t.Fatal("a malformed ID must not reach Meta")
	}
}

func TestFillAdAsksMetaOncePerAd(t *testing.T) {
	ch, sb := salesChannel(t)
	calls, base := fakeAdGraph(t, nil)
	swapGraphBase(t, base)
	ctx := context.Background()
	now := time.Now()
	for _, psid := range []string{"a", "b"} {
		if _, err := sb.Store.Update(ctx, "111", psid, func(c *fbsales.Conversation) error {
			c.Source, c.AdID, c.FirstCustomerAt = "ad", "120251166717750497", now
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, psid := range []string{"a", "b"} {
		c, _ := sb.Store.Get(ctx, "111", psid)
		if !ch.fillAd(ctx, sb, c, now) || c.Ad.Name != "2 VIDEO KHÁNH 4.12 MES" {
			t.Fatalf("%s: ad not named: %+v", psid, c.Ad)
		}
		saved, _ := sb.Store.Get(ctx, "111", psid)
		if saved.Ad != c.Ad || saved.AdLabel() != "2 VIDEO KHÁNH 4.12 MES (nhóm KH_NAM_TRE_26-35_HCM_)" {
			t.Fatalf("%s: stored %+v", psid, saved.Ad)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("Meta asked %d times for one ad", n)
	}
}

func TestFillAdWaitsAfterAFailure(t *testing.T) {
	ch, sb := salesChannel(t)
	var fail atomic.Bool
	fail.Store(true)
	calls, base := fakeAdGraph(t, &fail)
	swapGraphBase(t, base)
	ctx := context.Background()
	now := time.Now()
	c := &fbsales.Conversation{PageID: "111", PSID: "a", Source: "ad", AdID: "120251166717750497"}
	if ch.fillAd(ctx, sb, c, now) || ch.fillAd(ctx, sb, c, now.Add(10*time.Minute)) {
		t.Fatal("a failed lookup cannot name the ad")
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("asked %d times within %v", n, adRetry)
	}
	if c.AdLabel() != "mã QC 120251166717750497" {
		t.Fatalf("label before the name is known = %q", c.AdLabel())
	}
	fail.Store(false)
	if _, err := sb.Store.Update(ctx, "111", "a", func(s *fbsales.Conversation) error {
		s.Source, s.AdID = "ad", c.AdID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !ch.fillAd(ctx, sb, c, now.Add(adRetry+time.Minute)) || calls.Load() != 2 {
		t.Fatalf("the retry after %v did not name the ad (calls %d)", adRetry, calls.Load())
	}
	if (&fbsales.Conversation{Source: "inbox"}).AdLabel() != "" || ch.fillAd(ctx, sb, &fbsales.Conversation{PSID: "x"}, now) {
		t.Fatal("no ad, nothing to name")
	}
}
