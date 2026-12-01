package protocol

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func callIntPtr(v int) *int { return &v }

// callDataField decodes a stringified JSON payload field.
func callDataField(t *testing.T, c fakeCall, key string) map[string]any {
	t.Helper()
	s, ok := c.Params[key].(string)
	if !ok {
		t.Fatalf("param %s is not a string: %#v", key, c.Params[key])
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("param %s is not a JSON object: %q", key, s)
	}
	return m
}

func TestCallAPIs_Wire(t *testing.T) {
	sig := GroupCallSignalOptions{CallID: 77, HostCall: "123456"}
	state := GroupCallStateOptions{CallID: 77, HostCall: "123456"}
	cases := []struct {
		name string
		fn   func(ctx context.Context, a *API) (Raw, error)
		path string
		want map[string]any
	}{
		{"requestVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.RequestVoiceCall(ctx, RequestVoiceCallParams{CalleeID: "2000", CallID: 55})
		}, "/api/voicecall/requestcall", map[string]any{
			"calleeId": "2000", "callId": float64(55), "codec": "[]", "typeRequest": float64(1), "imei": "imei-test"}},
		{"sendRequestVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.SendRequestVoiceCall(ctx, SendRequestVoiceCallParams{CalleeID: "2000", CallID: 55, Session: "s1",
				RtpAddress: "1.2.3.4:5000", ExtendData: json.RawMessage(`{"a": 1}`)})
		}, "/api/voicecall/request", map[string]any{
			"calleeId": "2000", "callId": float64(55), "session": "s1", "codec": "[]", "rtpAddress": "1.2.3.4:5000",
			"rtcpAddress": "", "imei": "imei-test", "extendData": `{"a":1}`, "subCommand": float64(3)}},
		{"answerVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.AnswerVoiceCall(ctx, AnswerVoiceCallParams{CallerID: "2000", CallID: 55, SessionID: "s1"})
		}, "/api/voicecall/answer", map[string]any{
			"callerId": "2000", "callId": float64(55), "status": float64(0), "codec": "", "rtcpAddress": "",
			"rtpAddress": "", "session_id": "s1", "extendData": nil, "subCommand": nil, "imei": nil}},
		{"answerAckVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.AnswerAckVoiceCall(ctx, AnswerAckVoiceCallParams{CalleeID: "2000", CallID: 55})
		}, "/api/voicecall/answerack", map[string]any{
			"calleeId": "2000", "callId": float64(55), "status": float64(0), "imei": "imei-test"}},
		{"cancelVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.CancelVoiceCall(ctx, CancelVoiceCallParams{CalleeID: "2000", CallID: 55, CallType: CallTypeVideo})
		}, "/api/voicecall/cancel", map[string]any{
			"callerId": "2000", "callId": float64(55), "callType": float64(1), "status": float64(0), "imei": "imei-test"}},
		{"endVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.EndVoiceCall(ctx, EndVoiceCallParams{CalleeID: "2000", CallID: 55})
		}, "/api/voicecall/endcall", map[string]any{
			"uidTo": "2000", "callId": float64(55), "status": float64(3), "imei": "imei-test"}},
		{"holdVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.HoldVoiceCall(ctx, HoldVoiceCallParams{ToID: "2000"})
		}, "/api/voicecall/holdreq", map[string]any{"toId": "2000"}},
		{"holdVoiceCall response", func(ctx context.Context, a *API) (Raw, error) {
			return a.HoldVoiceCall(ctx, HoldVoiceCallParams{ToID: "2000", IsResponse: true})
		}, "/api/voicecall/holdresp", map[string]any{"toId": "2000"}},
		{"unholdVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.UnholdVoiceCall(ctx, UnholdVoiceCallParams{ToID: "2000"})
		}, "/api/voicecall/unholdreq", map[string]any{"toId": "2000"}},
		{"unholdVoiceCall response", func(ctx context.Context, a *API) (Raw, error) {
			return a.UnholdVoiceCall(ctx, UnholdVoiceCallParams{ToID: "2000", IsResponse: true})
		}, "/api/voicecall/unholdresp", map[string]any{"toId": "2000"}},
		{"logEndVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.LogEndVoiceCall(ctx, LogEndVoiceCallParams{PartnerID: "2000", CallID: 55, Duration: 12})
		}, "/api/voicecall/logendcall", map[string]any{
			"call_id": float64(55), "partner_id": "2000", "status": float64(0), "logdata": "{}",
			"duration": float64(12), "role": true, "imei": "imei-test"}},
		{"ringRingVoiceCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.RingRingVoiceCall(ctx, RingRingVoiceCallParams{CallerID: "2000", CallID: 55})
		}, "/api/voicecall/ringring", map[string]any{
			"callerId": "2000", "callId": float64(55), "status": float64(0), "imei": "imei-test"}},
		{"requestAudioToVideoCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.RequestAudioToVideoCall(ctx, RequestAudioToVideoCallParams{UIDTo: "2000", CallID: 55})
		}, "/api/voicecall/requestaudio2video", map[string]any{"uidTo": "2000", "callId": float64(55), "status": float64(1)}},
		{"requestShareScreenCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.RequestShareScreenCall(ctx, RequestShareScreenCallParams{UIDTo: "2000", CallID: 55, Status: callIntPtr(0)})
		}, "/api/voicecall/requestsharescreen", map[string]any{"uidTo": "2000", "callId": float64(55), "status": float64(0)}},
		{"updateCallMediaState", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateCallMediaState(ctx, UpdateCallMediaStateParams{CalleeID: "2000", CallID: 55, IsOnCam: true})
		}, "/api/voicecall/conf", map[string]any{
			"calleeId": "2000", "callId": float64(55), "isOnCam": float64(1), "isOnMic": float64(-1), "data": ""}},

		{"requestGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.RequestGroupCall(ctx, RequestGroupCallParams{GroupID: "g1", CallID: 77,
				TypeRequest: CallTypeGroupVideo, Partners: []VoipID{"2000", "3000"}})
		}, "/api/voicecall/group/requestcall", map[string]any{
			"groupId": "g1", "callId": float64(77), "typeRequest": float64(1), "partners": []any{"2000", "3000"},
			"data": `{"groupId":"g1","groupName":"","groupAvatar":"","maxUsers":8,"noiseId":"[\"2000\",\"3000\"]","extraData":""}`}},
		{"sendRequestGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.SendRequestGroupCall(ctx, SendRequestGroupCallParams{GroupID: "g1", CallID: 77, Session: "s1",
				Partners: []VoipID{"2000"}, RtpAddress: "1.2.3.4:5000"})
		}, "/api/voicecall/group/request", map[string]any{
			"calleeId": "", "callId": float64(77), "callType": float64(0), "session": "s1",
			"partners": []any{"2000"}, "groupId": "g1"}},
		{"addUserGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.AddUserGroupCall(ctx, AddUserGroupCallParams{CallID: 77, HostCall: "123456", Session: "s1",
				Partners: []VoipID{"2000"}})
		}, "/api/voicecall/group/adduser", map[string]any{
			"calleeId": "", "callId": float64(77), "callType": float64(0), "hostCall": float64(123456),
			"groupId": float64(123456), "session": "s1", "partners": []any{"2000"}}},
		{"answerGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.AnswerGroupCall(ctx, AnswerGroupCallParams{sig})
		}, "/api/voicecall/group/answer", map[string]any{
			"calleeId": "1000", "callId": float64(77), "callType": float64(0), "hostCall": float64(123456),
			"session": "123456_77_501", "status": float64(0), "partners": []any{},
			"data": `{"callId":77,"callType":0,"groupId":123456,"session":"123456_77_501","status":0,"codec":"[]","extendData":"","extraData":""}`}},
		{"ringRingGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.RingRingGroupCall(ctx, RingRingGroupCallParams{sig})
		}, "/api/voicecall/group/ringring", map[string]any{
			"calleeId": "1000", "hostCall": float64(123456),
			"data": `{"callId":77,"callType":0,"groupId":123456,"session":"123456_77_501","status":0,"extraData":""}`}},
		{"cancelGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.CancelGroupCall(ctx, CancelGroupCallParams{GroupCallSignalOptions: sig, Duration: 9})
		}, "/api/voicecall/group/cancel", map[string]any{
			"calleeId": "1000", "hostCall": float64(123456),
			"data": `{"callId":77,"callType":0,"groupId":123456,"duration":9,"session":"123456_77_501","status":0,"extraData":""}`}},
		{"endGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.EndGroupCall(ctx, EndGroupCallParams{GroupCallSignalOptions: sig})
		}, "/api/voicecall/group/endcall", map[string]any{
			"calleeId": "1000", "hostCall": float64(123456),
			"data": `{"callId":77,"callType":0,"groupId":123456,"duration":0,"session":"123456_77_501","status":0,"extraData":""}`}},
		{"broadcastGroupCallState", func(ctx context.Context, a *API) (Raw, error) {
			return a.BroadcastGroupCallState(ctx, BroadcastGroupCallStateParams{state})
		}, "/api/voicecall/group/broadcast", map[string]any{
			"callId": float64(77), "hostCall": float64(123456), "userId": float64(123456),
			"callstate": float64(1), "audiostate": float64(0), "videostate": float64(1), "params": nil}},
		{"pingGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			s := state
			s.UserID = "1234567890123456789"
			s.Params = json.RawMessage(`{"x":1}`)
			return a.PingGroupCall(ctx, PingGroupCallParams{s})
		}, "/api/voicecall/group/ping", map[string]any{
			"callId": float64(77), "hostCall": float64(123456), "userId": "1234567890123456789",
			"callstate": float64(1), "audiostate": float64(0), "videostate": float64(1), "params": `{"x":1}`}},
		{"finishGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.FinishGroupCall(ctx, FinishGroupCallParams{CallID: 77, HostCall: "123456", Duration: 30, JoinTime: 1700})
		}, "/api/voicecall/group/finish", map[string]any{
			"callId": float64(77), "callType": float64(0), "data": "{}", "duration": float64(30),
			"hostCall": float64(123456), "partners": []any{}, "status": float64(0), "joinTime": float64(1700)}},
		{"getGroupCallState", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetGroupCallState(ctx, GetGroupCallStateParams{CallID: 77, HostCall: "123456", CallType: CallTypeGroupVideo})
		}, "/api/voicecall/group/state", map[string]any{
			"callId": float64(77), "hostCall": float64(123456), "callType": float64(1)}},
		{"joinGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.JoinGroupCall(ctx, JoinGroupCallParams{CallID: 77, HostCall: "123456", UserID: "42"})
		}, "/api/voicecall/group/join", map[string]any{
			"userId": float64(42), "callId": float64(77), "hostCall": float64(123456), "status": float64(0),
			"srcJoinCall": float64(0), "audiostate": float64(0), "videostate": float64(1), "data": "{}"}},
		{"notifyGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.NotifyGroupCall(ctx, NotifyGroupCallParams{CallID: 77, HostCall: "123456", Data: json.RawMessage(`"raw"`)})
		}, "/api/voicecall/group/notify", map[string]any{
			"callId": float64(77), "hostCall": float64(123456), "callType": float64(0), "status": float64(0), "data": "raw"}},
		{"shareScreenGroupCall", func(ctx context.Context, a *API) (Raw, error) {
			return a.ShareScreenGroupCall(ctx, ShareScreenGroupCallParams{CallID: 77, HostCall: "123456"})
		}, "/api/voicecall/group/sharescreen", map[string]any{
			"userId": float64(123456), "callId": float64(77), "hostCall": float64(123456), "status": float64(1),
			"audiostate": float64(0), "videostate": float64(0), "data": "{}"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, tc.fn)
			if c.Method != http.MethodGet {
				t.Errorf("method = %s, want GET", c.Method)
			}
			if c.Path != tc.path {
				t.Errorf("path = %s, want %s", c.Path, tc.path)
			}
			if got := c.Query["zpw_type"]; len(got) != 1 || got[0] != "24" {
				t.Errorf("zpw_type = %v, want [24]", got)
			}
			for k, v := range tc.want {
				got, has := c.Params[k]
				if v == nil {
					if has {
						t.Errorf("param %s must be absent, got %#v", k, got)
					}
					continue
				}
				if !reflect.DeepEqual(got, v) {
					t.Errorf("param %s = %#v, want %#v", k, got, v)
				}
			}
		})
	}
}

