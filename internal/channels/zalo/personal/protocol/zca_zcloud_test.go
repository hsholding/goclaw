package protocol

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestZCloudDomainComplete(t *testing.T) {
	want := []string{
		"ackCloudOnboarding", "getCloudDownloadUrls", "getCloudInfo", "getCloudSettings", "getCloudUploadUrl",
		"getCloudViewerKey", "getFamilyProfile", "getFamilyUsage", "getFamilyViewerKey", "getUsageMyCloud",
		"getUsageZCloud", "migrateCloudRecent", "resetCloudQueue", "submitCloudMediaExtInfo",
		"submitCloudVerifyAction", "verifyCloudMedia",
	}
	if got := APIDomains()["zcloud"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("zcloud domain APIs = %v, want %v", got, want)
	}
}

// --- cipher ---

// Vector produced with Node's crypto (the implementation zca-js uses):
//
//	key = 00..1f, iv = a0..af, createCipheriv("aes-256-cbc", key, iv),
//	output = base64(iv || ciphertext)
const (
	zcloudVecKey    = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	zcloudVecPlain  = `{"list_noise_ids":["n1","n2"],"tiếng":"Việt"}`
	zcloudVecCipher = "oKGio6SlpqeoqaqrrK2ur5tTD8Gx7AsLK0DD4JH0DZ+3fciSdkTtXCf/9loMHaBG2ddEXDt+Rq6R7Qf7Qt4Q+fcB2kVbs8ITnG9XGoHciDU="
)

func TestZCloudCipherKnownVector(t *testing.T) {
	plain, err := decryptZCloudAES(zcloudVecCipher, zcloudVecKey)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != zcloudVecPlain {
		t.Errorf("decrypt = %q", plain)
	}
	iv := []byte{0xa0, 0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xab, 0xac, 0xad, 0xae, 0xaf}
	enc, err := encryptZCloudAESWithIV(zcloudVecPlain, zcloudVecKey, iv)
	if err != nil {
		t.Fatal(err)
	}
	if enc != zcloudVecCipher {
		t.Errorf("encrypt = %q", enc)
	}
}

func TestZCloudCipherRoundTrip(t *testing.T) {
	for _, plain := range []string{"", "a", "exactly-16-bytes", `{"k":"` + strings.Repeat("ê", 500) + `"}`} {
		enc, err := encryptZCloudAES(plain, zcloudVecKey)
		if err != nil {
			t.Fatal(err)
		}
		enc2, _ := encryptZCloudAES(plain, zcloudVecKey)
		if enc == enc2 {
			t.Error("IV must be random: two encryptions were identical")
		}
		raw, _ := base64.StdEncoding.DecodeString(enc)
		if len(raw) != 16+(len(plain)/16+1)*16 {
			t.Errorf("unexpected ciphertext length %d for %d plaintext bytes", len(raw), len(plain))
		}
		got, err := decryptZCloudAES(enc, zcloudVecKey)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != plain {
			t.Errorf("round trip mismatch for %q", plain)
		}
	}
}

func TestZCloudCipherErrors(t *testing.T) {
	enc, _ := encryptZCloudAES("hello", zcloudVecKey)
	otherKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	if got, err := decryptZCloudAES(enc, otherKey); err == nil && string(got) == "hello" {
		t.Error("wrong key must not decrypt to the plaintext")
	}
	if _, err := decryptZCloudAES(enc, base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Error("short key must be rejected")
	}
	if _, err := decryptZCloudAES("AAAA", zcloudVecKey); err == nil {
		t.Error("truncated ciphertext must be rejected")
	}
	if _, err := encryptZCloudAES("x", "!!!"); err == nil {
		t.Error("invalid base64 key must be rejected")
	}
}

// --- fake ZCloud server ---

type zcCall struct {
	Method    string
	Path      string
	CloudKey  string // cloud-viewer-key header
	FamilyKey string // zfamily-viewer-key header
	HasParams bool
	Params    map[string]any
	ZpwType   string
}

