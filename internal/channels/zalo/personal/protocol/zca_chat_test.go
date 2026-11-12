package protocol

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// chatJSON decodes a stringified-JSON payload field.
func chatJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("expected a JSON string, got %T (%v)", v, v)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("invalid JSON string %q: %v", s, err)
	}
	return out
}

func chatCallJSON(t *testing.T, name, params string) fakeCall {
	t.Helper()
	return callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, name, json.RawMessage(params))
	})
}

func TestChatAPIs_WireFormat(t *testing.T) {
	tests := []struct {
		name   string // zca-js API name
		params string // JSON params, as a dynamic caller would pass them
		method string
		path   string
		want   map[string]any // exact-match payload fields
		absent []string
		check  func(t *testing.T, c fakeCall)
	}{
		{name: "addReaction", params: `{"icon":"/-heart","dest":{"data":{"msgId":"111","cliMsgId":"222"},"threadId":"2000","type":0}}`,
			method: "POST", path: "/api/message/reaction", want: map[string]any{"toid": "2000"}, absent: []string{"grid", "imei"},
			check: func(t *testing.T, c fakeCall) {
				item := c.Params["react_list"].([]any)[0].(map[string]any)
				m := chatJSON(t, item["message"])
				if m["rType"] != float64(5) || m["source"] != float64(6) || m["rIcon"] != "/-heart" {
					t.Errorf("reaction message = %v", m)
				}
				r := m["rMsg"].([]any)[0].(map[string]any)
				if r["gMsgID"] != float64(111) || r["cMsgID"] != float64(222) || r["msgType"] != float64(1) {
					t.Errorf("rMsg = %v", r)
				}
			}},
		{name: "addReaction", params: `{"icon":{"rType":75,"source":6,"icon":"x"},"dest":{"data":{"msgId":"1","cliMsgId":"2"},"threadId":"g1","type":1}}`,
			method: "POST", path: "/api/group/reaction", want: map[string]any{"grid": "g1", "imei": "imei-test"}, absent: []string{"toid"},
			check: func(t *testing.T, c fakeCall) {
				m := chatJSON(t, c.Params["react_list"].([]any)[0].(map[string]any)["message"])
				if m["rType"] != float64(75) || m["rIcon"] != "x" {
					t.Errorf("custom reaction = %v", m)
				}
			}},
		{name: "addUnreadMark", params: `{"threadId":"2000"}`, method: "POST", path: "/api/conv/addUnreadMark",
			check: func(t *testing.T, c fakeCall) {
				p := chatJSON(t, c.Params["param"])
				u := p["convsUser"].([]any)
				if len(u) != 1 || len(p["convsGroup"].([]any)) != 0 || p["imei"] != "imei-test" {
					t.Fatalf("param = %v", p)
				}
				e := u[0].(map[string]any)
				if e["id"] != "2000" || e["fromUid"] != "0" || e["cliMsgId"] == "" {
					t.Errorf("entry = %v", e)
				}
				if _, ok := e["ts"].(float64); !ok {
					t.Errorf("ts must be a number: %v", e["ts"])
				}
			}},
		{name: "removeUnreadMark", params: `{"threadId":"3000","type":1}`, method: "POST", path: "/api/conv/removeUnreadMark",
			check: func(t *testing.T, c fakeCall) {
				p := chatJSON(t, c.Params["param"])
				if !reflect.DeepEqual(p["convsGroup"], []any{"3000"}) || len(p["convsUser"].([]any)) != 0 ||
					len(p["convsUserData"].([]any)) != 0 || p["convsGroupData"].([]any)[0].(map[string]any)["id"] != "3000" {
					t.Errorf("param = %v", p)
				}
			}},
		{name: "getUnreadMark", params: `{}`, method: "GET", path: "/api/conv/getUnreadMark"},
		{name: "deleteChat", params: `{"lastMessage":{"ownerId":"1","cliMsgId":"2","globalMsgId":"3"},"threadId":"2000"}`,
			method: "POST", path: "/api/message/deleteconver",
			want: map[string]any{"toid": "2000", "onlyMe": float64(1), "imei": "imei-test"},
			check: func(t *testing.T, c fakeCall) {
				if !reflect.DeepEqual(c.Params["conver"], map[string]any{"ownerId": "1", "cliMsgId": "2", "globalMsgId": "3"}) {
					t.Errorf("conver = %v", c.Params["conver"])
				}
				if _, ok := c.Params["cliMsgId"].(string); !ok || c.Query.Get("nretry") != "0" {
					t.Errorf("cliMsgId/nretry wrong: %v %v", c.Params["cliMsgId"], c.Query)
				}
			}},
		{name: "deleteChat", params: `{"lastMessage":{},"threadId":"5","type":1}`, method: "POST", path: "/api/group/deleteconver",
			want: map[string]any{"grid": "5"}, absent: []string{"toid"}},
		{name: "deleteMessage", params: `{"dest":{"threadId":"2000","type":0,"data":{"cliMsgId":"c","msgId":"m","uidFrom":"2000"}},"onlyMe":true}`,
			method: "POST", path: "/api/message/delete", want: map[string]any{"toid": "2000", "onlyMe": float64(1), "imei": "imei-test"},
			check: func(t *testing.T, c fakeCall) {
				want := map[string]any{"cliMsgId": "c", "globalMsgId": "m", "ownerId": "2000", "destId": "2000"}
				if !reflect.DeepEqual(c.Params["msgs"], []any{want}) {
					t.Errorf("msgs = %v", c.Params["msgs"])
				}
			}},
		{name: "deleteMessage", params: `{"dest":{"threadId":"9","type":1,"data":{"cliMsgId":"c","msgId":"m","uidFrom":"77"}}}`,
			method: "POST", path: "/api/group/deletemsg", want: map[string]any{"grid": "9", "onlyMe": float64(0)}, absent: []string{"imei", "toid"}},
		{name: "fetchImportantMessages", params: `{}`, method: "GET", path: "/api/message/fetchImportant",
			want: map[string]any{"limit": float64(50), "uid": "1000", "lastId": "-1"}, absent: []string{"newestId"}},
		{name: "fetchImportantMessages", params: `{"limit":5,"newestId":"8","lastId":"3"}`, method: "GET", path: "/api/message/fetchImportant",
			want: map[string]any{"limit": float64(5), "newestId": "8"}, absent: []string{"lastId"}},
		{name: "forwardMessage", params: `{"payload":{"message":"hi","ttl":60,"reference":{"id":"55","ts":1700,"logSrcType":1,"fwLvl":2}},"threadIds":["a","b"]}`,
			method: "POST", path: "/api/message/mforward",
			want: map[string]any{"imei": "imei-test", "ttl": float64(60), "msgType": "1", "totalIds": float64(2)}, absent: []string{"grids"},
			check: func(t *testing.T, c fakeCall) {
				ids := c.Params["toIds"].([]any)
				first := ids[0].(map[string]any)
				if len(ids) != 2 || first["toUid"] != "a" || first["ttl"] != float64(60) || first["clientId"] == "" {
					t.Errorf("toIds = %v", ids)
				}
				info := chatJSON(t, c.Params["msgInfo"])
				ref := chatJSON(t, info["reference"])
				if info["message"] != "hi" || ref["type"] != float64(3) || ref["data"] != `{"id":"55","ts":1700,"logSrcType":1,"fwLvl":2}` {
					t.Errorf("msgInfo = %v", info)
				}
				fw := chatJSON(t, c.Params["decorLog"])["fw"].(map[string]any)
				want := map[string]any{"st": float64(1), "ts": float64(1700), "id": "55"}
				if !reflect.DeepEqual(fw["pmsg"], want) || !reflect.DeepEqual(fw["rmsg"], want) || fw["fwLvl"] != float64(2) {
					t.Errorf("decorLog.fw = %v", fw)
				}
			}},
		{name: "forwardMessage", params: `{"payload":{"message":"hi"},"threadIds":["g"],"type":1}`, method: "POST", path: "/api/group/mforward",
			want: map[string]any{"decorLog": "null", "msgInfo": `{"message":"hi"}`, "ttl": float64(0)}, absent: []string{"imei", "toIds"},
			check: func(t *testing.T, c fakeCall) {
				if c.Params["grids"].([]any)[0].(map[string]any)["grid"] != "g" {
					t.Errorf("grids = %v", c.Params["grids"])
				}
			}},
		{name: "getArchivedChatList", params: `{}`, method: "GET", path: "/api/archivedchat/list",
			want: map[string]any{"version": float64(1), "imei": "imei-test"}},
		{name: "getAutoDeleteChat", params: ``, method: "GET", path: "/api/conv/autodelete/getConvers"},
		{name: "getBlockSharingConversations", params: ``, method: "GET", path: "/api/conv/blocksharing/getConvers"},
		{name: "getConvOfflineMessages", params: `{"queueInfo":{"a":1}}`, method: "GET", path: "/api/conv/cm/grOfl",
			want: map[string]any{"lastActId": "0", "lastMsgId": "0", "queueInfo": map[string]any{"a": float64(1)}}},
		{name: "getDirectMessageStatus", params: `{"data":["11",{"tId":"22","x":1}]}`, method: "POST", path: "/api/message/getStatusMsg",
			check: func(t *testing.T, c fakeCall) {
				d := chatJSON(t, c.Params["param"])["data"].([]any)
				if !reflect.DeepEqual(d[0], map[string]any{"tId": "11"}) || d[1].(map[string]any)["tId"] != "22" {
					t.Errorf("data = %v", d)
				}
			}},
		{name: "getHiddenConversations", params: ``, method: "GET", path: "/api/hiddenconvers/get-all", want: map[string]any{"imei": "imei-test"}},
		{name: "getLastSeen", params: `{}`, method: "GET", path: "/api/preloadconvers/get-last-seen",
			want: map[string]any{"param": `{"group":[],"oneone":["1000"]}`}},
		{name: "getLastSeen", params: `{"groupIds":["g77","88"]}`, method: "GET", path: "/api/preloadconvers/get-last-seen",
			want: map[string]any{"param": `{"group":["77","88"],"oneone":[]}`}},
		{name: "getLastSeenReaction", params: `{"groupIds":["g1"],"userIds":["2"]}`, method: "GET", path: "/api/react/gLastSn",
			want: map[string]any{"group": []any{"1"}, "oneone": []any{"2"}}},
		{name: "getLastSeenReaction", params: `{}`, method: "GET", path: "/api/react/gLastSn",
			want: map[string]any{"group": []any{}, "oneone": []any{}}},
		{name: "getMute", params: ``, method: "GET", path: "/api/social/profile/getmute", want: map[string]any{"imei": "imei-test"}},
		{name: "getPinConversations", params: ``, method: "GET", path: "/api/pinconvers/list", want: map[string]any{"imei": "imei-test"}},
		{name: "getRecentSearchList", params: `{"version":4}`, method: "GET", path: "/api/recentsearch/list",
			want: map[string]any{"version": float64(4), "imei": "imei-test"}},
		{name: "getSuggestedConversations", params: `{}`, method: "GET", path: "/api/suggestconvers/list", want: map[string]any{"language": "vi"}},
		{name: "getSuggestedConversations", params: `{"language":"en"}`, method: "GET", path: "/api/suggestconvers/list", want: map[string]any{"language": "en"}},
		{name: "getTranslateSetting", params: ``, method: "GET", path: "/api/aifeatures/translate/v1/setting",
			check: func(t *testing.T, c fakeCall) {
				if c.Params != nil || c.Query.Has("params") {
					t.Errorf("getTranslateSetting must send no params: %v", c.Params)
				}
			}},
		{name: "markSubTabSeen", params: `{"seens":[{"tab":1,"ts":5}]}`, method: "POST", path: "/api/subtab/seen",
			want: map[string]any{"msgInfos": `{"seens":[{"tab":1,"ts":5}]}`, "imei": "imei-test"}},
		{name: "parseLink", params: `{"link":"https://x.y"}`, method: "GET", path: "/api/message/parselink",
			want: map[string]any{"link": "https://x.y", "version": float64(1), "imei": "imei-test"}},
		{name: "preloadConversations", params: `{}`, method: "GET", path: "/api/preloadconvers/get-last-msgs",
			want: map[string]any{"threadIdLocalMsgId": "{}", "imei": "imei-test"}},
		{name: "preloadConversations", params: `{"threadIdLocalMsgId":{"g1": "5"}}`, method: "GET", path: "/api/preloadconvers/get-last-msgs",
			want: map[string]any{"threadIdLocalMsgId": `{"g1":"5"}`}},
		{name: "renewMessageLink", params: `{"toId":"g99","msgType":"chat.photo","msgInfo":{"a":1},"clientId":7,"isGroup":true}`,
			method: "POST", path: "/api/message/renewlink",
			want: map[string]any{"toId": "99", "msgType": "chat.photo", "msgInfo": `{"a":1}`, "clientId": float64(7), "imei": "imei-test", "isGroup": float64(1)}},
		{name: "resetHiddenConversPin", params: ``, method: "GET", path: "/api/hiddenconvers/reset"},
		{name: "sendBankCard", params: `{"payload":{"binBank":970422,"numAccBank":"0123","nameAccBank":"nguyen a"},"threadId":"2000"}`,
			method: "POST", path: "/api/transfer/card",
			want: map[string]any{"binBank": float64(970422), "numAccBank": "0123", "nameAccBank": "NGUYEN A", "destUid": "2000", "destType": float64(0)},
			check: func(t *testing.T, c fakeCall) {
				_, isStr := c.Params["cliMsgId"].(string)
				_, isNum := c.Params["tsMsg"].(float64)
				if !isStr || !isNum {
					t.Errorf("cliMsgId must be a string and tsMsg a number: %v", c.Params)
				}
			}},
		{name: "sendBankCard", params: `{"payload":{"binBank":1,"numAccBank":"1"},"threadId":"g","type":1}`, method: "POST", path: "/api/transfer/card",
			want: map[string]any{"nameAccBank": "---", "destType": float64(1)}},
		{name: "sendCard", params: `{"options":{"userId":"777","phoneNumber":"0900","ttl":5},"threadId":"2000"}`, method: "POST", path: "/api/message/forward",
			want:   map[string]any{"ttl": float64(5), "msgType": float64(6), "toId": "2000", "imei": "imei-test", "msgInfo": `{"contactUid":"777","phone":"0900"}`},
			absent: []string{"grid", "visibility"}},
		{name: "sendCard", params: `{"options":{"userId":"777"},"threadId":"g","type":1}`, method: "POST", path: "/api/group/forward",
			want: map[string]any{"grid": "g", "visibility": float64(0), "ttl": float64(0)}, absent: []string{"toId", "imei"}},
		{name: "sendDeliveredEvent", params: `{"isSeen":true,"messages":{"msgId":"1","cliMsgId":"2","uidFrom":"2000","idTo":"1000","msgType":"webchat","ts":"5"}}`,
			method: "POST", path: "/api/message/deliveredv2", absent: []string{"imei"},
			check: func(t *testing.T, c fakeCall) {
				info := chatJSON(t, c.Params["msgInfos"])
				d := info["data"].([]any)[0].(map[string]any)
				if info["seen"] != float64(1) || d["gmi"] != "1" || d["cmi"] != "2" || d["di"] != "0" || d["si"] != "2000" {
					t.Errorf("msgInfos = %v", info)
				}
			}},
		{name: "sendSeenEvent", params: `{"messages":[{"msgId":"1","cliMsgId":"2","uidFrom":"77","idTo":"g5","msgType":"webchat","ts":"5"}],"type":1}`,
			method: "POST", path: "/api/group/seenv2", want: map[string]any{"imei": "imei-test"},
			check: func(t *testing.T, c fakeCall) {
				info := chatJSON(t, c.Params["msgInfos"])
				if info["grid"] != "g5" || len(info["data"].([]any)) != 1 || c.Query.Get("nretry") != "0" {
					t.Errorf("msgInfos = %v", info)
				}
			}},
		{name: "sendReport", params: `{"options":{"reason":0,"content":"spam"},"threadId":"2000"}`, method: "POST", path: "/api/report/abuse-v2",
			want: map[string]any{"idTo": "2000", "objId": "person.profile", "reason": "0", "content": "spam"}},
		{name: "sendReport", params: `{"options":{"reason":2,"content":"ignored"},"threadId":"2000"}`, method: "POST", path: "/api/report/abuse-v2",
			want: map[string]any{"reason": "2"}, absent: []string{"content"}},
		{name: "sendReport", params: `{"options":{"reason":3},"threadId":"g","type":1}`, method: "POST", path: "/api/social/profile/reportabuse",
			want: map[string]any{"uidTo": "g", "type": float64(14), "reason": float64(3), "content": "", "imei": "imei-test"}},
		{name: "sendSticker", params: `{"sticker":{"id":10,"cateId":0,"type":7},"threadId":"2000"}`, method: "POST", path: "/api/message/sticker",
			want:   map[string]any{"stickerId": float64(10), "cateId": float64(0), "type": float64(7), "imei": "imei-test", "zsource": float64(101), "toid": "2000"},
			absent: []string{"grid"}},
		{name: "sendSticker", params: `{"sticker":{"id":10,"cateId":3,"type":7},"threadId":"g","type":1}`, method: "POST", path: "/api/group/sticker",
			want: map[string]any{"grid": "g"}, absent: []string{"toid"}},
		{name: "sendTypingEvent", params: `{"threadId":"2000"}`, method: "POST", path: "/api/message/typing",
			want: map[string]any{"toid": "2000", "destType": float64(3), "imei": "imei-test"}},
		{name: "sendTypingEvent", params: `{"threadId":"2000","destType":5}`, method: "POST", path: "/api/message/typing",
			want: map[string]any{"toid": "2000", "destType": float64(5), "imei": "imei-test"}},
		{name: "sendTypingEvent", params: `{"threadId":"g","type":1}`, method: "POST", path: "/api/group/typing",
			want: map[string]any{"grid": "g", "imei": "imei-test"}, absent: []string{"destType", "toid"}},
		{name: "setHiddenConversations", params: `{"hidden":true,"threadId":"2000"}`, method: "POST", path: "/api/hiddenconvers/add-remove",
			want: map[string]any{"add_threads": `[{"is_group":0,"thread_id":"2000"}]`, "del_threads": "[]", "imei": "imei-test"}},
		{name: "setHiddenConversations", params: `{"hidden":false,"threadId":["a","b"],"type":1}`, method: "POST", path: "/api/hiddenconvers/add-remove",
			want: map[string]any{"del_threads": `[{"is_group":1,"thread_id":"a"},{"is_group":1,"thread_id":"b"}]`, "add_threads": "[]"}},
		{name: "setMute", params: `{"threadID":"2000"}`, method: "POST", path: "/api/social/profile/setmute",
			want: map[string]any{"toid": "2000", "duration": float64(-1), "action": float64(1), "muteType": float64(1), "imei": "imei-test"},
			check: func(t *testing.T, c fakeCall) {
				if ts, _ := c.Params["startTime"].(float64); ts < 1e9 || ts > 1e11 {
					t.Errorf("startTime must be in seconds: %v", c.Params["startTime"])
				}
			}},
		{name: "setMute", params: `{"params":{"duration":3600},"threadId":"g","type":1}`, method: "POST", path: "/api/social/profile/setmute",
			want: map[string]any{"toid": "g", "duration": float64(3600), "muteType": float64(2)}},
		{name: "setMute", params: `{"params":{"duration":3600,"action":3},"threadID":"1"}`, method: "POST", path: "/api/social/profile/setmute",
			want: map[string]any{"duration": float64(-1), "action": float64(3)}},
		{name: "setMute", params: `{"params":{"duration":"until8AM"},"threadID":"1"}`, method: "POST", path: "/api/social/profile/setmute",
			check: func(t *testing.T, c fakeCall) {
				if d, _ := c.Params["duration"].(float64); d <= 0 || d > 24*3600 {
					t.Errorf("until8AM duration = %v", c.Params["duration"])
				}
			}},
		{name: "setPinnedConversations", params: `{"pinned":true,"threadId":"2000"}`, method: "POST", path: "/api/pinconvers/updatev2",
			want: map[string]any{"actionType": float64(1), "conversations": []any{"u2000"}}},
		{name: "setPinnedConversations", params: `{"pinned":false,"threadId":["1","2"],"type":1}`, method: "POST", path: "/api/pinconvers/updatev2",
			want: map[string]any{"actionType": float64(2), "conversations": []any{"g1", "g2"}}},
		{name: "translateMessage", params: `{"msgId":"9","threadId":"2000","srcLang":"vi","desLang":"en","text":"xin chao"}`,
			method: "POST", path: "/api/aifeatures/translate/v1/manual",
			want: map[string]any{"msgId": "9", "threadId": "2000", "type": float64(0), "srcLang": "vi", "desLang": "en",
				"msg": map[string]any{"text": "xin chao", "metadata": map[string]any{"immutableItems": []any{}}}},
			check: func(t *testing.T, c fakeCall) {
				if id, _ := c.Params["reqId"].(string); !strings.HasPrefix(id, "pcw_") {
					t.Errorf("reqId = %v", c.Params["reqId"])
				}
			}},
		{name: "translateMessageAuto", params: `{"reqId":"r1","threadId":"g","type":1,"srcLang":"vi","desLang":"en","msgs":[{"text":"a","metadata":{"cmi":"1","gmi":"2"}}]}`,
			method: "POST", path: "/api/aifeatures/translate/v1/auto",
			want: map[string]any{"reqId": "r1", "type": float64(1),
				"msgs": []any{map[string]any{"text": "a", "metadata": map[string]any{"cmi": "1", "gmi": "2", "immutableItems": []any{}}}}}},
		{name: "translateMessageSuggest", params: `{"threadId":"2000","srcLang":"vi","desLang":"en","text":"a","immutableItems":[1]}`,
			method: "POST", path: "/api/aifeatures/translate/v1/suggest",
			want: map[string]any{"msg": map[string]any{"text": "a", "metadata": map[string]any{"immutableItems": []any{float64(1)}}}}, absent: []string{"msgId"}},
		{name: "undo", params: `{"payload":{"msgId":"11","cliMsgId":"22"},"threadId":"2000"}`, method: "POST", path: "/api/message/undo",
			want: map[string]any{"msgId": "11", "cliMsgIdUndo": "22", "toid": "2000"}, absent: []string{"grid"}},
		{name: "undo", params: `{"payload":{"msgId":"11","cliMsgId":"22"},"threadId":"g","type":1}`, method: "POST", path: "/api/group/undomsg",
			want: map[string]any{"grid": "g", "visibility": float64(0), "imei": "imei-test"}},
		{name: "undoMultiMessage", params: `{"msgs":[{"cliMsgId":"c1","globalMsgId":900},{"cliMsgId":5,"cliMsgIdUndo":"u2","globalMsgId":"901"}],"threadId":"2000"}`,
			method: "POST", path: "/api/message/multi_undo", want: map[string]any{"toid": "2000"},
			check: func(t *testing.T, c fakeCall) {
				msgs := c.Params["msgs"].([]any)
				m0, m1 := msgs[0].(map[string]any), msgs[1].(map[string]any)
				if _, num := m0["cliMsgId"].(float64); !num || m0["cliMsgIdUndo"] != "c1" || m0["globalMsgId"] != "900" {
					t.Errorf("msgs[0] = %v", m0)
				}
				if m1["cliMsgId"] != float64(5) || m1["cliMsgIdUndo"] != "u2" || m1["globalMsgId"] != "901" {
					t.Errorf("msgs[1] = %v", m1)
				}
			}},
		{name: "undoMultiMessage", params: `{"msgs":[{"cliMsgId":"c1","globalMsgId":"1"}],"threadId":"g123"}`, method: "POST", path: "/api/group/multi_undomsg",
			want: map[string]any{"grid": "123"}, absent: []string{"toid"}},
		{name: "updateArchivedChatList", params: `{"isArchived":true,"conversations":{"id":"1","type":0}}`, method: "POST", path: "/api/archivedchat/update",
			want: map[string]any{"actionType": float64(0), "ids": []any{map[string]any{"id": "1", "type": float64(0)}}, "imei": "imei-test"}},
		{name: "updateArchivedChatList", params: `{"isArchived":false,"conversations":[{"id":"1","type":1}]}`, method: "POST", path: "/api/archivedchat/update",
			want: map[string]any{"actionType": float64(1), "ids": []any{map[string]any{"id": "1", "type": float64(1)}}}},
		{name: "updateAutoDeleteChat", params: `{"ttl":86400000,"threadId":"g","type":1}`, method: "POST", path: "/api/conv/autodelete/updateConvers",
			want: map[string]any{"threadId": "g", "isGroup": float64(1), "ttl": float64(86400000), "clientLang": "vi"}},
		{name: "updateBlockSharingConversation", params: `{"threadId":"5","isGroup":true,"isEnabled":true}`, method: "POST", path: "/api/conv/blocksharing/updateConvers",
			want: map[string]any{"threadId": "5", "isGroup": float64(1), "isEnabled": true, "clientLang": "vi"}},
		{name: "updateHiddenConversPin", params: `{"pin":"1234"}`, method: "GET", path: "/api/hiddenconvers/update-pin",
			want: map[string]any{"new_pin": "81dc9bdb52d04dc20036dbd8313ed055", "imei": "imei-test"}},
		{name: "updatePinConversations", params: `{"conversations":["u1"],"version":3}`, method: "POST", path: "/api/pinconvers/update",
			want: map[string]any{"version": float64(3), "conversations": []any{"u1"}}, absent: []string{"actionType"}},
		{name: "updatePinConversations", params: `{"actionType":1,"conversations":["g1"],"tab":2}`, method: "POST", path: "/api/pinconvers/updatev2",
			want: map[string]any{"actionType": float64(1), "conversations": []any{"g1"}, "tab": float64(2)}, absent: []string{"version"}},
		{name: "updateRecentSearch", params: `{"version":9,"listRecent":[{"id":"1"}]}`, method: "POST", path: "/api/recentsearch/update",
			want: map[string]any{"version": float64(9), "list_recent": []any{map[string]any{"id": "1"}}, "list_keyword": []any{}, "imei": "imei-test"}},
		{name: "updateRecentSearch", params: `{}`, method: "POST", path: "/api/recentsearch/update",
			want: map[string]any{"version": float64(0), "list_recent": []any{}}},
		{name: "updateTranslateSetting", params: `{"info":[{"threadId":"1","enable":true}],"version":2}`, method: "POST", path: "/api/aifeatures/translate/v1/setting",
			want: map[string]any{"info": []any{map[string]any{"threadId": "1", "enable": true}}, "version": float64(2)}},
		// sendMessage: plain text paths (delegated to SendText).
		{name: "sendMessage", params: `{"message":"hello","threadId":"2000"}`, method: "POST", path: "/api/message/sms",
			want: map[string]any{"message": "hello", "toid": "2000", "imei": "imei-test", "ttl": float64(0)}, absent: []string{"textProperties", "metaData"}},
		{name: "sendMessage", params: `{"message":{"msg":"@all hi","mentions":[{"pos":0,"uid":"-1","len":4}]},"threadId":"g","type":1}`,
			method: "POST", path: "/api/group/mention",
			want: map[string]any{"grid": "g", "visibility": float64(0), "mentionInfo": `[{"pos":0,"uid":"-1","len":4,"type":1}]`}},
		{name: "sendMessage", params: `{"message":{"msg":"re","quote":{"msgId":"1","cliMsgId":"2","uidFrom":"2000","idTo":"1000","msgType":"webchat","ts":"5","content":"orig"}},"threadId":"2000"}`,
			method: "POST", path: "/api/message/quote",
			want: map[string]any{"qmsgOwner": "2000", "qmsgId": "1", "qmsgCliId": "2", "qmsg": "orig", "qmsgType": float64(1)}},
		// sendMessage: styles / urgency / ttl are built by the port itself.
		{name: "sendMessage", params: `{"message":{"msg":"bold","styles":[{"start":0,"len":4,"st":"b"},{"start":0,"len":4,"st":"ind_$","indentSize":2},{"start":0,"len":1,"st":"ind_$"}],"urgency":2,"ttl":60000},"threadId":"2000"}`,
			method: "POST", path: "/api/message/sms",
			want: map[string]any{"message": "bold", "toid": "2000", "imei": "imei-test", "ttl": float64(60000), "metaData": map[string]any{"urgency": float64(2)}},
			check: func(t *testing.T, c fakeCall) {
				tp := chatJSON(t, c.Params["textProperties"])
				want := []any{
					map[string]any{"start": float64(0), "len": float64(4), "st": "b"},
					map[string]any{"start": float64(0), "len": float64(4), "st": "ind_20"},
					map[string]any{"start": float64(0), "len": float64(1), "st": "ind_10"},
				}
				if !reflect.DeepEqual(tp["styles"], want) || tp["ver"] != float64(0) || c.Query.Get("nretry") != "0" {
					t.Errorf("textProperties = %v", tp)
				}
			}},
		{name: "sendMessage", params: `{"message":{"msg":"hi @a","urgency":1,"mentions":[{"pos":3,"uid":"55","len":2}]},"threadId":"g","type":1}`,
			method: "POST", path: "/api/group/mention",
			want:   map[string]any{"grid": "g", "visibility": float64(0), "mentionInfo": `[{"pos":3,"uid":"55","len":2,"type":0}]`, "metaData": map[string]any{"urgency": float64(1)}},
			absent: []string{"imei", "toid", "textProperties"}},
		{name: "sendMessage", params: `{"message":{"msg":"x","ttl":5},"threadId":"g","type":1}`, method: "POST", path: "/api/group/sendmsg",
			want: map[string]any{"ttl": float64(5)}, absent: []string{"mentionInfo", "metaData"}},
		{name: "sendMessage", params: `{"message":{"msg":"re","ttl":9,"quote":{"msgId":"1","cliMsgId":"2","uidFrom":"7","idTo":"g","msgType":"webchat","ts":"5","content":"orig"}},"threadId":"g","type":1}`,
			method: "POST", path: "/api/group/quote", want: map[string]any{"qmsgId": "1", "qmsg": "orig", "ttl": float64(9), "grid": "g"}},
	}
	for _, tc := range tests {
		t.Run(tc.name+" "+tc.path, func(t *testing.T) {
			c := chatCallJSON(t, tc.name, tc.params)
			if c.Method != tc.method || c.Path != tc.path {
				t.Fatalf("%s went to %s %s, want %s %s", tc.name, c.Method, c.Path, tc.method, tc.path)
			}
			for k, want := range tc.want {
				if got := c.Params[k]; !reflect.DeepEqual(got, want) {
					t.Errorf("params[%q] = %#v, want %#v (all: %s)", k, got, want, paramsJSON(t, c))
				}
			}
			for _, k := range tc.absent {
				if _, has := c.Params[k]; has {
					t.Errorf("params must not contain %q (all: %s)", k, paramsJSON(t, c))
				}
			}
			if tc.check != nil {
				tc.check(t, c)
			}
		})
	}
}