func TestCallAPIs_Registered(t *testing.T) {
	want := []string{
		"addUserGroupCall", "answerAckVoiceCall", "answerGroupCall", "answerVoiceCall", "broadcastGroupCallState",
		"cancelGroupCall", "cancelVoiceCall", "createController", "createRtcSession", "endGroupCall", "endVoiceCall",
		"finishGroupCall", "getGroupCallState", "holdVoiceCall", "joinGroupCall", "logEndVoiceCall", "notifyGroupCall",
		"pingGroupCall", "requestAudioToVideoCall", "requestGroupCall", "requestShareScreenCall", "requestVoiceCall",
		"ringRingGroupCall", "ringRingVoiceCall", "sendRequestGroupCall", "sendRequestVoiceCall", "sendVoiceCall",
		"shareScreenGroupCall", "unholdVoiceCall", "updateCallMediaState",
	}
	if len(want) != 30 {
		t.Fatalf("expected list has %d names, want 30", len(want))
	}
	if got := APIDomains()["call"]; !reflect.DeepEqual(got, want) {
		t.Errorf("call domain = %v\nwant %v", got, want)
	}
}

func TestCall_MediaEngineNotSupported(t *testing.T) {
	a := NewAPI(NewSession(), nil)
	for _, name := range []string{"createController", "createRtcSession"} {
		_, err := a.Call(context.Background(), name, json.RawMessage(`{"options":{}}`))
		if err == nil || !strings.Contains(err.Error(), "zalo_personal: "+name+": not supported in the Go port") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestCall_Validation(t *testing.T) {
	a := NewAPI(NewSession(), nil)
	ctx := context.Background()
	cases := map[string]func() (Raw, error){
		"missing calleeId": func() (Raw, error) { return a.RequestVoiceCall(ctx, RequestVoiceCallParams{}) },
		"missing callId": func() (Raw, error) {
			return a.SendRequestVoiceCall(ctx, SendRequestVoiceCallParams{CalleeID: "1"})
		},
		"missing session": func() (Raw, error) {
			return a.SendRequestVoiceCall(ctx, SendRequestVoiceCallParams{CalleeID: "1", CallID: 1})
		},
		"missing partners array": func() (Raw, error) {
			return a.RequestGroupCall(ctx, RequestGroupCallParams{GroupID: "g"})
		},
		"missing hostCall": func() (Raw, error) {
			return a.AnswerGroupCall(ctx, AnswerGroupCallParams{GroupCallSignalOptions{CallID: 1}})
		},
		"missing toId": func() (Raw, error) { return a.HoldVoiceCall(ctx, HoldVoiceCallParams{}) },
		"isOnCam must be": func() (Raw, error) {
			return a.UpdateCallMediaState(ctx, UpdateCallMediaStateParams{CalleeID: "1", CallID: 1, IsOnCam: "yes"})
		},
	}
	for want, fn := range cases {
		if _, err := fn(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
	}
}

func TestToVoipInt(t *testing.T) {
	cases := map[string]any{
		"123456":              json.Number("123456"),
		" 42 ":                json.Number("42"),
		"4294967295":          json.Number("4294967295"),
		"4294967296":          "4294967296",
		"1234567890123456789": "1234567890123456789",
		"g1":                  "g1",
		"":                    "",
	}
	for in, want := range cases {
		if got := toVoipInt(in); got != want {
			t.Errorf("toVoipInt(%q) = %#v, want %#v", in, got, want)
		}
	}
	for in, want := range map[int]int{0: 0, 1: 1, 3: 1, 5: 0, 6: 1, 2: 0} {
		if got := normalizeGroupCallType(in); got != want {
			t.Errorf("normalizeGroupCallType(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestCall_DynamicParams(t *testing.T) {
	// hostCall / partners given as JSON numbers, data as an object, via Call.
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "endGroupCall", json.RawMessage(
			`{"callId":77,"hostCall":123456,"groupId":"9000000000000000001","partners":[2000,"3000"],"status":2,"duration":5,"data":{"groupId":"88","callType":6,"x":"<&>"}}`))
	})
	if c.Path != "/api/voicecall/group/endcall" {
		t.Fatalf("path = %s", c.Path)
	}
	if !reflect.DeepEqual(c.Params["partners"], []any{"2000", "3000"}) || c.Params["hostCall"] != float64(123456) {
		t.Errorf("params = %v", c.Params)
	}
	want := `{"callId":77,"callType":1,"groupId":88,"duration":5,"session":"123456_77_501","status":2,"extraData":"","x":"<&>"}`
	if got := c.Params["data"]; got != want {
		t.Errorf("data = %v\nwant  %v", got, want)
	}

	// A JSON-object string is merged the same way; a non-JSON string is sent verbatim.
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.AnswerGroupCall(ctx, AnswerGroupCallParams{GroupCallSignalOptions{CallID: 77, HostCall: "123456",
			Status: 4, CallType: CallTypeGroupVideo, Data: json.RawMessage(`"{\"codec\":\"x\"}"`)}})
	})
	d := callDataField(t, c, "data")
	if d["codec"] != "x" || d["callType"] != float64(1) || d["extraData"] != `{"status":4}` {
		t.Errorf("merged data = %v", d)
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.AnswerGroupCall(ctx, AnswerGroupCallParams{GroupCallSignalOptions{CallID: 77, HostCall: "123456",
			Data: json.RawMessage(`"plain"`)}})
	})
	if c.Params["data"] != "plain" {
		t.Errorf("data = %v", c.Params["data"])
	}
}