// fakeZCloud serves the two viewer-key endpoints with the normal session
// encryption and everything else with the ZCloud ("98yS") scheme.
type fakeZCloud struct {
	t       *testing.T
	sessKey []byte
	srv     *httptest.Server

	mu        sync.Mutex
	calls     []zcCall // ZCloud / ZFamily calls only
	keyCalls  map[string]int
	keySerial int
	enk       map[string]string // viewer_key -> enk, for every key handed out
	valid     string            // the only viewer key currently accepted ("" = any issued key)
	keyAsText bool              // answer the key endpoint with a JSON string instead of an object
	// respond decides the answer of a ZCloud call: error code and plaintext data (nil = no data).
	respond func(c zcCall) (code int, data any)
}

func newFakeZCloud(t *testing.T) (*fakeZCloud, *API) {
	t.Helper()
	_, sess := newFakeZalo(t)
	sessKey, _ := base64.StdEncoding.DecodeString(sess.SecretKey)
	f := &fakeZCloud{t: t, sessKey: sessKey, keyCalls: map[string]int{}, enk: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)

	sess.LoginInfo.ZpwServiceMapV3.All["zcloud"] = []string{f.srv.URL}
	sess.LoginInfo.ZpwServiceMapV3.All["zfamily"] = []string{f.srv.URL}
	old := zcloudWPABase
	zcloudWPABase = f.srv.URL
	t.Cleanup(func() {
		zcloudWPABase = old
		zcloudViewerKeyCache.Delete(sess)
		zfamilyViewerKeyCache.Delete(sess)
	})
	return f, NewAPI(sess, nil)
}

func (f *fakeZCloud) issueKey(prefix string) (viewerKey, enk string) {
	f.keySerial++
	viewerKey = prefix + "-" + string(rune('0'+f.keySerial))
	enk = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(f.keySerial)}, 32))
	f.enk[viewerKey] = enk
	return viewerKey, enk
}

func (f *fakeZCloud) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/api/getCloudViewerKey" || r.URL.Path == "/api/getFamilyViewerKey" {
		f.keyCalls[r.URL.Path]++
		if r.Method != http.MethodGet || r.URL.Query().Has("params") {
			f.t.Errorf("viewer key request must be a GET without params: %s %s", r.Method, r.URL)
		}
		prefix := "vk"
		if r.URL.Path == "/api/getFamilyViewerKey" {
			prefix = "fk"
		}
		vk, enk := f.issueKey(prefix)
		var data any = map[string]any{"viewer_key": vk, "enk": enk}
		if f.keyAsText {
			b, _ := json.Marshal(data)
			data = string(b)
		}
		inner, _ := json.Marshal(map[string]any{"error_code": 0, "data": data})
		enc, err := EncodeAESCBC(f.sessKey, string(inner), false)
		if err != nil {
			f.t.Fatal(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"error_code": 0, "data": enc})
		return
	}

	c := zcCall{Method: r.Method, Path: r.URL.Path, ZpwType: r.URL.Query().Get("zpw_type"),
		CloudKey: r.Header.Get("cloud-viewer-key"), FamilyKey: r.Header.Get("zfamily-viewer-key")}
	vk := c.CloudKey
	if vk == "" {
		vk = c.FamilyKey
	}
	enk, known := f.enk[vk]
	encParams := r.URL.Query().Get("params")
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if v := r.PostForm.Get("params"); v != "" {
			if encParams != "" {
				f.t.Errorf("POST %s carries params in both query and body", r.URL.Path)
			}
			encParams = v
		}
	}
	if encParams != "" && known {
		c.HasParams = true
		plain, err := decryptZCloudAES(encParams, enk)
		if err != nil {
			f.t.Errorf("fake zcloud: cannot decrypt params of %s: %v", r.URL.Path, err)
		}
		_ = json.Unmarshal(plain, &c.Params)
	}
	f.calls = append(f.calls, c)

	if !known || (f.valid != "" && vk != f.valid) {
		_ = json.NewEncoder(w).Encode(map[string]any{"error_code": -17, "error_message": "viewer key expired"})
		return
	}
	code := 0
	var data any = map[string]any{"ok": true, "big": json.Number("9007199254740993")}
	if f.respond != nil {
		code, data = f.respond(c)
	}
	out := map[string]any{"error_code": code, "error_message": "zc"}
	if data != nil {
		b, _ := json.Marshal(data)
		enc, err := encryptZCloudAES(string(b), enk)
		if err != nil {
			f.t.Fatal(err)
		}
		out["data"] = enc
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeZCloud) last() zcCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		f.t.Fatal("fake zcloud: no calls recorded")
	}
	return f.calls[len(f.calls)-1]
}