func TestChatAPIs_Complete(t *testing.T) {
	want := []string{
		"addReaction", "addUnreadMark", "deleteChat", "deleteMessage", "fetchImportantMessages", "forwardMessage",
		"getArchivedChatList", "getAutoDeleteChat", "getBlockSharingConversations", "getConvOfflineMessages",
		"getDirectMessageStatus", "getHiddenConversations", "getLastSeen", "getLastSeenReaction", "getMute",
		"getPinConversations", "getRecentSearchList", "getSuggestedConversations", "getTranslateSetting", "getUnreadMark",
		"markSubTabSeen", "parseLink", "preloadConversations", "removeUnreadMark", "renewMessageLink",
		"resetHiddenConversPin", "sendBankCard", "sendCard", "sendDeliveredEvent", "sendLink", "sendMessage", "sendReport",
		"sendSeenEvent", "sendSticker", "sendTypingEvent", "sendVideo", "sendVoice", "setHiddenConversations", "setMute",
		"setPinnedConversations", "translateMessage", "translateMessageAuto", "translateMessageSuggest", "undo",
		"undoMultiMessage", "updateArchivedChatList", "updateAutoDeleteChat", "updateBlockSharingConversation",
		"updateHiddenConversPin", "updatePinConversations", "updateRecentSearch", "updateTranslateSetting",
	}
	if len(want) != 52 {
		t.Fatalf("expected list has %d names, want 52", len(want))
	}
	if got := APIDomains()["chat"]; !reflect.DeepEqual(got, want) {
		t.Errorf("chat domain APIs =\n%v\nwant\n%v", got, want)
	}
}

