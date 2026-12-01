package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestZCAProfile_Completeness(t *testing.T) {
	want := []string{
		"changeAccountAvatar", "deleteAvatar", "disableLimitSearchPhoneReminder", "fetchAccountInfo",
		"getAvatarList", "getAvatarUrlProfile", "getEmojiStatusConfig", "getEnterpriseProfiles",
		"getFullAvatar", "getMiniProfile", "getProfileExtra", "getProfileRank",
		"getProfileVerificationStatus", "getSettings", "getUserInfo", "pushProfileVerificationMessage",
		"registerTrialBizAccount", "reuseAvatar", "updateProfile", "updateProfileBio",
		"updateProfileMode", "updateSettings",
	}
	have := map[string]bool{}
	for _, n := range APIDomains()["profile"] {
		have[n] = true
	}
	for _, n := range want {
		if !have[n] {
			t.Errorf("profile API %q is not registered", n)
		}
	}
	if len(have) != len(want) {
		t.Errorf("profile domain has %d APIs, want %d: %v", len(have), len(want), APIDomains()["profile"])
	}
}

func TestZCAProfile_Requests(t *testing.T) {
	gender := 1
	desc := "shop"
	cate := 3
	pbv := int64(7)
	type apiFn = func(ctx context.Context, a *API) (Raw, error)
	cases := []struct {
		name   string
		call   apiFn
		method string
		path   string
		params map[string]any
	}{
		{"deleteAvatar", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteAvatar(ctx, DeleteAvatarParams{PhotoId: profileIDList{"p1", "p2"}})
		}, http.MethodGet, "/api/social/del-avatars", map[string]any{
			"delPhotos": `[{"photoId":"p1"},{"photoId":"p2"}]`, "imei": "imei-test"}},
		{"disableLimitSearchPhoneReminder default uid", func(ctx context.Context, a *API) (Raw, error) {
			return a.DisableLimitSearchPhoneReminder(ctx, DisableLimitSearchPhoneReminderParams{})
		}, http.MethodPost, "/api/social/profile/biz-off-remind", map[string]any{"uid": "1000"}},
		{"disableLimitSearchPhoneReminder uid", func(ctx context.Context, a *API) (Raw, error) {
			return a.DisableLimitSearchPhoneReminder(ctx, DisableLimitSearchPhoneReminderParams{Uid: "55"})
		}, http.MethodPost, "/api/social/profile/biz-off-remind", map[string]any{"uid": "55"}},
		{"fetchAccountInfo", func(ctx context.Context, a *API) (Raw, error) {
			return a.FetchAccountInfo(ctx, FetchAccountInfoParams{})
		}, http.MethodGet, "/api/social/profile/me-v2", nil},
		{"getAvatarList defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetAvatarList(ctx, GetAvatarListParams{})
		}, http.MethodGet, "/api/social/avatar-list", map[string]any{
			"page": float64(1), "albumId": "0", "count": float64(50), "imei": "imei-test"}},
		{"getAvatarList", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetAvatarList(ctx, GetAvatarListParams{Count: 10, Page: 3})
		}, http.MethodGet, "/api/social/avatar-list", map[string]any{
			"page": float64(3), "albumId": "0", "count": float64(10), "imei": "imei-test"}},
		{"getAvatarUrlProfile", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetAvatarUrlProfile(ctx, GetAvatarUrlProfileParams{FriendIds: profileIDList{"7"}})
		}, http.MethodGet, "/api/social/profile/avatar-url", map[string]any{
			"friend_ids": []any{"7"}, "avatar_size": float64(240), "srcReq": float64(-1)}},
		{"getEmojiStatusConfig", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetEmojiStatusConfig(ctx, GetEmojiStatusConfigParams{})
		}, http.MethodGet, "/api/v1/emoji-status/resource-config", map[string]any{"version": float64(0)}},
		{"getEnterpriseProfiles", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetEnterpriseProfiles(ctx, GetEnterpriseProfilesParams{Uids: profileIDList{"7", "8"}})
		}, http.MethodPost, "/api/enterprise/profiles", map[string]any{"uids": []any{"7", "8"}}},
		{"getFullAvatar", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetFullAvatar(ctx, GetFullAvatarParams{FriendId: "7"})
		}, http.MethodGet, "/api/social/profile/avatar", map[string]any{"fid": "7", "imei": "imei-test"}},
		{"getMiniProfile", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetMiniProfile(ctx, GetMiniProfileParams{FriendIds: profileIDList{"7"}})
		}, http.MethodPost, "/api/social/friend/getminiprofiles", map[string]any{
			"friend_ids": []any{"7"}, "avatar_size": float64(120), "incInvalid": float64(1), "srcReq": float64(-1)}},
		{"getProfileExtra default", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetProfileExtra(ctx, GetProfileExtraParams{})
		}, http.MethodGet, "/api/social/profile/extra", map[string]any{"profile_id": "1000", "imei": "imei-test"}},
		{"getProfileRank", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetProfileRank(ctx, GetProfileRankParams{ProfileId: "9"})
		}, http.MethodGet, "/api/social/profile/getrank", map[string]any{"profile_id": "9", "imei": "imei-test"}},
		{"getProfileVerificationStatus", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetProfileVerificationStatus(ctx, GetProfileVerificationStatusParams{})
		}, http.MethodGet, "/api/social/profile/verification/status", map[string]any{"imei": "imei-test"}},
		{"getUserInfo", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetUserInfo(ctx, GetUserInfoParams{UserId: profileIDList{"7", "8_5"}})
		}, http.MethodPost, "/api/social/friend/getprofiles/v2", map[string]any{
			"friend_pversion_map": []any{"7_0", "8_5"}, "avatar_size": float64(120), "language": DefaultLanguage,
			"show_online_status": float64(1), "imei": "imei-test"}},
		{"getUserInfo phonebook", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetUserInfo(ctx, GetUserInfoParams{UserId: profileIDList{"7"}, AvatarSize: 240, PhonebookVersion: &pbv})
		}, http.MethodPost, "/api/social/friend/getprofiles/v2", map[string]any{
			"phonebook_version": float64(7), "friend_pversion_map": []any{"7_0"}, "avatar_size": float64(240),
			"language": DefaultLanguage, "show_online_status": float64(1), "imei": "imei-test"}},
		{"pushProfileVerificationMessage defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.PushProfileVerificationMessage(ctx, PushProfileVerificationMessageParams{})
		}, http.MethodPost, "/api/social/ekyc/push-oa", map[string]any{"uid": "1000", "groupName": "", "type": float64(0)}},
		{"pushProfileVerificationMessage", func(ctx context.Context, a *API) (Raw, error) {
			return a.PushProfileVerificationMessage(ctx, PushProfileVerificationMessageParams{Uid: "5", GroupName: "g", Type: 2})
		}, http.MethodPost, "/api/social/ekyc/push-oa", map[string]any{"uid": "5", "groupName": "g", "type": float64(2)}},
		{"registerTrialBizAccount", func(ctx context.Context, a *API) (Raw, error) {
			return a.RegisterTrialBizAccount(ctx, RegisterTrialBizAccountParams{})
		}, http.MethodPost, "/api/social/profile/biz-register-trial-v2", map[string]any{"uid": "1000", "language": DefaultLanguage}},
		{"reuseAvatar", func(ctx context.Context, a *API) (Raw, error) {
			return a.ReuseAvatar(ctx, ReuseAvatarParams{PhotoId: "p1"})
		}, http.MethodGet, "/api/social/reuse-avatar", map[string]any{
			"photoId": "p1", "isPostSocial": float64(0), "imei": "imei-test"}},
		{"updateProfile no biz", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateProfile(ctx, UpdateProfileParams{
				Profile: &UpdateProfileInfo{Name: "An", Dob: "2000-01-02", Gender: &gender}})
		}, http.MethodPost, "/api/social/profile/update", map[string]any{
			"profile": `{"dob":"2000-01-02","gender":1,"name":"An"}`, "biz": `{}`, "language": DefaultLanguage}},
		{"updateProfile biz", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateProfile(ctx, UpdateProfileParams{
				Profile: &UpdateProfileInfo{Name: "An", Dob: "2000-01-02", Gender: &gender},
				Biz:     &UpdateProfileBiz{Description: &desc, Cate: &cate}})
		}, http.MethodPost, "/api/social/profile/update", map[string]any{
			"profile": `{"dob":"2000-01-02","gender":1,"name":"An"}`, "biz": `{"cate":3,"desc":"shop"}`,
			"language": DefaultLanguage}},
		{"updateProfileBio", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateProfileBio(ctx, UpdateProfileBioParams{Status: "hello"})
		}, http.MethodPost, "/api/social/profile/status", map[string]any{"status": "hello"}},
		{"updateProfileMode", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateProfileMode(ctx, UpdateProfileModeParams{Mode: 2})
		}, http.MethodGet, "/api/social/profile/mode", map[string]any{"mode": float64(2)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, tc.call)
			if c.Method != tc.method || c.Path != tc.path {
				t.Fatalf("got %s %s, want %s %s", c.Method, c.Path, tc.method, tc.path)
			}
			if !reflect.DeepEqual(c.Params, tc.params) {
				t.Fatalf("params = %s, want %v", paramsJSON(t, c), tc.params)
			}
		})
	}
}