func (f *fakeZCloud) keyCount(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keyCalls[path]
}

// --- wire format of every API ---

func TestZCloudWireFormat(t *testing.T) {
	three := 3
	cases := []struct {
		name   string
		call   func(ctx context.Context, a *API) (Raw, error)
		method string
		path   string
		params map[string]any // nil = request must carry no params
		family bool
	}{
		{"ackCloudOnboarding default", func(ctx context.Context, a *API) (Raw, error) {
			return a.AckCloudOnboarding(ctx, AckCloudOnboardingParams{})
		}, http.MethodPost, "/cloudmedia/onboarding/pc/ack/v1", map[string]any{}, false},
		{"ackCloudOnboarding payload", func(ctx context.Context, a *API) (Raw, error) {
			return a.AckCloudOnboarding(ctx, AckCloudOnboardingParams{Payload: map[string]any{"step": 2}})
		}, http.MethodPost, "/cloudmedia/onboarding/pc/ack/v1", map[string]any{"step": float64(2)}, false},
		{"getCloudDownloadUrls", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetCloudDownloadUrls(ctx, GetCloudDownloadUrlsParams{ListNoiseIds: []string{"n1", "n2"}})
		}, http.MethodGet, "/cloudmedia/downloadurls/pc/v1", map[string]any{"list_noise_ids": []any{"n1", "n2"}}, false},
		{"getCloudDownloadUrls single id via JSON", func(ctx context.Context, a *API) (Raw, error) {
			return a.Call(ctx, "getCloudDownloadUrls", json.RawMessage(`{"listNoiseIds":"solo"}`))
		}, http.MethodGet, "/cloudmedia/downloadurls/pc/v1", map[string]any{"list_noise_ids": []any{"solo"}}, false},
		{"getCloudInfo", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetCloudInfo(ctx, GetCloudInfoParams{})
		}, http.MethodGet, "/zalocloud/cloudinfopcweb/v1/info", nil, false},
		{"getCloudSettings", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetCloudSettings(ctx, GetCloudSettingsParams{})
		}, http.MethodGet, "/cloudmedia/info/pc/v1/cloud-settings", nil, false},
		{"getCloudUploadUrl default", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetCloudUploadUrl(ctx, GetCloudUploadUrlParams{})
		}, http.MethodGet, "/zalocloud/migration/v1/getuploadurl", map[string]any{"number_of_files": float64(1)}, false},
		{"getCloudUploadUrl explicit", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetCloudUploadUrl(ctx, GetCloudUploadUrlParams{NumberOfFiles: &three})
		}, http.MethodGet, "/zalocloud/migration/v1/getuploadurl", map[string]any{"number_of_files": float64(3)}, false},
		{"getFamilyProfile", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetFamilyProfile(ctx, GetFamilyProfileParams{})
		}, http.MethodGet, "/zfamily/pc/family-profile/v1/family", nil, true},
		{"getFamilyUsage", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetFamilyUsage(ctx, GetFamilyUsageParams{})
		}, http.MethodGet, "/cloudmedia/info/pc/v1/family-usage", nil, false},
		{"getUsageMyCloud", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetUsageMyCloud(ctx, GetUsageMyCloudParams{})
		}, http.MethodGet, "/cloudmedia/info/pc/v1/usage-mycloud", nil, false},
		{"getUsageZCloud", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetUsageZCloud(ctx, GetUsageZCloudParams{})
		}, http.MethodGet, "/cloudmedia/info/pc/v2/usage", nil, false},
		{"migrateCloudRecent", func(ctx context.Context, a *API) (Raw, error) {
			return a.MigrateCloudRecent(ctx, MigrateCloudRecentParams{Payload: map[string]any{"file": "f1"}})
		}, http.MethodPost, "/zalocloud/migration/v1/migraterecent", map[string]any{"file": "f1"}, false},
		{"migrateCloudRecent without payload", func(ctx context.Context, a *API) (Raw, error) {
			return a.MigrateCloudRecent(ctx, MigrateCloudRecentParams{})
		}, http.MethodPost, "/zalocloud/migration/v1/migraterecent", nil, false},
		{"resetCloudQueue", func(ctx context.Context, a *API) (Raw, error) {
			return a.ResetCloudQueue(ctx, ResetCloudQueueParams{})
		}, http.MethodGet, "/cloudmedia/queue/pc/reset", nil, false},
		{"submitCloudMediaExtInfo", func(ctx context.Context, a *API) (Raw, error) {
			return a.SubmitCloudMediaExtInfo(ctx, SubmitCloudMediaExtInfoParams{Info: json.RawMessage(`[{"noiseId":"n1","w":10}]`)})
		}, http.MethodPost, "/cloudmedia/queue/pc/submitMediaExtInfo",
			map[string]any{"info": []any{map[string]any{"noiseId": "n1", "w": float64(10)}}}, false},
		{"submitCloudVerifyAction", func(ctx context.Context, a *API) (Raw, error) {
			return a.SubmitCloudVerifyAction(ctx, SubmitCloudVerifyActionParams{Payload: map[string]any{"action": "ok"}})
		}, http.MethodPost, "/cloudmedia/onboarding/pc/ack/v2", map[string]any{"action": "ok"}, false},
		{"verifyCloudMedia defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.VerifyCloudMedia(ctx, VerifyCloudMediaParams{})
		}, http.MethodGet, "/cloudmedia/queue/pc/verify",
			map[string]any{"lastNoiseId": "", "loadType": float64(0), "listNoiseIds": []any{}, "tracking_source": float64(0)}, false},
		{"verifyCloudMedia explicit", func(ctx context.Context, a *API) (Raw, error) {
			return a.VerifyCloudMedia(ctx, VerifyCloudMediaParams{LastNoiseID: "n9", LoadType: 1,
				ListNoiseIds: []string{"a"}, TrackingSource: 4})
		}, http.MethodGet, "/cloudmedia/queue/pc/verify",
			map[string]any{"lastNoiseId": "n9", "loadType": float64(1), "listNoiseIds": []any{"a"}, "tracking_source": float64(4)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, a := newFakeZCloud(t)
			raw, err := tc.call(context.Background(), a)
			if err != nil {
				t.Fatalf("call failed: %v", err)
			}
			// Decrypted data is returned verbatim (big integers intact).
			if string(raw) != `{"big":9007199254740993,"ok":true}` {
				t.Errorf("unexpected data %s", raw)
			}
			c := f.last()
			if c.Method != tc.method || c.Path != tc.path {
				t.Errorf("got %s %s, want %s %s", c.Method, c.Path, tc.method, tc.path)
			}
			if c.ZpwType != "30" {
				t.Errorf("zpw_type = %q", c.ZpwType)
			}
			if tc.params == nil {
				if c.HasParams {
					t.Errorf("expected no params, got %v", c.Params)
				}
			} else if !c.HasParams || !reflect.DeepEqual(c.Params, tc.params) {
				t.Errorf("params = %v (present=%v), want %v", c.Params, c.HasParams, tc.params)
			}
			wantCloud, wantFamily := 1, 0
			if tc.family {
				wantCloud, wantFamily = 0, 1
				if !strings.HasPrefix(c.FamilyKey, "fk-") || c.CloudKey != "" {
					t.Errorf("family call headers: cloud=%q family=%q", c.CloudKey, c.FamilyKey)
				}
			} else if !strings.HasPrefix(c.CloudKey, "vk-") || c.FamilyKey != "" {
				t.Errorf("cloud call headers: cloud=%q family=%q", c.CloudKey, c.FamilyKey)
			}
			if f.keyCount("/api/getCloudViewerKey") != wantCloud || f.keyCount("/api/getFamilyViewerKey") != wantFamily {
				t.Errorf("viewer key fetches: cloud=%d family=%d", f.keyCount("/api/getCloudViewerKey"), f.keyCount("/api/getFamilyViewerKey"))
			}
		})
	}
}

