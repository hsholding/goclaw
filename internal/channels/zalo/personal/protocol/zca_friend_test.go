package protocol

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

var friendAPINames = []string{
	"acceptFriendRequest", "blockUser", "blockViewFeed", "changeFriendAlias", "clearUnreadFriendRequests",
	"findUser", "findUserByUsername", "getAliasList", "getAliasListV2", "getAllFriends", "getBlockFriends",
	"getCloseFriends", "getExtraFriendInfo", "getFriendBoardList", "getFriendOnlines", "getFriendProfilesV2",
	"getFriendRecommendations", "getFriendRequestStatus", "getFriendsActivePCWeb", "getFriendsEmojiStatus",
	"getLastReadContactTab", "getMultiUserQRCodes", "getMultiUsersByPhones", "getPhonebookV2",
	"getSentFriendRequest", "lastOnline", "readContactTab", "rejectFriendRequest", "removeFriend",
	"removeFriendAlias", "removeFriendRecommendation", "removeFriendRecommendationV2", "sendFriendRequest",
	"unblockUser", "undoFriendRequest", "updateCloseFriend", "verifyFriend",
}

func TestFriendAPIsRegistered(t *testing.T) {
	if len(friendAPINames) != 37 {
		t.Fatalf("expected list has %d names, want 37", len(friendAPINames))
	}
	got := map[string]bool{}
	for _, n := range APIDomains()["friend"] {
		got[n] = true
	}
	for _, n := range friendAPINames {
		if !got[n] {
			t.Errorf("friend API %q is not registered", n)
		}
	}
	if len(got) != len(friendAPINames) {
		t.Errorf("friend domain has %d registered APIs, want %d", len(got), len(friendAPINames))
	}
}