func TestChatReactionTable(t *testing.T) {
	if len(chatReactionTypes) != 54 {
		t.Errorf("reaction table has %d icons, want 54", len(chatReactionTypes))
	}
	for icon, want := range map[string]int{":-*": 8, "/-rose": 120, "/-beer": 99, "_()_": 73, ":>": 0} {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			p := AddReactionParams{Icon: json.RawMessage(jsonString(icon))}
			p.Dest.Data.MsgID, p.Dest.Data.CliMsgID, p.Dest.ThreadID = "1", "2", "2000"
			return a.AddReaction(ctx, p)
		})
		m := chatJSON(t, c.Params["react_list"].([]any)[0].(map[string]any)["message"])
		if m["rType"] != float64(want) {
			t.Errorf("icon %q rType = %v, want %d", icon, m["rType"], want)
		}
	}
	// Only the "remove" icon goes out with rType -1. An unknown non-empty icon
	// (a Unicode emoji) must NOT: a negative rType removes a reaction, so it
	// gets the stable custom type Ant CRM uses in production instead.
	for icon, want := range map[string]int{"": -1, "🦞": 1772832} {
		c := chatCallJSON(t, "addReaction", `{"icon":`+jsonString(icon)+`,"dest":{"data":{"msgId":"1","cliMsgId":"2"},"threadId":"2000"}}`)
		m := chatJSON(t, c.Params["react_list"].([]any)[0].(map[string]any)["message"])
		if m["rType"] != float64(want) || m["rIcon"] != icon {
			t.Errorf("icon %q sent as %v, want rType %d", icon, m, want)
		}
	}
}