// --- viewer keys and caching ---

func TestZCloudViewerKeyCache(t *testing.T) {
	for _, asText := range []bool{false, true} {
		f, a := newFakeZCloud(t)
		f.keyAsText = asText
		ctx := context.Background()

		first, err := a.GetCloudViewerKey(ctx, GetCloudViewerKeyParams{})
		if err != nil {
			t.Fatal(err)
		}
		var k1 ZCloudViewerKey
		if err := json.Unmarshal(first, &k1); err != nil || k1.ViewerKey == "" || k1.Enk == "" {
			t.Fatalf("bad key %s (%v)", first, err)
		}
		second, _ := a.GetCloudViewerKey(ctx, GetCloudViewerKeyParams{})
		var k2 ZCloudViewerKey
		_ = json.Unmarshal(second, &k2)
		if k2 != k1 || f.keyCount("/api/getCloudViewerKey") != 1 {
			t.Errorf("second call must come from the cache (fetches=%d)", f.keyCount("/api/getCloudViewerKey"))
		}
		// A ZCloud call reuses the cached key.
		if _, err := a.GetUsageZCloud(ctx, GetUsageZCloudParams{}); err != nil {
			t.Fatal(err)
		}
		if f.last().CloudKey != k1.ViewerKey || f.keyCount("/api/getCloudViewerKey") != 1 {
			t.Error("ZCloud call did not reuse the cached viewer key")
		}
		// forceRefresh bypasses it.
		third, _ := a.GetCloudViewerKey(ctx, GetCloudViewerKeyParams{ForceRefresh: true})
		var k3 ZCloudViewerKey
		_ = json.Unmarshal(third, &k3)
		if k3 == k1 || f.keyCount("/api/getCloudViewerKey") != 2 {
			t.Error("forceRefresh must fetch a new key")
		}
		// An expired entry is refetched.
		zcloudViewerKeyCache.Store(a.sess, zcloudCachedKey{key: k3, expiresAt: time.Now().Add(-time.Second)})
		if _, err := a.GetCloudViewerKey(ctx, GetCloudViewerKeyParams{}); err != nil {
			t.Fatal(err)
		}
		if f.keyCount("/api/getCloudViewerKey") != 3 {
			t.Error("expired cache entry must be refetched")
		}
		// The family key has its own endpoint and cache.
		fam, err := a.GetFamilyViewerKey(ctx, GetFamilyViewerKeyParams{})
		if err != nil {
			t.Fatal(err)
		}
		var fk ZCloudViewerKey
		_ = json.Unmarshal(fam, &fk)
		if !strings.HasPrefix(fk.ViewerKey, "fk-") || f.keyCount("/api/getFamilyViewerKey") != 1 {
			t.Errorf("unexpected family key %s", fam)
		}
		_, _ = a.GetFamilyViewerKey(ctx, GetFamilyViewerKeyParams{})
		if f.keyCount("/api/getFamilyViewerKey") != 1 || f.keyCount("/api/getCloudViewerKey") != 3 {
			t.Error("family key must be cached separately")
		}
	}
}