func TestRequestGroupCall_DataMerge(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.RequestGroupCall(ctx, RequestGroupCallParams{GroupID: "g1", CallID: 1, Partners: []VoipID{"2000"},
			MaxUsers: callIntPtr(4), Data: json.RawMessage(`{"groupName":"N","noiseId":["a","b"]}`)})
	})
	want := `{"groupId":"g1","groupName":"N","groupAvatar":"","maxUsers":4,"noiseId":"[\"a\",\"b\"]","extraData":""}`
	if c.Params["data"] != want {
		t.Errorf("data = %v\nwant  %v", c.Params["data"], want)
	}
	if id, ok := c.Params["callId"].(float64); !ok || id != 1 {
		t.Errorf("callId = %v", c.Params["callId"])
	}
	// Generated callId when absent.
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.RequestGroupCall(ctx, RequestGroupCallParams{GroupID: "g1", Partners: []VoipID{}})
	})
	if id, ok := c.Params["callId"].(float64); !ok || id < 0 || id >= 2_000_000_000 {
		t.Errorf("generated callId = %v", c.Params["callId"])
	}
}

func TestGroupInviteData(t *testing.T) {
	// Default branch (sendRequestGroupCall).
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.SendRequestGroupCall(ctx, SendRequestGroupCallParams{GroupID: "g1", CallID: 77, Session: "s1",
			Partners: []VoipID{"2000"}, RtpAddress: "1.2.3.4:5000", Codec: "[c]", ExtendData: json.RawMessage(`{"k":1}`)})
	})
	want := `{"codec":"[c]","extendData":"{\"k\":1}","rtpAddress":"1.2.3.4:5000","rtcpAddress":"1.2.3.4:5000",` +
		`"rtpAddressIPv6":"","rtcpAddressIPv6":"","hostCall":"g1","noiseId":"[\"2000\"]",` +
		`"data":"{\"noiseId\":\"[\\\"2000\\\"]\",\"hostCall\":\"g1\",\"groupId\":\"g1\",\"groupName\":\"\",\"groupAvatar\":\"\",\"maxUsers\":8}"}`
	if c.Params["data"] != want {
		t.Errorf("data = %v\nwant  %v", c.Params["data"], want)
	}

	// Object branch (addUserGroupCall): raw keys kept, addresses resolved, hostCall converted.
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.AddUserGroupCall(ctx, AddUserGroupCallParams{CallID: 77, HostCall: "123456", Session: "s1",
			Partners: []VoipID{"2000"}, RtcpAddress: "9.9.9.9:1",
			Data: json.RawMessage(`{"custom":true,"rtpAddress":"5.5.5.5:2","hostCall":"777","data":{"groupName":"N"}}`)})
	})
	d := callDataField(t, c, "data")
	if d["custom"] != true || d["rtpAddress"] != "5.5.5.5:2" || d["rtcpAddress"] != "9.9.9.9:1" ||
		d["hostCall"] != float64(777) || d["codec"] != "" || d["noiseId"] != `["2000"]` {
		t.Errorf("data = %v", d)
	}
	if d["extendData"] != `{"custom":true,"rtpAddress":"5.5.5.5:2","hostCall":"777","data":{"groupName":"N"}}` {
		t.Errorf("extendData = %v", d["extendData"])
	}
	if d["data"] != `{"groupId":123456,"hostCall":123456,"groupName":"N","groupAvatar":"","maxUsers":8,"noiseId":"[\"2000\"]"}` {
		t.Errorf("inner data = %v", d["data"])
	}

	// String data is sent verbatim.
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.SendRequestGroupCall(ctx, SendRequestGroupCallParams{GroupID: "g1", CallID: 77, Session: "s1",
			Data: json.RawMessage(`"verbatim"`)})
	})
	if c.Params["data"] != "verbatim" || !reflect.DeepEqual(c.Params["partners"], []any{}) {
		t.Errorf("params = %v", c.Params)
	}
}