// TestFriendWireFormat drives every network API through the dynamic registry
// (JSON params in, as a remote caller would) and checks verb, path and payload.
func TestFriendWireFormat(t *testing.T) {
	const get, post = http.MethodGet, http.MethodPost
	type m = map[string]any
	arr := func(v ...any) []any { return v }
	cases := []struct {
		name   string
		in     string
		method string
		path   string
		want   m // nil = no encrypted params at all
	}{
		{"acceptFriendRequest", `{"friendId":"42"}`, post, "/api/friend/accept", m{"fid": "42", "language": "vi"}},
		{"blockUser", `{"userId":"42"}`, post, "/api/friend/block", m{"fid": "42", "imei": "imei-test"}},
		{"blockViewFeed", `{"isBlockFeed":true,"userId":"42"}`, post, "/api/friend/feed/block",
			m{"fid": "42", "isBlockFeed": 1.0, "imei": "imei-test"}},
		{"blockViewFeed", `{"userId":"42"}`, post, "/api/friend/feed/block",
			m{"fid": "42", "isBlockFeed": 0.0, "imei": "imei-test"}},
		{"changeFriendAlias", `{"alias":"Boss","friendId":"42"}`, get, "/api/alias/update",
			m{"friendId": "42", "alias": "Boss", "imei": "imei-test"}},
		{"clearUnreadFriendRequests", `{"uidsSeen":["1","2"]}`, post, "/api/friend/recommendsv2/read-requests",
			m{"uids_seen": arr("1", "2")}},
		{"findUser", `{"phoneNumber":"0901234567"}`, get, "/api/friend/profile/get",
			m{"phone": "84901234567", "avatar_size": 240.0, "language": "vi", "imei": "imei-test", "reqSrc": 40.0}},
		{"findUser", `{"phoneNumber":"84901234567","avatarSize":120}`, get, "/api/friend/profile/get",
			m{"phone": "84901234567", "avatar_size": 120.0, "language": "vi", "imei": "imei-test", "reqSrc": 40.0}},
		{"findUserByUsername", `{"username":"abc"}`, get, "/api/friend/search/by-user-name",
			m{"user_name": "abc", "avatar_size": 240.0}},
		{"getAliasList", `{}`, get, "/api/alias/list", m{"page": 1.0, "count": 100.0, "imei": "imei-test"}},
		{"getAliasList", `{"count":5,"page":3}`, get, "/api/alias/list", m{"page": 3.0, "count": 5.0, "imei": "imei-test"}},
		{"getAliasListV2", ``, get, "/api/alias/list/v2", m{"page": 1.0, "count": 100.0, "src": -1.0, "imei": "imei-test"}},
		{"getAllFriends", ``, get, "/api/social/friend/getfriends",
			m{"incInvalid": 1.0, "page": 1.0, "count": 20000.0, "avatar_size": 120.0, "actiontime": 0.0, "imei": "imei-test"}},
		{"getAllFriends", `{"count":10,"page":2,"avatarSize":240}`, get, "/api/social/friend/getfriends",
			m{"incInvalid": 1.0, "page": 2.0, "count": 10.0, "avatar_size": 240.0, "actiontime": 0.0, "imei": "imei-test"}},
		{"getBlockFriends", ``, get, "/api/friend/blocklistv2", m{"page": 1.0, "count": 50.0, "avatar": 120.0}},
		{"getCloseFriends", ``, get, "/api/social/friend/getclosedfriends", m{}},
		{"getExtraFriendInfo", `{"friendIds":["1","2"]}`, post, "/api/friend/context/multiget",
			m{"fids": arr("1", "2"), "imei": "imei-test"}},
		{"getFriendBoardList", `{"conversationId":"42"}`, get, "/api/friendboard/list",
			m{"conversationId": "42", "version": 0.0, "imei": "imei-test"}},
		{"getFriendOnlines", ``, get, "/api/social/friend/onlines", m{"imei": "imei-test"}},
		{"getFriendProfilesV2", `{"friendIds":["1","2_7"]}`, post, "/api/social/friend/getprofiles/v2",
			m{"phonebook_version": 0.0, "friend_pversion_map": arr("1_0", "2_7"), "avatar_size": 120.0,
				"language": "vi", "show_online_status": 1.0, "imei": "imei-test"}},
		{"getFriendProfilesV2", `{"friendIds":"1","phonebookVersion":9,"avatarSize":240,"language":"en","showOnlineStatus":false}`,
			post, "/api/social/friend/getprofiles/v2",
			m{"phonebook_version": 9.0, "friend_pversion_map": arr("1_0"), "avatar_size": 240.0,
				"language": "en", "show_online_status": 0.0, "imei": "imei-test"}},
		{"getFriendRecommendations", ``, get, "/api/friend/recommendsv2/list", m{"imei": "imei-test"}},
		{"getFriendRequestStatus", `{"friendId":"42"}`, get, "/api/friend/reqstatus", m{"fid": "42", "imei": "imei-test"}},
		{"getFriendsActivePCWeb", ``, get, "/api/social/friend/active-pcweb", nil},
		{"getFriendsEmojiStatus", ``, get, "/api/v1/emoji-status/friends",
			m{"version": 0.0, "fromUid": "0", "maxEmojiStatusId": "0", "page": 1.0}},
		{"getFriendsEmojiStatus", `{"version":3,"fromUid":"77","maxEmojiStatusId":12345,"page":2}`, get,
			"/api/v1/emoji-status/friends", m{"version": 3.0, "fromUid": "77", "maxEmojiStatusId": "12345", "page": 2.0}},
		{"getLastReadContactTab", ``, get, "/api/friend/last-read-contact-tab", nil},
		{"getMultiUserQRCodes", `{"fids":"42"}`, post, "/api/friend/mget-qr", m{"fids": arr("42")}},
		{"getMultiUserQRCodes", `{"fids":["1","2"]}`, post, "/api/friend/mget-qr", m{"fids": arr("1", "2")}},
		{"getMultiUsersByPhones", `{"phoneNumbers":["0901","8490"]}`, get, "/api/friend/profile/multiget",
			m{"phones": arr("84901", "8490"), "avatar_size": 240.0, "language": "vi"}},
		{"getMultiUsersByPhones", `{"phoneNumbers":"0901"}`, get, "/api/friend/profile/multiget",
			m{"phones": arr("84901"), "avatar_size": 240.0, "language": "vi"}},
		{"getPhonebookV2", ``, get, "/api/social/friend/phonebook/v2", m{"phonebook_version": 0.0}},
		{"getPhonebookV2", `{"phonebookVersion":5}`, get, "/api/social/friend/phonebook/v2", m{"phonebook_version": 5.0}},
		{"getSentFriendRequest", ``, get, "/api/friend/requested/list", m{"imei": "imei-test"}},
		{"lastOnline", `{"uid":"42"}`, get, "/api/social/profile/lastOnline",
			m{"uid": "42", "conv_type": 1.0, "imei": "imei-test"}},
		{"readContactTab", `{"ts":1700000000000}`, post, "/api/friend/read-contact-tab", m{"ts": 1700000000000.0}},
		{"rejectFriendRequest", `{"friendId":"42"}`, post, "/api/friend/reject", m{"fid": "42"}},
		{"removeFriend", `{"friendId":"42"}`, post, "/api/friend/remove", m{"fid": "42", "imei": "imei-test"}},
		{"removeFriendAlias", `{"friendId":"42"}`, get, "/api/alias/remove", m{"friendId": "42"}},
		{"removeFriendRecommendation", `{"uid":"42"}`, post, "/api/friend/recommends/remove", m{"uid": "42", "src": 0.0}},
		{"removeFriendRecommendationV2", `{"uid":"42","src":3,"type":2}`, post, "/api/friend/recommendsv2/remove",
			m{"uid": "42", "src": 3.0, "type": 2.0}},
		{"sendFriendRequest", `{"msg":"hi","userId":"42"}`, post, "/api/friend/sendreq",
			m{"toid": "42", "msg": "hi", "reqsrc": 30.0, "imei": "imei-test", "language": "vi", "srcParams": `{"uidTo":"42"}`}},
		{"unblockUser", `{"userId":"42"}`, post, "/api/friend/unblock", m{"fid": "42", "imei": "imei-test"}},
		{"undoFriendRequest", `{"friendId":"42"}`, post, "/api/friend/undo", m{"fid": "42"}},
		{"updateCloseFriend", `{"fids":"42"}`, post, "/api/friend/closefr/update", m{"fids": arr("42"), "action": 1.0}},
		{"updateCloseFriend", `{"fids":["1","2"],"action":0}`, post, "/api/friend/closefr/update",
			m{"fids": arr("1", "2"), "action": 0.0}},
		{"verifyFriend", `{"friendIds":["1","2_3"]}`, post, "/api/social/friend/verify",
			m{"phonebook_version": 0.0, "friend_pversion_map": arr("1_0", "2_3"), "avatar_size": 120.0,
				"language": "vi", "imei": "imei-test"}},
	}

	covered := map[string]bool{}
	for _, tc := range cases {
		covered[tc.name] = true
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
				return a.Call(ctx, tc.name, json.RawMessage(tc.in))
			})
			if c.Method != tc.method || c.Path != tc.path {
				t.Fatalf("got %s %s, want %s %s", c.Method, c.Path, tc.method, tc.path)
			}
			if tc.want == nil {
				if c.Params != nil || c.Query.Get("params") != "" {
					t.Fatalf("expected no params, got %s", paramsJSON(t, c))
				}
				return
			}
			if c.Method == get && c.Query.Get("params") == "" {
				t.Fatalf("GET must carry params in the query string")
			}
			got := map[string]any(c.Params)
			if got == nil {
				got = map[string]any{}
			}
			if !reflect.DeepEqual(got, map[string]any(tc.want)) {
				want, _ := json.Marshal(tc.want)
				t.Fatalf("payload mismatch\n got: %s\nwant: %s", paramsJSON(t, c), want)
			}
		})
	}
	for _, n := range friendAPINames {
		if !covered[n] {
			t.Errorf("no wire-format case for %q", n)
		}
	}
}

