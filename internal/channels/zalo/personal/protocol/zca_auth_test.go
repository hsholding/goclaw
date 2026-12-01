package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestZCAAuth_Completeness(t *testing.T) {
	want := []string{
		// softty dist/apis/auth
		"decryptGids", "encryptGids", "exportSession", "getContext", "getCookie", "getListDevice",
		"getNoisedIds", "getOwnId", "getQR", "keepAlive", "lostFocus", "scanURL",
		"updateActiveStatus", "updateLang",
		// fork-only
		"decodeGlobalId", "resolveGlobalId", "resolveIdentity",
	}
	have := map[string]bool{}
	for _, n := range APIDomains()["auth"] {
		have[n] = true
	}
	for _, n := range want {
		if !have[n] {
			t.Errorf("auth API %q is not registered", n)
		}
	}
	if len(have) != len(want) {
		t.Errorf("auth domain has %d APIs, want %d: %v", len(have), len(want), APIDomains()["auth"])
	}
}

func TestZCAAuth_Requests(t *testing.T) {
	cases := []struct {
		name   string
		call   func(ctx context.Context, a *API) (Raw, error)
		method string
		path   string
		params map[string]any
	}{
		{"decryptGids", func(ctx context.Context, a *API) (Raw, error) {
			return a.DecryptGids(ctx, DecryptGidsParams{Gids: authIDList{"g1", "g2"}})
		}, http.MethodPost, "/api/gid/decrypt", map[string]any{
			"globalUids": `["g1","g2"]`, "gids": []any{"g1", "g2"}, "imei": "imei-test"}},
		{"encryptGids", func(ctx context.Context, a *API) (Raw, error) {
			return a.EncryptGids(ctx, EncryptGidsParams{Uids: authIDList{"uid:123", "456_0", "789"}})
		}, http.MethodPost, "/api/gid/encrypt", map[string]any{"noiseUids": []any{"123", "456", "789"}}},
		{"decodeGlobalId", func(ctx context.Context, a *API) (Raw, error) {
			return a.DecodeGlobalId(ctx, DecodeGlobalIdParams{GlobalIds: authIDList{"g1"}})
		}, http.MethodPost, "/api/gid/decrypt", map[string]any{"globalUids": `["g1"]`}},
		{"getListDevice", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListDevice(ctx, GetListDeviceParams{})
		}, http.MethodGet, "/api/devices/linked", map[string]any{"imei": "imei-test"}},
		{"getNoisedIds", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetNoisedIds(ctx, GetNoisedIdsParams{Fids: authIDList{"11"}, Gids: authIDList{"22", "x"}})
		}, http.MethodGet, "/api/znoise", map[string]any{"fids": []any{float64(11)}, "gids": []any{float64(22), nil}}},
		{"getQR", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetQR(ctx, GetQRParams{UserId: authIDList{"5"}})
		}, http.MethodPost, "/api/friend/mget-qr", map[string]any{"fids": []any{"5"}}},
		{"keepAlive", func(ctx context.Context, a *API) (Raw, error) {
			return a.KeepAlive(ctx, KeepAliveParams{})
		}, http.MethodGet, "/keepalive", map[string]any{"imei": "imei-test"}},
		{"lostFocus", func(ctx context.Context, a *API) (Raw, error) {
			return a.LostFocus(ctx, LostFocusParams{})
		}, http.MethodPost, "/api/social/profile/changefgtobg", map[string]any{}},
		{"scanURL", func(ctx context.Context, a *API) (Raw, error) {
			return a.ScanURL(ctx, ScanURLParams{URL: "https://example.com"})
		}, http.MethodPost, "/api/message/scanurl", map[string]any{"url": "https://example.com"}},
		{"updateActiveStatus on", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateActiveStatus(ctx, UpdateActiveStatusParams{Active: true})
		}, http.MethodGet, "/api/social/profile/ping", map[string]any{"status": float64(1), "imei": "imei-test"}},
		{"updateActiveStatus off", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateActiveStatus(ctx, UpdateActiveStatusParams{})
		}, http.MethodGet, "/api/social/profile/deactive", map[string]any{"status": float64(0), "imei": "imei-test"}},
		{"updateLang default", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateLang(ctx, UpdateLangParams{})
		}, http.MethodGet, "/api/social/profile/updatelang", map[string]any{"language": "VI"}},
		{"updateLang EN", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateLang(ctx, UpdateLangParams{Language: "EN"})
		}, http.MethodGet, "/api/social/profile/updatelang", map[string]any{"language": "EN"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, tc.call)
			if c.Method != tc.method || c.Path != tc.path {
				t.Fatalf("got %s %s, want %s %s", c.Method, c.Path, tc.method, tc.path)
			}
			got := c.Params
			if got == nil {
				got = map[string]any{}
			}
			if !reflect.DeepEqual(got, tc.params) {
				t.Fatalf("params = %s, want %v", paramsJSON(t, c), tc.params)
			}
		})
	}
}