func TestChatValidation(t *testing.T) {
	_, sess := newFakeZalo(t)
	a := NewAPI(sess, nil)
	ctx := context.Background()
	cases := []struct{ name, params, want string }{
		{"addReaction", `{"icon":"/-heart","dest":{"data":{"msgId":"1","cliMsgId":"2"},"threadId":"1","type":5}}`, "thread type is invalid"},
		{"addReaction", `{"dest":{"data":{"msgId":"1","cliMsgId":"2"},"threadId":"1"}}`, "invalid reaction"},
		{"addReaction", `{"icon":{"rType":1},"dest":{"data":{"msgId":"1","cliMsgId":"2"},"threadId":"1"}}`, "invalid reaction"},
		{"deleteMessage", `{"dest":{"threadId":"g","type":1,"data":{"cliMsgId":"c","msgId":"m","uidFrom":"1000"}}}`, "use undo api"},
		{"deleteMessage", `{"dest":{"threadId":"2000","data":{"cliMsgId":"c","msgId":"m","uidFrom":"2000"}}}`, "private chat"},
		{"forwardMessage", `{"payload":{},"threadIds":["1"]}`, "missing message content"},
		{"forwardMessage", `{"payload":{"message":"x"}}`, "missing thread IDs"},
		{"getDirectMessageStatus", `{}`, "missing data"},
		{"sendSticker", `{"threadId":"1"}`, "missing sticker"},
		{"sendSticker", `{"sticker":{"id":1,"type":1},"threadId":"1"}`, "missing sticker cateId"},
		{"sendSticker", `{"sticker":{"id":1,"cateId":1,"type":1}}`, "missing threadId"},
		{"sendTypingEvent", `{}`, "missing threadId"},
		{"setHiddenConversations", `{"hidden":true,"threadId":[]}`, "threadId is required"},
		{"undoMultiMessage", `{"threadId":"1"}`, "missing messages"},
		{"undoMultiMessage", `{"msgs":[{"cliMsgId":"1","globalMsgId":"2"}]}`, "missing threadId"},
		{"updateHiddenConversPin", `{"pin":"12a4"}`, "4-digit"},
		{"updatePinConversations", `{}`, "missing conversations"},
		{"sendMessage", `{"threadId":"1"}`, "missing message content"},
		{"sendMessage", `{"message":{"msg":""},"threadId":"1"}`, "missing message content"},
		{"sendMessage", `{"message":"x"}`, "missing threadId"},
		{"sendMessage", `{"message":{"msg":"ab","mentions":[{"pos":0,"uid":"1","len":5}]},"threadId":"g","type":1}`, "exceed message length"},
		{"sendMessage", `{"message":{"msg":"x","quote":{"msgId":"1","cliMsgId":"2","msgType":"group.poll","content":"x"}},"threadId":"1"}`, "group.poll"},
		{"sendMessage", `{"message":{"msg":"x","quote":{"msgId":"1","cliMsgId":"2","msgType":"webchat","content":{"a":1}}},"threadId":"1"}`, "webchat"},
		{"sendMessage", `{"message":{"attachments":"/tmp/report.pdf"},"threadId":"1"}`, "needs a connected listener"},
		{"sendSeenEvent", `{"type":0}`, "1-50"},
	}
	for _, tc := range cases {
		_, err := a.Call(ctx, tc.name, json.RawMessage(tc.params))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s: err = %v, want containing %q", tc.name, tc.params, err, tc.want)
		}
	}
}

