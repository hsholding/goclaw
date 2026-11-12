package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// groupCall invokes an API through the dynamic registry, which also checks
// the JSON tags of the params structs.
func groupCall(name, params string) func(context.Context, *API) (Raw, error) {
	return func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, name, json.RawMessage(params))
	}
}

func TestGroupAPIWireFormat(t *testing.T) {
	const (
		get  = http.MethodGet
		post = http.MethodPost
	)
	cases := []struct {
		name   string
		params string
		method string
		path   string
		want   string // expected decrypted params as JSON; "" = no params sent
	}{
		{"addGroupBlockedMember", `{"memberId":"u1","groupId":"g1"}`, get, "/api/group/blockedmems/add",
			`{"grid":"g1","members":["u1"]}`},
		{"addGroupDeputy", `{"memberId":["u1","u2"],"groupId":"99"}`, get, "/api/group/admins/add",
			`{"grid":"99","members":["u1","u2"],"imei":"imei-test"}`},
		{"addUserToGroup", `{"memberId":["u1","u2"],"groupId":"99"}`, post, "/api/group/invite/v2",
			`{"grid":"99","members":["u1","u2"],"memberTypes":[-1,-1],"imei":"imei-test","clientLang":"vi"}`},
		{"analyseGroup", `{"groupId":"g99"}`, get, "/api/group/analyse", `{"grid":"99"}`},
		{"changeGroupName", `{"name":"New","groupId":"99"}`, post, "/api/group/updateinfo",
			`{"grid":"99","gname":"New","imei":"imei-test"}`},
		{"changeGroupOwner", `{"memberId":"u1","groupId":"99"}`, get, "/api/group/change-owner",
			`{"grid":"99","newAdminId":"u1","imei":"imei-test","language":"vi"}`},
		{"checkQuotaCommunityMember", `{"groupId":"g99","uid":123}`, get, "/api/group/quota/members-comm",
			`{"language":"vi","grId":"99","uid":"123"}`},
		{"deleteGroupInviteBox", `{"groupId":["1","2"],"blockFutureInvite":true}`, get, "/api/group/inv-box/mdel-inv",
			`{"invitations":"[{\"grid\":\"1\"},{\"grid\":\"2\"}]","block":1}`},
		{"deleteGroupInviteBox", `{"groupId":"1"}`, get, "/api/group/inv-box/mdel-inv",
			`{"invitations":"[{\"grid\":\"1\"}]","block":0}`},
		{"disableGroupLink", `{"groupId":"99"}`, get, "/api/group/link/disable", `{"grid":"99"}`},
		{"disperseGroup", `{"groupId":"99"}`, post, "/api/group/disperse", `{"grid":"99","imei":"imei-test"}`},
		{"enableGroupLink", `{"groupId":"99"}`, get, "/api/group/link/new", `{"grid":"99","imei":"imei-test"}`},
		{"getAllGroups", ``, get, "/api/group/getlg/v4", ""},
		{"getE2eeGroupList", `{}`, get, "/api/group/getlg/e2ee", ""},
		{"getExtraGroupInfo", `{"groupIds":["g1","2"]}`, post, "/api/group/userctx/multiget",
			`{"grids":["1","2"],"imei":"imei-test"}`},
		{"getGroupBlockedMember", `{"groupId":"99"}`, get, "/api/group/blockedmems/list",
			`{"grid":"99","page":1,"count":50,"imei":"imei-test"}`},
		{"getGroupBlockedMember", `{"groupId":"99","page":3,"count":10}`, get, "/api/group/blockedmems/list",
			`{"grid":"99","page":3,"count":10,"imei":"imei-test"}`},
		{"getGroupChatHistory", `{"groupId":"g99"}`, get, "/api/cm/getrecentv2",
			`{"groupId":"99","globalMsgId":0,"count":50,"msgIds":[],"imei":"imei-test","src":3}`},
		{"getGroupChatHistory", `{"groupId":"99","count":7,"useOldEndpoint":true,"cursor":"555","isOA":true,"src":1}`, get, "/api/cm/getoldv2",
			`{"groupId":"99","globalMsgId":"555","count":7,"msgIds":[],"imei":"imei-test","src":1,"isOA":1}`},
		{"getGroupCloudMessageJump", `{"groupId":"g99","globalMsgId":12345}`, get, "/api/cm/rgetv2",
			`{"groupId":"99","globalMsgId":"12345","count":20,"msgJump":1,"msgIds":[],"src":3}`},
		{"getGroupCloudMessageJump", `{"groupId":"99","globalMsgId":"1","count":500,"msgJump":0}`, get, "/api/cm/rgetv2",
			`{"groupId":"99","globalMsgId":"1","count":50,"msgJump":0,"msgIds":[],"src":3}`},
		{"getGroupCloudMessagePath", `{"groupId":"g99","globalMsgId":"77"}`, get, "/api/cm/getpath",
			`{"groupId":"99","globalMsgId":"77","count":50,"reverse":0}`},
		{"getGroupCloudMessagePath", `{"groupId":"99","globalMsgId":77,"count":5,"reverse":true,"rGlobalMsgId":"8","rOwnerId":"9","rClientMsgId":"10"}`, get, "/api/cm/getpath",
			`{"groupId":"99","globalMsgId":77,"count":5,"reverse":1,"rGlobalMsgId":"8","rOwnerId":"9","rClientMsgId":"10"}`},
		{"getGroupCloudMessagePath", `{"groupId":"99","rGlobalMsgId":"8"}`, get, "/api/cm/getpath",
			`{"groupId":"99","count":50,"reverse":0}`},
		{"getGroupHistoryLegacy", `{"groupId":"g99"}`, get, "/api/group/history", `{"grid":"99","count":20}`},
		{"getGroupInfo", `{"groupId":"99"}`, post, "/api/group/getmg-v2", `{"gridVerMap":"{\"99\":0}"}`},
		{"getGroupInfo", `{"groupId":["1","2"]}`, post, "/api/group/getmg-v2", `{"gridVerMap":"{\"1\":0,\"2\":0}"}`},
		{"getGroupInfoV2", `{"groupId":"99"}`, post, "/api/group/getgi/v2", `{"grid":"99"}`},
		{"getGroupInfoV2", `{"groupId":"g99","mpage":2}`, get, "/api/group/getgi/v2",
			`{"grid":"99","avatar_size":120,"member_avatar_size":120,"mpage":2,"mcount":100,"imei":"imei-test"}`},
		{"getGroupInfoV2", `{"groupId":"99","mcount":50}`, get, "/api/group/getgi/v2",
			`{"grid":"99","avatar_size":120,"member_avatar_size":120,"mpage":1,"mcount":50,"imei":"imei-test"}`},
		{"getGroupInfoV2", `{"groupId":"99","useV1Endpoint":true}`, get, "/api/group/getgi",
			`{"grid":"99","avatar_size":120,"member_avatar_size":120}`},
		{"getGroupInviteBoxInfo", `{"groupId":"99"}`, get, "/api/group/inv-box/inv-info", `{"grId":"99","mcount":10,"mpage":1}`},
		{"getGroupInviteBoxList", `{}`, get, "/api/group/inv-box/list",
			`{"mpage":1,"page":0,"invPerPage":12,"mcount":10,"lastGroupId":null,"avatar_size":120,"member_avatar_size":120}`},
		{"getGroupLinkDetail", `{"groupId":"99"}`, get, "/api/group/link/detail", `{"grid":"99","imei":"imei-test"}`},
		{"getGroupLinkInfo", `{"link":"https://zalo.me/g/abc"}`, get, "/api/group/link/ginfo",
			`{"link":"https://zalo.me/g/abc","avatar_size":120,"member_avatar_size":120,"mpage":1}`},
		{"getGroupListV3", `{}`, get, "/api/group/getlg/v3",
			`{"page":1,"count":100,"avatar_size":120,"member_avatar_size":120,"imei":"imei-test"}`},
		{"getGroupMembersInfo", `{"memberId":["1","2_0"]}`, get, "/api/social/group/members",
			`{"friend_pversion_map":["1_0","2_0"]}`},
		{"getGroupMessageStatus", `{"groupId":"g99","memberIds":["1",2]}`, post, "/api/group/getStatusMsg",
			`{"param":"{\"data\":[{\"tId\":\"99\",\"ids\":[\"1\",\"2\"]}]}"}`},
		{"getGroupMessageStatus", `{"items":[{"tId":"g1","ids":["5"]},{"tId":"2","ids":[]}]}`, post, "/api/group/getStatusMsg",
			`{"param":"{\"data\":[{\"tId\":\"1\",\"ids\":[\"5\"]},{\"tId\":\"2\",\"ids\":[]}]}"}`},
		{"getMultiGroupCloudMessages", `{"groupIds":["g1","2"]}`, get, "/api/cm/mget", `{"groupIds":["1","2"]}`},
		{"getPendingGroupMembers", `{"groupId":"99"}`, get, "/api/group/pending-mems/list", `{"grid":"99","imei":"imei-test"}`},
		{"getQuotaCommunity", `{}`, get, "/api/group/quota/community", `{"language":"vi","grId":null}`},
		{"getQuotaCommunity", `{"groupId":"g99","language":"en"}`, get, "/api/group/quota/community", `{"language":"en","grId":"99"}`},
		{"getRelatedFriendGroup", `{"friendId":"1"}`, post, "/api/friend/group/related",
			`{"friend_ids":"[\"1\"]","imei":"imei-test"}`},
		{"inviteUserToGroups", `{"userId":"u1","groupId":"99"}`, get, "/api/group/invite/multi",
			`{"grids":["99"],"member":"u1","memberType":-1,"srcInteraction":2,"clientLang":"vi"}`},
		{"joinGroupInviteBox", `{"groupId":"99"}`, get, "/api/group/inv-box/join", `{"grid":"99","lang":"vi"}`},
		{"joinGroupLink", `{"link":"https://zalo.me/g/abc"}`, get, "/api/group/link/join",
			`{"link":"https://zalo.me/g/abc","clientLang":"vi"}`},
		{"leaveGroup", `{"groupId":"99","silent":true}`, post, "/api/group/leave",
			`{"grids":["99"],"imei":"imei-test","silent":1,"language":"vi"}`},
		{"removeGroupBlockedMember", `{"memberId":"u1","groupId":"99"}`, get, "/api/group/blockedmems/remove",
			`{"grid":"99","members":["u1"]}`},
		{"removeGroupDeputy", `{"memberId":"u1","groupId":"99"}`, get, "/api/group/admins/remove",
			`{"grid":"99","members":["u1"],"imei":"imei-test"}`},
		{"removeGroupTopic", `{"groupId":"g99"}`, post, "/api/group/topic/remove", `{"grid":"99"}`},
		{"removeUserFromGroup", `{"memberId":["u1"],"groupId":"99"}`, post, "/api/group/kickout",
			`{"grid":"99","members":["u1"],"imei":"imei-test"}`},
		{"removeUserFromGroups", `{"groupIds":["g1","2"],"memberId":"u1"}`, get, "/api/group/kickout/multi",
			`{"grids":["1","2"],"member":"u1","srcInteraction":2}`},
		{"reviewPendingMemberRequest", `{"members":"u1","isApprove":true,"groupId":"99"}`, get, "/api/group/pending-mems/review",
			`{"grid":"99","members":["u1"],"isApprove":1}`},
		{"updateGroupSettings", `{"groupId":"99","joinAppr":true,"lockSendMsg":true}`, get, "/api/group/setting/update",
			`{"blockName":0,"signAdminMsg":0,"setTopicOnly":0,"enableMsgHistory":0,"joinAppr":1,"lockCreatePost":0,` +
				`"lockCreatePoll":0,"lockSendMsg":1,"lockViewMember":0,"bannFeature":0,"dirtyMedia":0,"banDuration":0,` +
				`"blocked_members":[],"grid":"99","imei":"imei-test"}`},
		{"upgradeGroupToCommunity", `{"groupId":"99"}`, get, "/api/group/upgrade/community", `{"grId":"99","language":"vi"}`},
		{"getGroupInfoLegacy", `{"groupId":"99"}`, post, "/api/group/getmg",
			`{"grids":["99"],"avatar_size":120,"member_avatar_size":120,"imei":"imei-test"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, groupCall(tc.name, tc.params))
			if c.Method != tc.method || c.Path != tc.path {
				t.Fatalf("got %s %s, want %s %s", c.Method, c.Path, tc.method, tc.path)
			}
			if tc.want == "" {
				if c.Params != nil || c.Query.Get("params") != "" {
					t.Fatalf("expected no params, got %v", c.Params)
				}
				return
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(c.Params, want) {
				t.Fatalf("params mismatch\n got: %s\nwant: %s", paramsJSON(t, c), tc.want)
			}
		})
	}
}

func TestGroupCloudMessageQueryNretry(t *testing.T) {
	for name, params := range map[string]string{
		"getGroupChatHistory":        `{"groupId":"1"}`,
		"getGroupCloudMessageJump":   `{"groupId":"1","globalMsgId":"2"}`,
		"getGroupCloudMessagePath":   `{"groupId":"1"}`,
		"getMultiGroupCloudMessages": `{"groupIds":["1"],"nretry":0}`,
	} {
		c := callAndCapture(t, groupCall(name, params))
		if c.Query.Get("nretry") != "0" {
			t.Errorf("%s: nretry = %q, want 0", name, c.Query.Get("nretry"))
		}
	}
	c := callAndCapture(t, groupCall("getMultiGroupCloudMessages", `{"groupIds":["1"],"nretry":2}`))
	if c.Query.Get("nretry") != "2" {
		t.Errorf("nretry = %q, want 2", c.Query.Get("nretry"))
	}
}

func TestGroupCreateGroup(t *testing.T) {
	c := callAndCapture(t, groupCall("createGroup", `{"members":["1","2"]}`))
	if c.Method != http.MethodPost || c.Path != "/api/group/create/v2" {
		t.Fatalf("got %s %s", c.Method, c.Path)
	}
	if c.Query.Get("params") == "" {
		t.Fatal("createGroup must send params in the query string")
	}
	p := c.Params
	if p["nameChanged"] != float64(0) || p["createLink"] != float64(1) || p["zsource"] != float64(601) ||
		p["clientLang"] != "vi" || p["imei"] != "imei-test" {
		t.Fatalf("unexpected params: %s", paramsJSON(t, c))
	}
	if v, ok := p["gdesc"]; !ok || v != nil {
		t.Fatalf("gdesc must be sent as null: %s", paramsJSON(t, c))
	}
	if !reflect.DeepEqual(p["members"], []any{"1", "2"}) || !reflect.DeepEqual(p["membersTypes"], []any{float64(-1), float64(-1)}) {
		t.Fatalf("unexpected members: %s", paramsJSON(t, c))
	}
	if _, ok := p["clientId"].(float64); !ok {
		t.Fatalf("clientId must be a number: %s", paramsJSON(t, c))
	}
	if g, _ := p["gname"].(string); !regexp.MustCompile(`^\d{13}$`).MatchString(g) {
		t.Fatalf("default gname must be a timestamp string, got %q", g)
	}

	c = callAndCapture(t, groupCall("createGroup", `{"members":["1"],"name":"Team"}`))
	if c.Params["gname"] != "Team" || c.Params["nameChanged"] != float64(1) {
		t.Fatalf("unexpected named params: %s", paramsJSON(t, c))
	}
}

func TestGroupCreateGroupUploadsAvatar(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/group/create/v2" {
			return map[string]any{"groupId": "4242"}, 0
		}
		return map[string]any{}, 0
	}
	img := groupWritePNG(t, 8, 6)
	params, _ := json.Marshal(map[string]any{"members": []string{"1"}, "avatarPath": img})
	data, err := NewAPI(sess, nil).Call(context.Background(), "createGroup", params)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "4242") {
		t.Fatalf("createGroup must return the create response, got %s", data)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 2 || f.calls[1].Path != "/api/group/upavatar" || f.calls[1].Params["grid"] != "4242" {
		t.Fatalf("expected an avatar upload for group 4242, calls: %+v", f.calls)
	}
}

func groupWritePNG(t *testing.T, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "avatar.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGroupChangeGroupAvatar(t *testing.T) {
	img := groupWritePNG(t, 320, 240)
	for _, key := range []string{"filePath", "avatarSource"} {
		params, _ := json.Marshal(map[string]any{key: img, "groupId": "99"})
		c := callAndCapture(t, groupCall("changeGroupAvatar", string(params)))
		if c.Method != http.MethodPost || c.Path != "/api/group/upavatar" {
			t.Fatalf("got %s %s", c.Method, c.Path)
		}
		p := c.Params
		if p["grid"] != "99" || p["avatarSize"] != float64(120) || p["imei"] != "imei-test" ||
			p["originWidth"] != float64(320) || p["originHeight"] != float64(240) {
			t.Fatalf("unexpected params: %s", paramsJSON(t, c))
		}
		if id, _ := p["clientId"].(string); !regexp.MustCompile(`^g99\d\d:\d\d \d\d/\d\d/\d{4}$`).MatchString(id) {
			t.Fatalf("unexpected clientId %q", id)
		}
		body := string(c.Body)
		if !strings.Contains(body, `name="fileContent"`) || !strings.Contains(body, `filename="blob"`) ||
			!strings.Contains(body, "image/jpeg") || !strings.Contains(body, "\x89PNG") {
			t.Fatalf("unexpected multipart body (%d bytes)", len(body))
		}
	}

	// Undecodable image: dimensions fall back to 1080 like JS.
	raw := filepath.Join(t.TempDir(), "x.bin")
	if err := os.WriteFile(raw, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.ChangeGroupAvatar(ctx, ChangeGroupAvatarParams{FilePath: raw, GroupID: "1"})
	})
	if c.Params["originWidth"] != float64(1080) || c.Params["originHeight"] != float64(1080) {
		t.Fatalf("expected 1080 fallback: %s", paramsJSON(t, c))
	}
}

func TestGroupChangeGroupNameEmptyUsesTimestamp(t *testing.T) {
	c := callAndCapture(t, groupCall("changeGroupName", `{"groupId":"99"}`))
	if g, _ := c.Params["gname"].(string); !regexp.MustCompile(`^\d{13}$`).MatchString(g) {
		t.Fatalf("gname = %q, want a timestamp", g)
	}
}

func TestGroupValidation(t *testing.T) {
	_, sess := newFakeZalo(t)
	a := NewAPI(sess, nil)
	for name, params := range map[string]string{
		"analyseGroup":               `{}`,
		"checkQuotaCommunityMember":  `{"groupId":"1"}`,
		"createGroup":                `{"members":[]}`,
		"getGroupChatHistory":        `{}`,
		"getGroupCloudMessageJump":   `{}`,
		"getGroupCloudMessagePath":   `{}`,
		"getGroupHistoryLegacy":      `{}`,
		"getGroupInfoV2":             `{}`,
		"getGroupMessageStatus":      `{}`,
		"getMultiGroupCloudMessages": `{"groupIds":[]}`,
		"changeGroupAvatar":          `{"groupId":"1"}`,
		"getGroupMembersFull":        `{}`,
		"getGroupInfoLegacy":         `{}`,
	} {
		if _, err := a.Call(context.Background(), name, json.RawMessage(params)); err == nil ||
			!strings.Contains(err.Error(), "zalo_personal: "+name+":") {
			t.Errorf("%s: expected a validation error, got %v", name, err)
		}
	}
}

func TestGroupGetExtraGroupInfoEmpty(t *testing.T) {
	f, sess := newFakeZalo(t)
	data, err := NewAPI(sess, nil).GetExtraGroupInfo(context.Background(), GetExtraGroupInfoParams{})
	if err != nil || string(data) != `{}` {
		t.Fatalf("got %s, %v", data, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 0 {
		t.Fatalf("expected no request, got %d", len(f.calls))
	}
}

func TestGroupJoinGroupLinkStatuses(t *testing.T) {
	run := func(code int, params string) (string, error) {
		f, sess := newFakeZalo(t)
		f.handle = func(string, map[string]any) (any, int) { return map[string]any{"grid": "5"}, code }
		data, err := NewAPI(sess, nil).Call(context.Background(), "joinGroupLink", json.RawMessage(params))
		return string(data), err
	}
	const link = `{"link":"https://zalo.me/g/abc"}`
	if got, err := run(240, link); err != nil || got != `{"status":"pending_approval"}` {
		t.Fatalf("240: got %s, %v", got, err)
	}
	if got, err := run(178, link); err != nil || got != `{"status":"already_member"}` {
		t.Fatalf("178: got %s, %v", got, err)
	}
	got, err := run(0, link)
	if err != nil {
		t.Fatal(err)
	}
	var ok struct {
		Status string         `json:"status"`
		Data   map[string]any `json:"data"`
	}
	if json.Unmarshal([]byte(got), &ok) != nil || ok.Status != "joined" || ok.Data["grid"] != "5" {
		t.Fatalf("success: got %s", got)
	}
	// Other errors are always returned.
	if _, err := run(164, link); ErrorCode(err) != 164 {
		t.Fatalf("164: got %v", err)
	}
	// throwOnPending restores the zca-js behaviour.
	for _, code := range []int{240, 178} {
		_, err := run(code, `{"link":"x","throwOnPending":true}`)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != code {
			t.Fatalf("throwOnPending %d: got %v", code, err)
		}
	}
}

func TestGroupChatHistoryPaging(t *testing.T) {
	f, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["group_cloud_message"] = []string{f.srv.URL}
	msg := func(id string, from string) map[string]any {
		return map[string]any{"msgId": id, "uidFrom": from, "idTo": "99", "content": "m" + id}
	}
	f.handle = func(path string, p map[string]any) (any, int) {
		if path != "/api/cm/getrecentv2" {
			t.Errorf("unexpected path %s", path)
		}
		switch p["globalMsgId"] {
		case float64(0):
			return map[string]any{"groupMsgs": []any{msg("1", "0"), msg("2", "7")}, "hasMore": 1, "lastMsgId": json.Number("1234567890123456789")}, 0
		case "1234567890123456789": // large IDs go back as strings, like zca-js
			return map[string]any{"groupMsgs": []any{msg("2", "7"), msg("3", "8")}, "hasMore": 1, "lastMsgId": 300}, 0
		case float64(300):
			return map[string]any{"groupMsgs": []any{msg("4", "8")}, "hasMore": 0, "lastMsgId": 400, "extra": "kept"}, 0
		}
		t.Errorf("unexpected cursor %v", p["globalMsgId"])
		return nil, 0
	}
	data, err := NewAPI(sess, nil).Call(context.Background(), "getGroupChatHistory", json.RawMessage(`{"groupId":"g99","count":120}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		GroupMsgs []struct {
			Type     int    `json:"type"`
			ThreadID string `json:"threadId"`
			IsSelf   bool   `json:"isSelf"`
			Data     struct {
				MsgID   string `json:"msgId"`
				UIDFrom string `json:"uidFrom"`
			} `json:"data"`
		} `json:"groupMsgs"`
		NextCursor json.Number `json:"nextCursor"`
		LastMsgID  json.Number `json:"lastMsgId"`
		Extra      string      `json:"extra"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	var ids []string
	for _, m := range out.GroupMsgs {
		ids = append(ids, m.Data.MsgID)
		if m.Type != 1 || m.ThreadID != "99" {
			t.Errorf("bad wrapper: %+v", m)
		}
	}
	if !reflect.DeepEqual(ids, []string{"1", "2", "3", "4"}) {
		t.Fatalf("messages = %v, want deduplicated 1..4", ids)
	}
	if !out.GroupMsgs[0].IsSelf || out.GroupMsgs[0].Data.UIDFrom != "1000" || out.GroupMsgs[1].IsSelf {
		t.Fatalf("isSelf / uidFrom rewrite wrong: %s", data)
	}
	if out.NextCursor != "400" || out.LastMsgID != "400" || out.Extra != "kept" {
		t.Fatalf("last page fields wrong: %s", data)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 3 {
		t.Fatalf("expected 3 pages, got %d", len(f.calls))
	}
	// count shrinks by what was already collected: min(50, 120-n).
	for i, want := range []float64{50, 50, 50} {
		if f.calls[i].Params["count"] != want {
			t.Errorf("page %d count = %v, want %v", i, f.calls[i].Params["count"], want)
		}
	}
}

func TestGroupChatHistoryStops(t *testing.T) {
	t.Run("count reached", func(t *testing.T) {
		f, sess := newFakeZalo(t)
		sess.LoginInfo.ZpwServiceMapV3.All["group_cloud_message"] = []string{f.srv.URL}
		f.handle = func(_ string, p map[string]any) (any, int) {
			if p["count"] != float64(2) {
				t.Errorf("count = %v, want 2", p["count"])
			}
			return map[string]any{"groupMsgs": []any{
				map[string]any{"msgId": "1"}, map[string]any{"msgId": "2"}, map[string]any{"msgId": "3"},
			}, "hasMore": 1, "lastMsgId": "9"}, 0
		}
		data, err := NewAPI(sess, nil).GetGroupChatHistory(context.Background(), GetGroupChatHistoryParams{GroupID: "1", Count: new(2)})
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			GroupMsgs  []json.RawMessage `json:"groupMsgs"`
			NextCursor string            `json:"nextCursor"`
		}
		if json.Unmarshal(data, &out) != nil || len(out.GroupMsgs) != 2 || out.NextCursor != "9" {
			t.Fatalf("got %s", data)
		}
		if n := len(f.calls); n != 1 {
			t.Fatalf("expected 1 request, got %d", n)
		}
	})
	t.Run("cursor does not move", func(t *testing.T) {
		f, sess := newFakeZalo(t)
		sess.LoginInfo.ZpwServiceMapV3.All["group_cloud_message"] = []string{f.srv.URL}
		f.handle = func(string, map[string]any) (any, int) {
			return map[string]any{"groupMsgs": []any{map[string]any{"msgId": "1"}}, "hasMore": 1, "lastMsgId": "55"}, 0
		}
		_, err := NewAPI(sess, nil).Call(context.Background(), "getGroupChatHistory", json.RawMessage(`{"groupId":"1","cursor":"55"}`))
		if err != nil {
			t.Fatal(err)
		}
		if n := len(f.calls); n != 1 {
			t.Fatalf("expected 1 request, got %d", n)
		}
	})
	t.Run("maxPages", func(t *testing.T) {
		f, sess := newFakeZalo(t)
		sess.LoginInfo.ZpwServiceMapV3.All["group_cloud_message"] = []string{f.srv.URL}
		n := 0
		f.handle = func(string, map[string]any) (any, int) {
			n++
			return map[string]any{"groupMsgs": []any{map[string]any{"msgId": n}}, "hasMore": 1, "lastMsgId": n}, 0
		}
		_, err := NewAPI(sess, nil).Call(context.Background(), "getGroupChatHistory", json.RawMessage(`{"groupId":"1","maxPages":2}`))
		if err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Fatalf("expected 2 requests, got %d", n)
		}
	})
	t.Run("no message list", func(t *testing.T) {
		f, sess := newFakeZalo(t)
		sess.LoginInfo.ZpwServiceMapV3.All["group_cloud_message"] = []string{f.srv.URL}
		f.handle = func(string, map[string]any) (any, int) { return map[string]any{"foo": 1}, 0 }
		data, err := NewAPI(sess, nil).Call(context.Background(), "getGroupChatHistory", json.RawMessage(`{"groupId":"1"}`))
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if json.Unmarshal(data, &out) != nil || out["foo"] != float64(1) || len(out["groupMsgs"].([]any)) != 0 {
			t.Fatalf("got %s", data)
		}
	})
}

func TestGroupMessageWrappingAndNormalisation(t *testing.T) {
	respond := func(name, params string, resp any) string {
		t.Helper()
		f, sess := newFakeZalo(t)
		sess.LoginInfo.ZpwServiceMapV3.All["group_cloud_message"] = []string{f.srv.URL}
		f.handle = func(string, map[string]any) (any, int) { return resp, 0 }
		data, err := NewAPI(sess, nil).Call(context.Background(), name, json.RawMessage(params))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	same := func(got, want string) {
		t.Helper()
		var g, w any
		if err := json.Unmarshal([]byte(got), &g); err != nil {
			t.Fatalf("%v: %s", err, got)
		}
		_ = json.Unmarshal([]byte(want), &w)
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("got  %s\nwant %s", got, want)
		}
	}
	m := map[string]any{"msgId": "1", "uidFrom": "0", "idTo": "99", "quote": map[string]any{"ownerId": 42}}
	const wrapped = `{"type":1,"threadId":"99","isSelf":true,"data":{"msgId":"1","uidFrom":"1000","idTo":"99","quote":{"ownerId":"42"}}}`

	same(respond("getGroupCloudMessageJump", `{"groupId":"99","globalMsgId":"1"}`, map[string]any{"groupMsgs": []any{m}, "more": 1}),
		`{"more":1,"groupMsgs":[`+wrapped+`]}`)
	same(respond("getGroupCloudMessageJump", `{"groupId":"99","globalMsgId":"1"}`, nil), `{"groupMsgs":[]}`)
	// data delivered as a JSON string is parsed first.
	same(respond("getGroupCloudMessagePath", `{"groupId":"99"}`, `{"groupMsgs":[],"x":"y"}`), `{"x":"y","groupMsgs":[]}`)

	same(respond("getGroupHistoryLegacy", `{"groupId":"99"}`, []any{m}), `{"groupMsgs":[`+wrapped+`]}`)
	same(respond("getGroupHistoryLegacy", `{"groupId":"99"}`, map[string]any{"msgs": []any{m}}),
		`{"msgs":[{"msgId":"1","uidFrom":"0","idTo":"99","quote":{"ownerId":42}}],"groupMsgs":[`+wrapped+`]}`)
	same(respond("getGroupHistoryLegacy", `{"groupId":"99"}`, map[string]any{"a": 1}), `{"a":1}`)
	same(respond("getGroupHistoryLegacy", `{"groupId":"99"}`, "garbage"), `{}`)
	same(respond("getGroupHistoryLegacy", `{"groupId":"99"}`, nil), `{"groupMsgs":[]}`)

	const st = `{"groupId":"99"}`
	same(respond("getGroupMessageStatus", st, map[string]any{"statusInfos": []any{1}}), `{"statusInfos":[1]}`)
	same(respond("getGroupMessageStatus", st, map[string]any{"data": map[string]any{"statusInfos": []any{2}}}), `{"statusInfos":[2]}`)
	same(respond("getGroupMessageStatus", st, `{"data":{"statusInfos":[3]}}`), `{"statusInfos":[3]}`)
	same(respond("getGroupMessageStatus", st, []any{4}), `{"statusInfos":[4]}`)
	same(respond("getGroupMessageStatus", st, nil), `{"statusInfos":[]}`)

	same(respond("getGroupInviteBoxInfo", st, map[string]any{"groupInfo": map[string]any{
		"groupId": json.Number("1234567890123456789"),
		"topic":   map[string]any{"params": `{"a":1,"extra":"{\"b\":2}"}`},
	}}), `{"groupInfo":{"groupId":1234567890123456789,"topic":{"params":{"a":1,"extra":{"b":2}}}}}`)
	if got := respond("getGroupInviteBoxInfo", st, map[string]any{"groupInfo": map[string]any{
		"groupId": json.Number("1234567890123456789"),
		"topic":   map[string]any{"params": `{"a":1}`},
	}}); !strings.Contains(got, "1234567890123456789") {
		t.Fatalf("64-bit id lost: %s", got)
	}
	same(respond("getGroupInviteBoxInfo", st, map[string]any{"x": 1}), `{"x":1}`)
}

func TestGroupGetGroupMembersFull(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, p map[string]any) (any, int) {
		switch path {
		case "/api/group/getgi/v2":
			if p["grid"] != "99" {
				t.Errorf("grid = %v", p["grid"])
			}
			return map[string]any{"name": "G", "totalMember": 2, "creatorId": "1", "adminIds": []string{"2"}, "memberIds": []string{"1", "2"}}, 0
		case "/api/social/group/members":
			return map[string]any{"profiles": map[string]any{
				"1": map[string]any{"id": "1", "displayName": "One"},
				"2": map[string]any{"id": "2", "displayName": "Two"},
			}}, 0
		}
		t.Errorf("unexpected path %s", path)
		return nil, 0
	}
	data, err := NewAPI(sess, nil).Call(context.Background(), "getGroupMembersFull", json.RawMessage(`{"groupId":"99"}`))
	if err != nil {
		t.Fatal(err)
	}
	var d GroupDetail
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	if d.GroupID != "99" || d.Name != "G" || len(d.Members) != 2 || !d.Members[0].IsCreator || !d.Members[1].IsAdmin ||
		d.Members[1].DisplayName != "Two" {
		t.Fatalf("unexpected detail: %s", data)
	}
}

// TestGroupAPIsComplete checks that every API of zca-js dist/apis/group (46)
// plus the two fork extras is registered under the "group" domain.
func TestGroupAPIsComplete(t *testing.T) {
	want := []string{
		"addGroupBlockedMember", "addGroupDeputy", "addUserToGroup", "analyseGroup", "changeGroupAvatar",
		"changeGroupName", "changeGroupOwner", "checkQuotaCommunityMember", "createGroup", "deleteGroupInviteBox",
		"disableGroupLink", "disperseGroup", "enableGroupLink", "getAllGroups", "getE2eeGroupList",
		"getExtraGroupInfo", "getGroupBlockedMember", "getGroupChatHistory", "getGroupCloudMessageJump",
		"getGroupCloudMessagePath", "getGroupHistoryLegacy", "getGroupInfo", "getGroupInfoV2",
		"getGroupInviteBoxInfo", "getGroupInviteBoxList", "getGroupLinkDetail", "getGroupLinkInfo",
		"getGroupListV3", "getGroupMembersInfo", "getGroupMessageStatus", "getMultiGroupCloudMessages",
		"getPendingGroupMembers", "getQuotaCommunity", "getRelatedFriendGroup", "inviteUserToGroups",
		"joinGroupInviteBox", "joinGroupLink", "leaveGroup", "removeGroupBlockedMember", "removeGroupDeputy",
		"removeGroupTopic", "removeUserFromGroup", "removeUserFromGroups", "reviewPendingMemberRequest",
		"updateGroupSettings", "upgradeGroupToCommunity",
		// fork / Ant CRM extras
		"getGroupMembersFull", "getGroupInfoLegacy",
	}
	if len(want) != 48 {
		t.Fatalf("expected list has %d names, want 48", len(want))
	}
	got := map[string]bool{}
	for _, n := range APIDomains()["group"] {
		got[n] = true
	}
	for _, n := range want {
		if !got[n] {
			t.Errorf("API %q is not registered in domain group", n)
		}
		delete(got, n)
	}
	for n := range got {
		t.Errorf("unexpected API %q registered in domain group", n)
	}
}