func TestZCAAuth_IDListAcceptsStringOrArray(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "getQR", json.RawMessage(`{"userId":"42"}`))
	})
	if !reflect.DeepEqual(c.Params["fids"], []any{"42"}) {
		t.Fatalf("fids = %v", c.Params["fids"])
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "decryptGids", json.RawMessage(`{"gids":["a","b"]}`))
	})
	if c.Params["globalUids"] != `["a","b"]` {
		t.Fatalf("globalUids = %v", c.Params["globalUids"])
	}
}

func TestZCAAuth_Validation(t *testing.T) {
	_, sess := newFakeZalo(t)
	a := NewAPI(sess, nil)
	if _, err := a.DecryptGids(context.Background(), DecryptGidsParams{}); err == nil {
		t.Error("decryptGids without gids must fail")
	}
	if _, err := a.DecodeGlobalId(context.Background(), DecodeGlobalIdParams{}); err == nil {
		t.Error("decodeGlobalId without ids must fail")
	}
	// encryptGids with nothing to encrypt answers locally, like the JS.
	f, sess := newFakeZalo(t)
	raw, err := NewAPI(sess, nil).EncryptGids(context.Background(), EncryptGidsParams{})
	if err != nil || string(raw) != `{"data":{}}` {
		t.Fatalf("encryptGids empty = %s, %v", raw, err)
	}
	if len(f.calls) != 0 {
		t.Fatal("encryptGids with no uids must not hit the network")
	}
}

func TestZCAAuth_LocalAPIs(t *testing.T) {
	f, sess := newFakeZalo(t)
	sess.UserAgent = "UA/1"
	sess.Language = "vi"
	sess.CookieJar.SetCookies(&DefaultBaseURL, []*http.Cookie{
		{Name: "zpw_sek", Value: "abc"}, {Name: "zpsid", Value: "def"},
	})
	a := NewAPI(sess, nil)
	ctx := context.Background()

	raw, err := a.GetOwnId(ctx, GetOwnIdParams{})
	if err != nil || string(raw) != `"1000"` {
		t.Fatalf("getOwnId = %s, %v", raw, err)
	}

	raw, err = a.GetCookie(ctx, GetCookieParams{})
	if err != nil {
		t.Fatal(err)
	}
	var cookie string
	if err := json.Unmarshal(raw, &cookie); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cookie, "zpw_sek=abc") || !strings.Contains(cookie, "zpsid=def") || !strings.Contains(cookie, "; ") {
		t.Fatalf("getCookie = %q", cookie)
	}

	raw, err = a.GetContext(ctx, GetContextParams{})
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	_ = json.Unmarshal(raw, &c)
	if c["uid"] != "1000" || c["imei"] != "imei-test" || c["userAgent"] != "UA/1" || c["language"] != "vi" ||
		c["apiType"] != float64(DefaultAPIType) || c["apiVersion"] != float64(DefaultAPIVersion) {
		t.Fatalf("getContext = %s", raw)
	}
	if strings.Contains(string(raw), sess.SecretKey) || len(c) != 6 {
		t.Fatalf("getContext leaks extra fields: %s", raw)
	}

	raw, err = a.ExportSession(ctx, ExportSessionParams{})
	if err != nil {
		t.Fatal(err)
	}
	var exp struct {
		UID       string   `json:"uid"`
		IMEI      string   `json:"imei"`
		UserAgent string   `json:"userAgent"`
		Language  string   `json:"language"`
		Cookie    []Cookie `json:"cookie"`
	}
	if err := json.Unmarshal(raw, &exp); err != nil {
		t.Fatal(err)
	}
	if exp.UID != "1000" || exp.IMEI != "imei-test" || exp.UserAgent != "UA/1" || exp.Language != "vi" || len(exp.Cookie) != 2 {
		t.Fatalf("exportSession = %s", raw)
	}
	if strings.Contains(string(raw), sess.SecretKey) {
		t.Fatal("exportSession leaks the secret key")
	}

	// No cookies -> cookie: [] and language falls back to "vi".
	_, bare := newFakeZalo(t)
	bare.Language = ""
	raw, _ = NewAPI(bare, nil).ExportSession(ctx, ExportSessionParams{})
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if arr, ok := m["cookie"].([]any); !ok || len(arr) != 0 || m["language"] != "vi" {
		t.Fatalf("exportSession (bare) = %s", raw)
	}

	if len(f.calls) != 0 {
		t.Fatalf("local APIs made %d network calls", len(f.calls))
	}
}