func TestChatResponseUnwrapping(t *testing.T) {
	f, sess := newFakeZalo(t)
	for _, k := range []string{"conversation", "ai_features"} {
		sess.LoginInfo.ZpwServiceMapV3.All[k] = []string{f.srv.URL}
	}
	a := NewAPI(sess, nil)
	ctx := context.Background()
	f.handle = func(path string, _ map[string]any) (any, int) {
		switch path {
		case "/api/conv/getUnreadMark":
			return map[string]any{"data": `{"convsUser":[]}`, "status": 1}, 0
		case "/api/message/reaction":
			return map[string]any{"msgIds": "[1,2]"}, 0
		case "/api/preloadconvers/get-last-seen":
			return map[string]any{"data": `{"data":{"groups":[1]}}`}, 0
		case "/api/aifeatures/translate/v1/setting":
			return nil, 212
		}
		return map[string]any{}, 0
	}
	check := func(name, params, want string) {
		t.Helper()
		got, err := a.Call(ctx, name, json.RawMessage(params))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var g, w any
		_ = json.Unmarshal(got, &g)
		_ = json.Unmarshal([]byte(want), &w)
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
	check("getUnreadMark", `{}`, `{"data":{"convsUser":[]},"status":1}`)
	check("addReaction", `{"icon":":>","dest":{"data":{"msgId":"1","cliMsgId":"2"},"threadId":"2"}}`, `{"msgIds":[1,2]}`)
	check("getLastSeen", `{}`, `{"groups":[1]}`)
	check("getTranslateSetting", `{}`, `{"info":[],"version":0}`)
}

func TestChatAIFallbackDomain(t *testing.T) {
	_, sess := newFakeZalo(t)
	var gotURL string
	sess.Client = &http.Client{Transport: chatRoundTrip(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.Scheme + "://" + r.URL.Host + r.URL.Path
		return nil, context.Canceled
	})}
	_, _ = NewAPI(sess, nil).TranslateMessage(context.Background(), TranslateMessageParams{Text: "a"})
	if gotURL != "https://tt-ai-features-wpa.chat.zalo.me/api/aifeatures/translate/v1/manual" {
		t.Errorf("fallback URL = %q", gotURL)
	}
}