// getSettings / updateSettings / the emoji fallback use absolute hosts.
func TestZCAProfile_AbsoluteHosts(t *testing.T) {
	f, sess := newFakeZalo(t)
	oldWPA, oldEmoji := profileWPAChatBaseURL, profileEmojiStatusBaseURL
	profileWPAChatBaseURL, profileEmojiStatusBaseURL = f.srv.URL+"/wpa", f.srv.URL+"/emoji"
	t.Cleanup(func() { profileWPAChatBaseURL, profileEmojiStatusBaseURL = oldWPA, oldEmoji })
	a := NewAPI(sess, nil)
	ctx := context.Background()

	if _, err := a.GetSettings(ctx, GetSettingsParams{}); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Method != http.MethodGet || c.Path != "/wpa/api/setting/me" || len(c.Params) != 0 || c.Query.Get("params") == "" {
		t.Fatalf("getSettings: %s %s %v", c.Method, c.Path, c.Params)
	}

	if _, err := a.UpdateSettings(ctx, UpdateSettingsParams{Type: SettingShowOnlineStatus, Value: 1}); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	if c.Method != http.MethodGet || c.Path != "/wpa/api/setting/update" ||
		!reflect.DeepEqual(c.Params, map[string]any{"show_online_status": float64(1)}) {
		t.Fatalf("updateSettings: %s %s %v", c.Method, c.Path, c.Params)
	}

	// The fake session has no emoji_stt service -> fallback host.
	if _, err := a.GetEmojiStatusConfig(ctx, GetEmojiStatusConfigParams{Version: 4}); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	if c.Method != http.MethodGet || c.Path != "/emoji/api/v1/emoji-status/resource-config" || c.Params["version"] != float64(4) {
		t.Fatalf("getEmojiStatusConfig: %s %s %v", c.Method, c.Path, c.Params)
	}
}