func TestBuildZrtcExtendData(t *testing.T) {
	got := callStringify(buildZrtcExtendData(ZrtcExtendDataOptions{RtpAddress: "1.2.3.4:5000", IsVideo: true}))
	want := `{"callType":1,"fecTP":0,"gccAudio":0,"gccEarlyCall":0,"gccMode":0,"gccSVLR":0,"maxFT":120,"newZrtc":1,` +
		`"packetMode":2,"platform":2,"sP2P":0,"serverAddr":[{"rtcp":"1.2.3.4:5000","rtcpIPv6":"::FFFF:1.2.3.4:5000",` +
		`"rtp":"1.2.3.4:5000","rtpIPv6":"::FFFF:1.2.3.4:5000","tpType":0}],"spTcp":0,"srtcp":0,"srtpMode":0,` +
		`"supportCallBusy":0,"supportHevcDecode":0,"tpType":0,"video":{"codec":[{"name":"h264","payload":97}]}}`
	if got != want {
		t.Errorf("extendData = %s\nwant        %s", got, want)
	}
	if e := parseCallServerEndpoint(""); e != (callEndpoint{"", "0.0.0.0", 0}) {
		t.Errorf("empty endpoint = %+v", e)
	}
	if e := parseCallServerEndpoint("host"); e != (callEndpoint{"host", "host", 0}) {
		t.Errorf("portless endpoint = %+v", e)
	}
}