type chatRoundTrip func(*http.Request) (*http.Response, error)

func (f chatRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestChatSendVideoAndVoice(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		base := getServiceURL(a.sess, "file")
		return a.Call(ctx, "sendVideo", json.RawMessage(`{"options":{"videoUrl":"`+base+`/v.mp4","thumbnailUrl":"https://t/x.jpg","msg":"cap","duration":3000},"threadId":"2000"}`))
	})
	if c.Method != "POST" || c.Path != "/api/message/forward" {
		t.Fatalf("sendVideo went to %s %s", c.Method, c.Path)
	}
	if c.Params["toId"] != "2000" || c.Params["zsource"] != float64(704) || c.Params["msgType"] != float64(5) ||
		c.Params["imei"] != "imei-test" || c.Params["ttl"] != float64(0) {
		t.Errorf("sendVideo params = %s", paramsJSON(t, c))
	}
	if _, ok := c.Params["clientId"].(string); !ok {
		t.Errorf("clientId must be a string: %v", c.Params["clientId"])
	}
	info := chatJSON(t, c.Params["msgInfo"])
	if info["thumbUrl"] != "https://t/x.jpg" || info["duration"] != float64(3000) || info["width"] != float64(1280) ||
		info["height"] != float64(720) || info["title"] != "cap" || !strings.HasSuffix(info["videoUrl"].(string), "/v.mp4") {
		t.Errorf("sendVideo msgInfo = %v", info)
	}
	if size, _ := info["fileSize"].(float64); size <= 0 {
		t.Errorf("fileSize should come from the HEAD content-length: %v", info["fileSize"])
	}
	props := info["properties"].(map[string]any)
	if props["type"] != float64(1003) || props["ext"].(map[string]any)["sSrcType"] != float64(-1) {
		t.Errorf("properties = %v", props)
	}

	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		base := getServiceURL(a.sess, "file")
		return a.SendVoice(ctx, SendVoiceParams{Options: SendVoiceOptions{VoiceURL: base + "/v.m4a", TTL: 7}, ThreadID: "g", Type: ThreadTypeGroup})
	})
	if c.Path != "/api/group/forward" || c.Params["grid"] != "g" || c.Params["visibility"] != float64(0) ||
		c.Params["msgType"] != float64(3) || c.Params["zsource"] != float64(-1) || c.Params["ttl"] != float64(7) {
		t.Errorf("sendVoice: %s %s", c.Path, paramsJSON(t, c))
	}
	info = chatJSON(t, c.Params["msgInfo"])
	if info["voiceUrl"] != info["m4aUrl"] || info["voiceUrl"] == "" {
		t.Errorf("sendVoice msgInfo = %v", info)
	}

	// An unreachable media URL is an error, as in zca-js.
	_, sess := newFakeZalo(t)
	if _, err := NewAPI(sess, nil).SendVideo(context.Background(), SendVideoParams{
		Options: SendVideoOptions{VideoURL: "http://127.0.0.1:1/x.mp4"}, ThreadID: "1"}); err == nil ||
		!strings.Contains(err.Error(), "unable to get video content") {
		t.Errorf("unreachable video URL: err = %v", err)
	}
}