func TestZCAAuth_DecodeGlobalIdUnwrapsData(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(string, map[string]any) (any, int) {
		return map[string]any{"data": map[string]any{"g1": "777"}}, 0
	}
	raw, err := NewAPI(sess, nil).DecodeGlobalId(context.Background(), DecodeGlobalIdParams{GlobalIds: authIDList{"g1"}})
	if err != nil || string(raw) != `{"g1":"777"}` {
		t.Fatalf("decodeGlobalId = %s, %v", raw, err)
	}
	// decryptGids keeps the raw shape.
	raw, err = NewAPI(sess, nil).DecryptGids(context.Background(), DecryptGidsParams{Gids: authIDList{"g1"}})
	if err != nil || string(raw) != `{"data":{"g1":"777"}}` {
		t.Fatalf("decryptGids = %s, %v", raw, err)
	}
}

func TestZCAAuth_GetNoisedIds(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(string, map[string]any) (any, int) {
		return map[string]any{"fids": []any{"1234567890123456789", "0"}, "gids": []any{"g555"}}, 0
	}
	raw, err := NewAPI(sess, nil).GetNoisedIds(context.Background(),
		GetNoisedIdsParams{Fids: authIDList{"1", "2", "3"}, Gids: authIDList{"9"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"fids":["1234567890123456789","",""],"gids":["555"]}` {
		t.Fatalf("getNoisedIds = %s", raw)
	}
}

func TestZCAAuth_GetNoisedIdsFallback(t *testing.T) {
	f, sess := newFakeZalo(t)
	old := authZwidBaseURL
	authZwidBaseURL = f.srv.URL + "/zwid"
	t.Cleanup(func() { authZwidBaseURL = old })
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/znoise" {
			return nil, 112
		}
		return map[string]any{"fids": []any{"88"}}, 0
	}
	raw, err := NewAPI(sess, nil).GetNoisedIds(context.Background(), GetNoisedIdsParams{Fids: authIDList{"1"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"fids":["88"],"gids":[]}` {
		t.Fatalf("getNoisedIds fallback = %s", raw)
	}
	if len(f.calls) != 2 || f.calls[0].Method != http.MethodGet ||
		f.calls[1].Method != http.MethodPost || f.calls[1].Path != "/zwid/api/znoise" {
		t.Fatalf("calls = %+v", f.calls)
	}

	// Both fail -> the primary error is reported.
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/znoise" {
			return nil, 112
		}
		return nil, 999
	}
	_, err = NewAPI(sess, nil).GetNoisedIds(context.Background(), GetNoisedIdsParams{Fids: authIDList{"1"}})
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.Code != 112 {
		t.Fatalf("err = %v, want primary APIError 112", err)
	}
}