func TestZCAProfile_FetchAccountInfoSendsNoParams(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.FetchAccountInfo(ctx, FetchAccountInfoParams{})
	})
	if c.Query.Has("params") {
		t.Fatal("fetchAccountInfo must not send params")
	}
}

func TestZCAProfile_UpdateProfileBioSendsParamsTwice(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.UpdateProfileBio(ctx, UpdateProfileBioParams{Status: "hi"})
	})
	if c.Query.Get("params") == "" {
		t.Fatal("updateProfileBio must also send params in the query string")
	}
}

func TestZCAProfile_ValidationAndLocal(t *testing.T) {
	f, sess := newFakeZalo(t)
	a := NewAPI(sess, nil)
	ctx := context.Background()
	if _, err := a.GetUserInfo(ctx, GetUserInfoParams{}); err == nil {
		t.Error("getUserInfo without id must fail")
	}
	if _, err := a.UpdateProfile(ctx, UpdateProfileParams{}); err == nil {
		t.Error("updateProfile without profile must fail")
	}
	if _, err := a.UpdateSettings(ctx, UpdateSettingsParams{}); err == nil {
		t.Error("updateSettings without type must fail")
	}
	if _, err := a.ChangeAccountAvatar(ctx, ChangeAccountAvatarParams{}); err == nil {
		t.Error("changeAccountAvatar without file must fail")
	}
	raw, err := a.GetMiniProfile(ctx, GetMiniProfileParams{})
	if err != nil || string(raw) != `{}` {
		t.Errorf("getMiniProfile empty = %s, %v", raw, err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("%d unexpected network calls", len(f.calls))
	}
}

func TestZCAProfile_DynamicCallAcceptsStringOrArray(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "getUserInfo", json.RawMessage(`{"userId":"42","avatarSize":240}`))
	})
	if !reflect.DeepEqual(c.Params["friend_pversion_map"], []any{"42_0"}) || c.Params["avatar_size"] != float64(240) {
		t.Fatalf("params = %s", paramsJSON(t, c))
	}
	if _, has := c.Params["phonebook_version"]; has {
		t.Fatal("phonebook_version must be omitted when not given")
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "deleteAvatar", json.RawMessage(`{"photoId":["a","b"]}`))
	})
	if c.Params["delPhotos"] != `[{"photoId":"a"},{"photoId":"b"}]` {
		t.Fatalf("delPhotos = %v", c.Params["delPhotos"])
	}
}

func TestZCAProfile_ChangeAccountAvatar(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "avatar.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.ChangeAccountAvatar(ctx, ChangeAccountAvatarParams{FilePath: path})
	})
	if c.Method != http.MethodPost || c.Path != "/api/profile/upavatar" {
		t.Fatalf("got %s %s", c.Method, c.Path)
	}
	if c.Params["avatarSize"] != float64(120) || c.Params["language"] != DefaultLanguage {
		t.Fatalf("params = %s", paramsJSON(t, c))
	}
	clientID, _ := c.Params["clientId"].(string)
	if !strings.HasPrefix(clientID, "1000") || len(clientID) != len("1000")+len("15:04 02/01/2006") {
		t.Fatalf("clientId = %q", clientID)
	}
	var meta struct {
		Origin, Processed struct{ Width, Height, Size int }
	}
	if err := json.Unmarshal([]byte(c.Params["metaData"].(string)), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Origin.Width != 4 || meta.Origin.Height != 3 || meta.Processed.Width != 4 ||
		meta.Processed.Height != 3 || meta.Processed.Size != buf.Len() {
		t.Fatalf("metaData = %v", c.Params["metaData"])
	}
	body := string(c.Body)
	if !strings.Contains(body, `name="fileContent"; filename="blob"`) || !strings.Contains(body, "image/jpeg") ||
		!bytes.Contains(c.Body, buf.Bytes()) {
		t.Fatal("multipart body is not the expected fileContent part")
	}
}