func TestChatSendLink(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/message/parselink" {
			return map[string]any{"data": map[string]any{
				"href": "https://x.y/", "src": "x.y", "title": "T", "desc": "D", "thumb": "https://x.y/t.jpg",
				"media": map[string]any{"type": 0, "count": 1},
			}, "error_maps": map[string]any{}}, 0
		}
		return map[string]any{"msgId": 1}, 0
	}
	a := NewAPI(sess, nil)
	if _, err := a.Call(context.Background(), "sendLink", json.RawMessage(`{"options":{"msg":"look","link":"https://x.y"},"threadId":"2000"}`)); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Method != "POST" || c.Path != "/api/message/link" || c.Query.Get("nretry") != "0" {
		t.Fatalf("sendLink went to %s %s", c.Method, c.Path)
	}
	want := map[string]any{"msg": "look https://x.y", "href": "https://x.y/", "src": "x.y", "title": "T", "desc": "D",
		"thumb": "https://x.y/t.jpg", "type": float64(2), "ttl": float64(0), "toId": "2000", "mentionInfo": ""}
	for k, v := range want {
		if !reflect.DeepEqual(c.Params[k], v) {
			t.Errorf("params[%q] = %#v, want %#v", k, c.Params[k], v)
		}
	}
	if m := chatJSON(t, c.Params["media"]); m["count"] != float64(1) {
		t.Errorf("media = %v", m)
	}

	if _, err := a.SendLink(context.Background(), SendLinkParams{Options: SendLinkOptions{Link: "https://x.y", TTL: 3}, ThreadID: "g", Type: ThreadTypeGroup}); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	if c.Path != "/api/group/sendlink" || c.Params["grid"] != "g" || c.Params["imei"] != "imei-test" ||
		c.Params["msg"] != "https://x.y" || c.Params["ttl"] != float64(3) {
		t.Errorf("group sendLink: %s %s", c.Path, paramsJSON(t, c))
	}
	if _, has := c.Params["mentionInfo"]; has {
		t.Error("group sendLink must not carry mentionInfo")
	}

	f.handle = nil // parseLink now answers without `data`
	if _, err := a.SendLink(context.Background(), SendLinkParams{Options: SendLinkOptions{Link: "https://x.y"}, ThreadID: "1"}); err == nil {
		t.Error("sendLink must fail when parseLink returns no data")
	}
}

func TestChatSendCard_UsesQRCode(t *testing.T) {
	f, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["friend"] = []string{f.srv.URL}
	f.handle = func(path string, params map[string]any) (any, int) {
		if path == "/api/friend/mget-qr" {
			if !reflect.DeepEqual(params["fids"], []any{"777"}) {
				t.Errorf("mget-qr fids = %v", params["fids"])
			}
			return map[string]any{"777": "https://qr/777.png"}, 0
		}
		return map[string]any{"msgId": 1}, 0
	}
	if _, err := NewAPI(sess, nil).SendCard(context.Background(), SendCardParams{Options: SendCardOptions{UserID: "777"}, ThreadID: "2000"}); err != nil {
		t.Fatal(err)
	}
	info := chatJSON(t, f.last().Params["msgInfo"])
	if info["contactUid"] != "777" || info["qrCodeUrl"] != "https://qr/777.png" {
		t.Errorf("msgInfo = %v", info)
	}
}

func TestChatUpdateRecentSearch_FetchesVersion(t *testing.T) {
	f, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["recent_search"] = []string{f.srv.URL}
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/recentsearch/list" {
			return map[string]any{"version": 41}, 0
		}
		return map[string]any{}, 0
	}
	if _, err := NewAPI(sess, nil).UpdateRecentSearch(context.Background(), UpdateRecentSearchParams{}); err != nil {
		t.Fatal(err)
	}
	if c := f.last(); c.Path != "/api/recentsearch/update" || c.Params["version"] != float64(41) {
		t.Errorf("update went to %s with version %v", c.Path, c.Params["version"])
	}
}

// chatCallsTo returns the recorded calls for one path.
func chatCallsTo(f *fakeZalo, path string) []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeCall
	for _, c := range f.calls {
		if c.Path == path {
			out = append(out, c)
		}
	}
	return out
}