// callFakeVoice returns a fake server with the voice_call service mapped.
func callFakeVoice(t *testing.T) (*fakeZalo, *API) {
	t.Helper()
	f, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["voice_call"] = []string{f.srv.URL}
	return f, NewAPI(sess, nil)
}

func TestRequestVoiceCall_Response(t *testing.T) {
	f, a := callFakeVoice(t)
	// The server sometimes answers with the object as a JSON string.
	f.handle = func(path string, params map[string]any) (any, int) {
		return `{"sessId":"S","rtpIP":"1.2.3.4:5000"}`, 0
	}
	raw, err := a.RequestVoiceCall(context.Background(), RequestVoiceCallParams{CalleeID: "2000", CallType: callIntPtr(CallTypeVideo)})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	sent := f.last().Params
	if out["sessId"] != "S" || out["callId"] == nil || out["callId"] != sent["callId"] {
		t.Errorf("result = %v, sent callId = %v", out, sent["callId"])
	}
	if sent["typeRequest"] != float64(3) {
		t.Errorf("typeRequest = %v", sent["typeRequest"])
	}
}

func TestSendVoiceCall_Composite(t *testing.T) {
	f, a := callFakeVoice(t)
	f.handle = func(path string, params map[string]any) (any, int) {
		if path == "/api/voicecall/requestcall" {
			return map[string]any{
				"sessId": "SESS", "zrtpKey": "K", "expiredTime": 99, "codec": "[]",
				"servers": []any{map[string]any{"rtpaddr": "1.2.3.4:5000", "rtcpaddr": "1.2.3.4:5001"}},
			}, 0
		}
		return map[string]any{"ok": 1}, 0
	}
	raw, err := a.SendVoiceCall(context.Background(), SendVoiceCallParams{CalleeID: "2000", CallID: 55, CallType: callIntPtr(CallTypeVideo)})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("made %d calls, want 2", len(f.calls))
	}
	s1, s2 := f.calls[0], f.calls[1]
	if s1.Path != "/api/voicecall/requestcall" || s1.Method != http.MethodGet || s1.Query.Get("zpw_type") != "24" {
		t.Errorf("step 1 = %s %s %v", s1.Method, s1.Path, s1.Query)
	}
	if s1.Params["codec"] != DefaultZaloAudioCodec || s1.Params["typeRequest"] != float64(3) || s1.Params["callId"] != float64(55) {
		t.Errorf("step 1 params = %v", s1.Params)
	}
	if s2.Path != "/api/voicecall/request" || s2.Method != http.MethodGet || s2.Query.Get("zpw_type") != "24" {
		t.Errorf("step 2 = %s %s %v", s2.Method, s2.Path, s2.Query)
	}
	for k, v := range map[string]any{
		"calleeId": "2000", "rtpAddress": "1.2.3.4:5000", "rtcpAddress": "1.2.3.4:5001", "codec": DefaultZaloAudioCodec,
		"session": "SESS", "callId": float64(55), "imei": "imei-test", "subCommand": float64(3),
	} {
		if s2.Params[k] != v {
			t.Errorf("step 2 param %s = %#v, want %#v", k, s2.Params[k], v)
		}
	}
	ext, _ := s2.Params["extendData"].(string)
	if !strings.HasPrefix(ext, `{"callType":1,"fecTP":0,`) ||
		!strings.HasSuffix(ext, `"video":{"codec":[{"name":"h264","payload":97}]},"rtcpDiff":0,"rtcp":[{"ip":"1.2.3.4","port":5001}],"rtp":[{"ip":"1.2.3.4","port":5000}],"status":0}`) ||
		!strings.Contains(ext, `"serverAddr":[{"rtcp":"1.2.3.4:5001","rtcpIPv6":"::FFFF:1.2.3.4:5001","rtp":"1.2.3.4:5000"`) {
		t.Errorf("extendData = %s", ext)
	}

	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]any{
		"callId": float64(55), "sessId": "SESS", "rtpServer": "1.2.3.4:5000", "rtcpServer": "1.2.3.4:5001",
		"zrtpKey": "K", "expiredTime": float64(99), "codec": DefaultZaloAudioCodec,
	} {
		if out[k] != v {
			t.Errorf("result %s = %#v, want %#v", k, out[k], v)
		}
	}
	if si, _ := out["serverInfo"].(map[string]any); si["sessId"] != "SESS" {
		t.Errorf("serverInfo = %v", out["serverInfo"])
	}
	if rr, _ := out["requestResult"].(map[string]any); rr["ok"] != float64(1) {
		t.Errorf("requestResult = %v", out["requestResult"])
	}
}