func TestZCAAuth_ResolveGlobalId(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, _ map[string]any) (any, int) {
		switch path {
		case "/api/gid/decrypt":
			return map[string]any{"data": map[string]any{"G": "777"}}, 0
		case "/api/social/group/members":
			return map[string]any{"profiles": map[string]any{
				"777": map[string]any{"id": "777", "displayName": "Lan", "zaloName": "Lan Z", "avatar": "http://a"}}}, 0
		}
		return nil, 1
	}
	raw, err := NewAPI(sess, nil).ResolveGlobalId(context.Background(), ResolveGlobalIdParams{GlobalId: "G"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	want := map[string]any{"globalId": "G", "uid": "777", "displayName": "Lan", "zaloName": "Lan Z", "avatar": "http://a"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolveGlobalId = %s", raw)
	}

	// Not resolvable -> uid null, no profile request.
	f.handle = func(string, map[string]any) (any, int) { return map[string]any{"data": map[string]any{}}, 0 }
	before := len(f.calls)
	raw, err = NewAPI(sess, nil).ResolveGlobalId(context.Background(), ResolveGlobalIdParams{GlobalId: "G"})
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	_ = json.Unmarshal(raw, &got)
	if uid, present := got["uid"]; !present || uid != nil || got["globalId"] != "G" {
		t.Fatalf("resolveGlobalId (unresolved) = %s", raw)
	}
	if len(f.calls) != before+1 {
		t.Fatalf("unresolved lookup made %d calls, want 1", len(f.calls)-before)
	}
}

func TestZCAAuth_ResolveIdentity(t *testing.T) {
	type step struct {
		decode  any // data of /api/gid/decrypt; nil -> inner error
		profile any // data of getprofiles/v2; nil -> inner error
	}
	cases := []struct {
		name     string
		gid      string
		step     step
		status   string
		uid      any
		verified bool
		check    func(t *testing.T, got map[string]any)
	}{
		{name: "empty", gid: "  ", status: IdentityDecodeFailed, uid: nil,
			check: func(t *testing.T, got map[string]any) {
				if got["error"] != "empty globalId" {
					t.Errorf("error = %v", got["error"])
				}
			}},
		{name: "decode failed", gid: "G", step: step{}, status: IdentityDecodeFailed, uid: nil},
		{name: "not visible", gid: "G", step: step{decode: map[string]any{"data": map[string]any{}}},
			status: IdentityNotVisibleOnNick, uid: nil},
		{name: "profile error", gid: "G", step: step{decode: map[string]any{"data": map[string]any{"G": "777"}}},
			status: IdentityResolvedUnverified, uid: "777"},
		{name: "resolved", gid: "G", step: step{
			decode: map[string]any{"data": map[string]any{"G": "777"}},
			profile: map[string]any{"changed_profiles": map[string]any{"777": map[string]any{
				"globalId": "G", "displayName": "", "zaloName": "Lan Z", "avatar": "http://a",
				"phoneNumber": "0900", "bizPkg": map[string]any{"pkgId": 1}}}},
		}, status: IdentityResolved, uid: "777", verified: true,
			check: func(t *testing.T, got map[string]any) {
				if got["displayName"] != "Lan Z" || got["zaloName"] != "Lan Z" || got["avatar"] != "http://a" ||
					got["phoneNumber"] != "0900" || got["accountType"] != "business" || got["backGlobalId"] != "G" {
					t.Errorf("profile fields = %v", got)
				}
			}},
		{name: "ambiguous", gid: "G", step: step{
			decode:  map[string]any{"data": map[string]any{"G": "777"}},
			profile: map[string]any{"changed_profiles": map[string]any{"777": map[string]any{"globalId": "OTHER"}}},
		}, status: IdentityAmbiguous, uid: "777",
			check: func(t *testing.T, got map[string]any) {
				if got["backGlobalId"] != "OTHER" || got["accountType"] != "personal" {
					t.Errorf("fields = %v", got)
				}
			}},
		{name: "no globalId in profile", gid: "G", step: step{
			decode:  map[string]any{"data": map[string]any{"G": "777"}},
			profile: map[string]any{"changed_profiles": map[string]any{"other-key": map[string]any{"displayName": "X"}}},
		}, status: IdentityResolvedUnverified, uid: "777",
			check: func(t *testing.T, got map[string]any) {
				if _, has := got["backGlobalId"]; has || got["displayName"] != "X" {
					t.Errorf("fields = %v", got)
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, sess := newFakeZalo(t)
			f.handle = func(path string, _ map[string]any) (any, int) {
				var data any
				if path == "/api/gid/decrypt" {
					data = tc.step.decode
				} else {
					data = tc.step.profile
				}
				if data == nil {
					return nil, 500
				}
				return data, 0
			}
			raw, err := NewAPI(sess, nil).ResolveIdentity(context.Background(), ResolveIdentityParams{GlobalId: tc.gid})
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got["status"] != tc.status || got["uid"] != tc.uid || got["verified"] != tc.verified {
				t.Fatalf("got %s", raw)
			}
			if got["globalId"] != strings.TrimSpace(tc.gid) || got["resolvedAt"] == nil {
				t.Fatalf("got %s", raw)
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func TestZCAAuth_ResolveIdentityProfileRequest(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/gid/decrypt" {
			return map[string]any{"data": map[string]any{"G": "777"}}, 0
		}
		return map[string]any{}, 0
	}
	if _, err := NewAPI(sess, nil).ResolveIdentity(context.Background(), ResolveIdentityParams{GlobalId: "G"}); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Method != http.MethodPost || c.Path != "/api/social/friend/getprofiles/v2" {
		t.Fatalf("got %s %s", c.Method, c.Path)
	}
	if !reflect.DeepEqual(c.Params["friend_pversion_map"], []any{"777_0"}) || c.Params["avatar_size"] != float64(120) ||
		c.Params["show_online_status"] != float64(1) || c.Params["imei"] != "imei-test" {
		t.Fatalf("params = %s", paramsJSON(t, c))
	}
}

func TestZCAAuth_VerifiedGlobalID(t *testing.T) {
	profileOf := func(key string, fields map[string]any) any {
		return map[string]any{"changed_profiles": map[string]any{key: fields}}
	}
	cases := []struct {
		name    string
		profile any // data of getprofiles/v2; nil -> inner error
		decode  any // data of /api/gid/decrypt; nil -> inner error
		want    string
		wantErr error // nil = no error expected unless anyErr
		anyErr  bool
	}{
		{name: "round trip matches", profile: profileOf("777", map[string]any{"globalId": "G"}),
			decode: map[string]any{"data": map[string]any{"G": "777"}}, want: "G"},
		{name: "profile without globalId", profile: profileOf("777", map[string]any{"displayName": "X"}),
			decode: map[string]any{"data": map[string]any{}}, want: ""},
		{name: "globalId decodes to another uid", profile: profileOf("777", map[string]any{"globalId": "G"}),
			decode: map[string]any{"data": map[string]any{"G": "888"}}, wantErr: ErrIdentityAmbiguous},
		{name: "globalId not visible on decode", profile: profileOf("777", map[string]any{"globalId": "G"}),
			decode: map[string]any{"data": map[string]any{}}, wantErr: ErrIdentityAmbiguous},
		{name: "profile request fails", profile: nil, anyErr: true},
		{name: "decode request fails", profile: profileOf("777", map[string]any{"globalId": "G"}), decode: nil, anyErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, sess := newFakeZalo(t)
			f.handle = func(path string, _ map[string]any) (any, int) {
				data := tc.profile
				if path == "/api/gid/decrypt" {
					data = tc.decode
				}
				if data == nil {
					return nil, 500
				}
				return data, 0
			}
			got, err := NewAPI(sess, nil).VerifiedGlobalID(context.Background(), "uid:777")
			switch {
			case tc.anyErr:
				if err == nil {
					t.Fatalf("expected an error, got gid %q", got)
				}
			case tc.wantErr != nil:
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			case err != nil:
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("gid = %q, want %q", got, tc.want)
			}
		})
	}

	if _, err := NewAPI(nil, nil).VerifiedGlobalID(context.Background(), "777"); err == nil {
		t.Fatal("expected an error without a session")
	}
}