func chatWriteFiles(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func chatUploadHandler(path string, _ map[string]any) (any, int) {
	if strings.HasSuffix(path, "/photo_original/upload") {
		return map[string]any{"normalUrl": "https://n", "hdUrl": "https://h", "thumbUrl": "https://t", "photoId": 4242, "finished": 1}, 0
	}
	return map[string]any{"msgId": 555}, 0
}

func TestChatSendMessage_SingleImageWithCaption(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = chatUploadHandler
	dir := chatWriteFiles(t, map[string][]byte{"a.png": makePNG(30, 20)})
	params, _ := json.Marshal(map[string]any{
		"message":  map[string]any{"msg": "caption", "attachments": filepath.Join(dir, "a.png")},
		"threadId": "2000",
	})
	got, err := NewAPI(sess, nil).Call(context.Background(), "sendMessage", params)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"message":null,"attachment":[{"msgId":"555"}]}` {
		t.Errorf("result = %s", got)
	}
	sends := chatCallsTo(f, "/api/message/photo_original/send")
	if len(sends) != 1 || len(chatCallsTo(f, "/api/message/sms")) != 0 {
		t.Fatalf("expected one photo send and no text send, got %d photo sends", len(sends))
	}
	p := sends[0].Params
	if p["desc"] != "caption" || p["toid"] != "2000" || p["width"] != float64(30) || p["height"] != float64(20) ||
		p["normalUrl"] != "https://n" || p["photoId"] != float64(4242) {
		t.Errorf("photo params = %v", p)
	}
	for _, k := range []string{"groupLayoutId", "isGroupLayout", "idInGroup", "totalItemInGroup", "extMsgProp"} {
		if _, has := p[k]; has {
			t.Errorf("single image must not carry %q", k)
		}
	}
}

func TestChatSendMessage_Album(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = chatUploadHandler
	dir := chatWriteFiles(t, map[string][]byte{"a.png": makePNG(10, 10), "b.jpg": makeJPEG(20, 10), "c.png": makePNG(5, 5)})
	params, _ := json.Marshal(map[string]any{
		"message": map[string]any{"msg": "album text", "urgency": 1, "attachments": []string{
			filepath.Join(dir, "a.png"), filepath.Join(dir, "b.jpg"), filepath.Join(dir, "c.png")}},
		"threadId": "g9", "type": 1,
	})
	got, err := NewAPI(sess, nil).Call(context.Background(), "sendMessage", params)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"message":{"msgId":"555"},"attachment":[{"msgId":"555"},{"msgId":"555"},{"msgId":"555"}]}` {
		t.Errorf("result = %s", got)
	}
	// 2+ attachments cannot carry the text as caption: it goes out first, on its own.
	text := chatCallsTo(f, "/api/group/sendmsg")
	if len(text) != 1 || text[0].Params["message"] != "album text" {
		t.Fatalf("text sends = %v", text)
	}
	sends := chatCallsTo(f, "/api/group/photo_original/send")
	if len(sends) != 3 {
		t.Fatalf("photo sends = %d, want 3", len(sends))
	}
	layout, _ := sends[0].Params["groupLayoutId"].(string)
	if layout == "" {
		t.Fatalf("groupLayoutId missing: %v", sends[0].Params)
	}
	clientIDs := map[any]bool{}
	for i, s := range sends {
		p := s.Params
		if p["groupLayoutId"] != layout || p["isGroupLayout"] != float64(1) || p["idInGroup"] != float64(i) ||
			p["totalItemInGroup"] != float64(3) || p["extMsgProp"] != `{"groupMediaMsg":{"groupLayoutId":"`+layout+`"}}` {
			t.Errorf("photo %d album fields = %v", i, p)
		}
		if p["desc"] != "" || p["grid"] != "g9" || p["oriUrl"] != "https://n" || p["jcp"] != `{"convertible":"jxl"}` ||
			p["zsource"] != float64(-1) || p["ttl"] != float64(0) {
			t.Errorf("photo %d params = %v", i, p)
		}
		if _, has := p["normalUrl"]; has {
			t.Errorf("group photo %d must not carry normalUrl", i)
		}
		if !reflect.DeepEqual(p["metaData"], map[string]any{"urgency": float64(1)}) {
			t.Errorf("photo %d metaData = %v", i, p["metaData"])
		}
		if s.Query.Get("nretry") != "0" {
			t.Errorf("photo %d nretry = %q", i, s.Query.Get("nretry"))
		}
		clientIDs[p["clientId"]] = true
	}
	if len(clientIDs) != 3 {
		t.Errorf("album items need distinct clientIds, got %v", clientIDs)
	}
}

func TestChatSendMessage_ImageMentionCaption(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = chatUploadHandler
	dir := chatWriteFiles(t, map[string][]byte{"a.png": makePNG(10, 10)})
	params, _ := json.Marshal(map[string]any{
		"message": map[string]any{"msg": "@bo hi", "ttl": 30, "attachments": []string{filepath.Join(dir, "a.png")},
			"mentions": []map[string]any{{"pos": 0, "uid": "55", "len": 3}}},
		"threadId": "g9", "type": 1,
	})
	if _, err := NewAPI(sess, nil).Call(context.Background(), "sendMessage", params); err != nil {
		t.Fatal(err)
	}
	sends := chatCallsTo(f, "/api/group/photo_original/send")
	if len(sends) != 1 {
		t.Fatalf("photo sends = %d", len(sends))
	}
	p := sends[0].Params
	if p["desc"] != "@bo hi" || p["ttl"] != float64(30) || p["mentionInfo"] != `[{"pos":0,"uid":"55","len":3,"type":0}]` {
		t.Errorf("params = %v", p)
	}
	if _, has := p["groupLayoutId"]; has {
		t.Error("single image must not be an album")
	}
}

func TestChatSendMessage_GIF(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/message/upthumb" {
			return map[string]any{"url": "https://thumb/g.png"}, 0
		}
		return map[string]any{"msgId": 9}, 0
	}
	gif := []byte("GIF89a\x02\x00\x03\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff,\x00\x00\x00\x00\x02\x00\x03\x00\x00\x02\x02\x84Q\x00;")
	dir := chatWriteFiles(t, map[string][]byte{"g.gif": gif})
	got, err := NewAPI(sess, nil).SendMessage(context.Background(), SendMessageParams{
		Message:  &SendMessageContent{Attachments: ChatIDList{filepath.Join(dir, "g.gif")}},
		ThreadID: "g9", Type: ThreadTypeGroup,
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"message":null,"attachment":[{"msgId":"9"}]}` {
		t.Errorf("result = %s", got)
	}
	if up := chatCallsTo(f, "/api/message/upthumb"); len(up) != 1 || up[0].Params["imei"] != "imei-test" {
		t.Fatalf("upthumb calls = %v", up)
	}
	sends := chatCallsTo(f, "/api/group/gif")
	if len(sends) != 1 {
		t.Fatalf("gif sends = %d", len(sends))
	}
	c := sends[0]
	p := c.Params
	if c.Query.Get("type") != "1" || c.Query.Get("nretry") != "0" || !strings.Contains(string(c.Body), "chunkContent") {
		t.Errorf("gif request query/body wrong: %v", c.Query)
	}
	if p["fileName"] != "g.gif" || p["totalSize"] != float64(len(gif)) || p["width"] != float64(2) || p["height"] != float64(3) ||
		p["thumb"] != "https://thumb/g.png" || p["grid"] != "g9" || p["visibility"] != float64(0) || p["type"] != float64(1) ||
		p["totalChunk"] != float64(1) || p["chunkId"] != float64(1) || p["checksum"] != md5Hash(gif) || p["msg"] != "" {
		t.Errorf("gif params = %v", p)
	}
}

func TestChatSendMessage_FileWithListener(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, _ map[string]any) (any, int) {
		if strings.HasSuffix(path, "/asyncfile/upload") {
			return map[string]any{"fileId": "-1", "clientFileId": 77, "finished": 1}, 0
		}
		return map[string]any{"msgId": 12}, 0
	}
	dir := chatWriteFiles(t, map[string][]byte{"r.pdf": []byte("%PDF-1.4 test")})
	ln := &Listener{sess: sess}
	got, err := NewAPI(sess, ln).SendMessage(context.Background(), SendMessageParams{
		Message:  &SendMessageContent{Msg: "see file", TTL: 100, Attachments: ChatIDList{filepath.Join(dir, "r.pdf")}},
		ThreadID: "2000",
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"message":{"msgId":"12"},"attachment":[{"msgId":"12"}]}` {
		t.Errorf("result = %s", got)
	}
	if text := chatCallsTo(f, "/api/message/sms"); len(text) != 1 || text[0].Params["ttl"] != float64(100) {
		t.Fatalf("text sends = %v", text)
	}
	sends := chatCallsTo(f, "/api/message/asyncfile/msg")
	if len(sends) != 1 {
		t.Fatalf("file sends = %d", len(sends))
	}
	p := sends[0].Params
	if p["fileName"] != "r.pdf" || p["extention"] != "pdf" || p["ttl"] != float64(100) || p["toid"] != "2000" ||
		p["clientId"] != "77" || p["fType"] != float64(1) || p["fdata"] != "{}" || p["checksum"] != md5Hash([]byte("%PDF-1.4 test")) {
		t.Errorf("file params = %v", p)
	}
}