func TestSendVoiceCall_Fallbacks(t *testing.T) {
	f, a := callFakeVoice(t)
	f.handle = func(path string, params map[string]any) (any, int) { return map[string]any{}, 0 }
	raw, err := a.SendVoiceCall(context.Background(), SendVoiceCallParams{CalleeID: "2000", CallID: 55})
	if err != nil {
		t.Fatal(err)
	}
	s2 := f.last().Params
	if s2["session"] != "2000_55_401" || s2["rtpAddress"] != "" {
		t.Errorf("step 2 params = %v", s2)
	}
	ext, _ := s2["extendData"].(string)
	if !strings.HasPrefix(ext, `{"callType":0,`) || !strings.Contains(ext, `"rtp":[{"ip":"0.0.0.0","port":0}]`) {
		t.Errorf("extendData = %s", ext)
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if _, has := out["zrtpKey"]; has || out["sessId"] != "2000_55_401" {
		t.Errorf("result = %v", out)
	}
}

func TestCall_ResponseFlatten(t *testing.T) {
	f, a := callFakeVoice(t)
	ctx := context.Background()
	decode := func(raw Raw) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("result %s: %v", raw, err)
		}
		return m
	}

	f.handle = func(path string, params map[string]any) (any, int) {
		return map[string]any{"error": 0, "params": `{"session":"S","callSetting":"{\"a\":1}","error":9}`}, 0
	}
	raw, err := a.RequestGroupCall(ctx, RequestGroupCallParams{GroupID: "g1", Partners: []VoipID{}})
	if err != nil {
		t.Fatal(err)
	}
	m := decode(raw)
	inner, _ := m["params"].(map[string]any)
	if m["session"] != "S" || m["error"] != float64(0) || inner["session"] != "S" {
		t.Errorf("requestGroupCall result = %v", m)
	}
	if cs, _ := m["callSetting"].(map[string]any); cs["a"] != float64(1) {
		t.Errorf("callSetting = %v", m["callSetting"])
	}

	raw, err = a.AnswerGroupCall(ctx, AnswerGroupCallParams{GroupCallSignalOptions{CallID: 1, HostCall: "5"}})
	if err != nil {
		t.Fatal(err)
	}
	if m = decode(raw); m["session"] != "S" || m["error"] != float64(0) {
		t.Errorf("answerGroupCall result = %v", m)
	}
	if _, isStr := m["params"].(string); !isStr {
		t.Errorf("answerGroupCall keeps params as the original string, got %T", m["params"])
	}

	f.handle = func(path string, params map[string]any) (any, int) {
		return map[string]any{"data": `{"partnerInfo":[1]}`}, 0
	}
	raw, err = a.PingGroupCall(ctx, PingGroupCallParams{GroupCallStateOptions{CallID: 1, HostCall: "5"}})
	if err != nil {
		t.Fatal(err)
	}
	if m = decode(raw); m["partnerInfo"] == nil {
		t.Errorf("pingGroupCall result = %v", m)
	}
	raw, err = a.JoinGroupCall(ctx, JoinGroupCallParams{CallID: 1, HostCall: "5"})
	if err != nil {
		t.Fatal(err)
	}
	if m = decode(raw); m["partnerInfo"] == nil {
		t.Errorf("joinGroupCall result = %v", m)
	}

	// Non-JSON inner field: result unchanged.
	f.handle = func(path string, params map[string]any) (any, int) { return map[string]any{"params": "nope"}, 0 }
	raw, err = a.RingRingGroupCall(ctx, RingRingGroupCallParams{GroupCallSignalOptions{CallID: 1, HostCall: "5"}})
	if err != nil {
		t.Fatal(err)
	}
	if m = decode(raw); m["params"] != "nope" || len(m) != 1 {
		t.Errorf("ringRingGroupCall result = %v", m)
	}
}