func TestFriendReadContactTabDefaultsToNow(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.ReadContactTab(ctx, ReadContactTabParams{})
	})
	if ts, _ := c.Params["ts"].(float64); ts < 1.7e12 {
		t.Fatalf("ts = %v, want current unix millis", c.Params["ts"])
	}
}

func TestFriendPhoneNormalisationDependsOnLanguage(t *testing.T) {
	if got := friendNormPhone("0901234567", "vi"); got != "84901234567" {
		t.Errorf("vi: got %q", got)
	}
	if got := friendNormPhone("0901234567", "en"); got != "0901234567" {
		t.Errorf("en: got %q, want unchanged", got)
	}
	if got := friendNormPhone("+84901234567", "vi"); got != "+84901234567" {
		t.Errorf("non-zero prefix: got %q, want unchanged", got)
	}

	// End to end with a non-vi session: number and language go out untouched.
	f, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["friend"] = []string{f.srv.URL}
	sess.Language = "en"
	if _, err := NewAPI(sess, nil).FindUser(context.Background(), FindUserParams{PhoneNumber: "0901"}); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Params["phone"] != "0901" || c.Params["language"] != "en" {
		t.Fatalf("unexpected params %s", paramsJSON(t, c))
	}
}

func TestFriendEmojiStatusFallbackDomain(t *testing.T) {
	// Without an emoji_stt service the JS falls back to a fixed domain. Point
	// the session's HTTP client at the fake server to observe the host used.
	f, sess := newFakeZalo(t)
	var host string
	sess.Client = &http.Client{Transport: friendRoundTripper(func(r *http.Request) (*http.Response, error) {
		host = r.URL.Scheme + "://" + r.URL.Host
		u := *r.URL
		target := strings.TrimPrefix(f.srv.URL, "http://")
		u.Scheme, u.Host = "http", target
		r2 := r.Clone(r.Context())
		r2.URL, r2.Host = &u, target
		return http.DefaultTransport.RoundTrip(r2)
	})}
	if _, err := NewAPI(sess, nil).GetFriendsEmojiStatus(context.Background(), GetFriendsEmojiStatusParams{}); err != nil {
		t.Fatal(err)
	}
	if host != friendEmojiStatusFallback {
		t.Fatalf("host = %q, want %q", host, friendEmojiStatusFallback)
	}
	if c := f.last(); c.Path != "/api/v1/emoji-status/friends" {
		t.Fatalf("path = %q", c.Path)
	}
}