func TestZCloudCacheIsPerSession(t *testing.T) {
	f1, a1 := newFakeZCloud(t)
	if _, err := a1.GetCloudSettings(context.Background(), GetCloudSettingsParams{}); err != nil {
		t.Fatal(err)
	}
	// A second session must fetch its own key (zcloudWPABase now points at f2).
	f2, a2 := newFakeZCloud(t)
	if _, err := a2.GetCloudSettings(context.Background(), GetCloudSettingsParams{}); err != nil {
		t.Fatal(err)
	}
	if f1.keyCount("/api/getCloudViewerKey") != 1 || f2.keyCount("/api/getCloudViewerKey") != 1 {
		t.Errorf("key fetches: %d / %d", f1.keyCount("/api/getCloudViewerKey"), f2.keyCount("/api/getCloudViewerKey"))
	}
}

// --- request flow: refresh-and-retry, -904, errors, caller-supplied key ---

func TestZCloudRetriesWithFreshKey(t *testing.T) {
	f, a := newFakeZCloud(t)
	ctx := context.Background()
	if _, err := a.GetCloudViewerKey(ctx, GetCloudViewerKeyParams{}); err != nil { // caches vk-1
		t.Fatal(err)
	}
	f.mu.Lock()
	f.valid = "vk-2" // the server no longer accepts the cached key
	f.mu.Unlock()

	raw, err := a.GetCloudUploadUrl(ctx, GetCloudUploadUrlParams{})
	if err != nil {
		t.Fatalf("expected the retry to succeed: %v", err)
	}
	if !strings.Contains(string(raw), `"ok":true`) {
		t.Errorf("unexpected data %s", raw)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 2 || f.calls[0].CloudKey != "vk-1" || f.calls[1].CloudKey != "vk-2" {
		t.Fatalf("expected one retry with a fresh key, got %+v", f.calls)
	}
	// The retry re-encrypts the params with the NEW enk.
	if f.calls[1].Params["number_of_files"] != float64(1) {
		t.Errorf("retry params = %v", f.calls[1].Params)
	}
	if f.keyCalls["/api/getCloudViewerKey"] != 2 {
		t.Errorf("key fetches = %d", f.keyCalls["/api/getCloudViewerKey"])
	}
}

func TestZCloudErrorAfterRetry(t *testing.T) {
	f, a := newFakeZCloud(t)
	f.respond = func(zcCall) (int, any) { return -5, nil }
	_, err := a.GetCloudSettings(context.Background(), GetCloudSettingsParams{})
	if ErrorCode(err) != -5 || !strings.Contains(err.Error(), "zc") {
		t.Fatalf("expected APIError -5, got %v", err)
	}
	if len(f.calls) != 2 || f.keyCount("/api/getCloudViewerKey") != 2 {
		t.Errorf("expected exactly one retry: calls=%d keys=%d", len(f.calls), f.keyCount("/api/getCloudViewerKey"))
	}
}

func TestZCloudCallerKeyDisablesCacheAndRetry(t *testing.T) {
	f, a := newFakeZCloud(t)
	f.mu.Lock()
	vk, enk := f.issueKey("mine")
	f.mu.Unlock()
	key := &ZCloudViewerKey{ViewerKey: vk, Enk: enk}

	if _, err := a.GetUsageMyCloud(context.Background(), GetUsageMyCloudParams{ViewerKeyInfo: key}); err != nil {
		t.Fatal(err)
	}
	if f.last().CloudKey != vk || f.keyCount("/api/getCloudViewerKey") != 0 {
		t.Error("a caller-supplied key must be used without fetching one")
	}
	// Rejected caller key: no refresh, no retry.
	f.mu.Lock()
	f.valid = "something-else"
	f.calls = nil
	f.mu.Unlock()
	_, err := a.GetUsageMyCloud(context.Background(), GetUsageMyCloudParams{ViewerKeyInfo: key})
	if ErrorCode(err) != -17 {
		t.Fatalf("expected APIError -17, got %v", err)
	}
	if len(f.calls) != 1 || f.keyCount("/api/getCloudViewerKey") != 0 {
		t.Error("a caller-supplied key must not be refreshed or retried")
	}
	// Incomplete key is rejected locally.
	if _, err := a.GetUsageMyCloud(context.Background(), GetUsageMyCloudParams{ViewerKeyInfo: &ZCloudViewerKey{ViewerKey: "x"}}); err == nil ||
		!strings.Contains(err.Error(), "invalid CloudViewerKey") {
		t.Errorf("expected an invalid key error, got %v", err)
	}
	// Family calls take the key under familyKeyInfo.
	if _, err := a.Call(context.Background(), "getFamilyProfile",
		json.RawMessage(`{"familyKeyInfo":{"viewer_key":"`+vk+`","enk":"`+enk+`"}}`)); ErrorCode(err) != -17 {
		t.Errorf("expected APIError -17 for the family call, got %v", err)
	}
	if f.last().FamilyKey != vk || f.keyCount("/api/getFamilyViewerKey") != 0 {
		t.Error("familyKeyInfo must be sent as zfamily-viewer-key without fetching a key")
	}
}

func TestZCloudEmptyDataAnd904(t *testing.T) {
	f, a := newFakeZCloud(t)
	ctx := context.Background()

	// -904 with no data: {} for the calls that allow it, and no retry.
	f.respond = func(zcCall) (int, any) { return -904, nil }
	for name, call := range map[string]func() (Raw, error){
		"getCloudInfo":            func() (Raw, error) { return a.GetCloudInfo(ctx, GetCloudInfoParams{}) },
		"resetCloudQueue":         func() (Raw, error) { return a.ResetCloudQueue(ctx, ResetCloudQueueParams{}) },
		"ackCloudOnboarding":      func() (Raw, error) { return a.AckCloudOnboarding(ctx, AckCloudOnboardingParams{}) },
		"submitCloudVerifyAction": func() (Raw, error) { return a.SubmitCloudVerifyAction(ctx, SubmitCloudVerifyActionParams{}) },
		"getFamilyProfile":        func() (Raw, error) { return a.GetFamilyProfile(ctx, GetFamilyProfileParams{}) },
	} {
		raw, err := call()
		if err != nil || string(raw) != "{}" {
			t.Errorf("%s: got %s, %v; want {}", name, raw, err)
		}
	}
	if f.keyCount("/api/getCloudViewerKey") != 1 || f.keyCount("/api/getFamilyViewerKey") != 1 {
		t.Error("-904 must not trigger a key refresh")
	}
	// ...and an error for the calls that do not.
	if raw, err := a.GetCloudSettings(ctx, GetCloudSettingsParams{}); err == nil || !strings.Contains(err.Error(), "empty response data") {
		t.Errorf("expected an empty-data error, got %s, %v", raw, err)
	}
	// -904 WITH data is decrypted normally.
	f.respond = func(zcCall) (int, any) { return -904, map[string]any{"partial": 1} }
	if raw, err := a.GetCloudSettings(ctx, GetCloudSettingsParams{}); err != nil || string(raw) != `{"partial":1}` {
		t.Errorf("got %s, %v", raw, err)
	}
	// Success with no data and allowEmpty.
	f.respond = func(zcCall) (int, any) { return 0, nil }
	if raw, err := a.GetCloudInfo(ctx, GetCloudInfoParams{}); err != nil || string(raw) != "{}" {
		t.Errorf("got %s, %v", raw, err)
	}
}

func TestZCloudFallbackBases(t *testing.T) {
	f, a := newFakeZCloud(t)
	delete(a.sess.LoginInfo.ZpwServiceMapV3.All, "zcloud")
	delete(a.sess.LoginInfo.ZpwServiceMapV3.All, "zfamily")
	oldC, oldF := zcloudFallbackBase, zfamilyFallbackBase
	if oldC != "https://zcld.chat.zalo.me" || oldF != "https://zfml.chat.zalo.me" {
		t.Fatalf("unexpected fallback bases %q %q", oldC, oldF)
	}
	zcloudFallbackBase, zfamilyFallbackBase = f.srv.URL, f.srv.URL
	defer func() { zcloudFallbackBase, zfamilyFallbackBase = oldC, oldF }()
	if _, err := a.GetUsageZCloud(context.Background(), GetUsageZCloudParams{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetFamilyProfile(context.Background(), GetFamilyProfileParams{}); err != nil {
		t.Fatal(err)
	}
	if f.last().Path != "/zfamily/pc/family-profile/v1/family" {
		t.Errorf("unexpected last call %+v", f.last())
	}
}