type friendRoundTripper func(*http.Request) (*http.Response, error)

func (f friendRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFriendValidationAndLocalShortCircuits(t *testing.T) {
	f, sess := newFakeZalo(t)
	a := NewAPI(sess, nil)
	ctx := context.Background()

	for name, in := range map[string]string{
		"findUser":              `{}`,
		"getMultiUsersByPhones": `{}`,
		"getFriendProfilesV2":   `{"friendIds":[]}`,
		"verifyFriend":          `{}`,
	} {
		if _, err := a.Call(ctx, name, json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Errorf("%s: err = %v, want a missing-argument error", name, err)
		}
	}
	for name, in := range map[string]string{
		"clearUnreadFriendRequests": `{}`,
		"getExtraFriendInfo":        `{"friendIds":[]}`,
	} {
		raw, err := a.Call(ctx, name, json.RawMessage(in))
		if err != nil || string(raw) != "{}" {
			t.Errorf("%s: got %s, %v; want {} with no request", name, raw, err)
		}
	}
	f.mu.Lock()
	n := len(f.calls)
	f.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d HTTP calls were made, want 0", n)
	}
}

func TestFriendOnlinesStatusIsFlattened(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(string, map[string]any) (any, int) {
		return map[string]any{
			"predefine": []string{"a"},
			"onlines": []map[string]any{
				{"userId": "1", "status": `{"status":"online","ts":1}`},
				{"userId": "2", "status": "plain"},
				{"userId": "3", "status": 5},
			},
		}, 0
	}
	raw, err := NewAPI(sess, nil).GetFriendOnlines(context.Background(), GetFriendOnlinesParams{})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Predefine []string `json:"predefine"`
		Onlines   []struct {
			UserID string `json:"userId"`
			Status any    `json:"status"`
		} `json:"onlines"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Onlines) != 3 || len(got.Predefine) != 1 {
		t.Fatalf("unexpected shape: %s", raw)
	}
	if got.Onlines[0].Status != "online" || got.Onlines[1].Status != "plain" || got.Onlines[2].Status != 5.0 {
		t.Fatalf("unexpected statuses: %s", raw)
	}

	// Anything that is not the expected shape passes through byte-for-byte.
	for _, in := range []string{`[]`, `{"onlines":"x"}`, `{"onlines":[{"status":"plain"}]}`, `null`} {
		if out := friendFlattenOnlineStatus(Raw(in)); string(out) != in {
			t.Errorf("friendFlattenOnlineStatus(%s) = %s, want unchanged", in, out)
		}
	}
}
