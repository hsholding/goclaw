package callengine

import (
	"encoding/json"
	"math"
	"testing"
)

// incomingInfoToJS renders a ParsedIncomingCallInfo in the shape of the JS
// result (without rawEvent).
func incomingInfoToJS(info *ParsedIncomingCallInfo) *JSONObject {
	o := NewJSONObject(
		"callId", info.CallID, "callerId", info.CallerID, "callerName", info.CallerName,
		"callerAvatar", info.CallerAvatar, "fromUid32", info.FromUid32, "toUid32", info.ToUid32,
	)
	if info.ReceiverID != nil {
		o.Set("receiverId", *info.ReceiverID)
	}
	o.Set("sessId", info.SessID).Set("callType", info.CallType).Set("isVideo", info.IsVideo).
		Set("isGroupCall", info.IsGroupCall).Set("groupId", info.GroupID)
	if info.InternalGroupID != nil {
		o.Set("internalGroupId", *info.InternalGroupID)
	}
	partners := []any{}
	for _, p := range info.Partners {
		partners = append(partners, p)
	}
	partnerInfo := []any{}
	for _, p := range info.PartnerInfo {
		partnerInfo = append(partnerInfo, p.Object())
	}
	o.Set("groupName", info.GroupName).Set("groupAvatar", info.GroupAvatar).Set("hostCall", info.HostCall).
		Set("partners", partners).Set("partnerInfo", partnerInfo).
		Set("rtpAddress", info.RtpAddress).Set("rtpHost", info.RtpHost).Set("rtpPort", info.RtpPort).
		Set("rtcpAddress", info.RtcpAddress).Set("rtcpHost", info.RtcpHost).Set("rtcpPort", info.RtcpPort).
		Set("codec", info.Codec)
	if info.SrtpKey != "" {
		o.Set("srtpKey", info.SrtpKey)
	}
	if info.SrtpMode != nil {
		o.Set("srtpMode", *info.SrtpMode)
	}
	if info.ZrtpKey != nil {
		o.Set("zrtpKey", *info.ZrtpKey)
	}
	o.Set("extendData", info.ExtendData)
	return o
}

func TestParseIncomingCallEventGolden(t *testing.T) {
	g := loadGolden(t, "call_event_golden.json")
	cases := gArr(t, g, "parse")
	if len(cases) < 30 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		name := gStr(c, "name")
		t.Run(name, func(t *testing.T) {
			event := gObj(c, "event")
			before := Stringify(event)
			info := ParseIncomingCallEvent(event, gStr(c, "localUid"))
			assertSameJSON(t, "parsed info", incomingInfoToJS(info), jsGet(c, "result"))
			if info.RawEvent != event {
				t.Error("RawEvent is not the input event")
			}
			if Stringify(event) != before {
				t.Error("the input event was modified")
			}
		})
	}
}

func TestParseIncomingCallEventNil(t *testing.T) {
	info := ParseIncomingCallEvent(nil, "")
	if info.CallID != 0 || info.IsGroupCall || info.CallType != CallTypeAudio || info.RtpHost != "127.0.0.1" || info.Codec != DefaultZaloAudioCodec {
		t.Fatalf("nil event: %+v", info)
	}
}

func TestInitializeCallEventGolden(t *testing.T) {
	g := loadGolden(t, "call_event_golden.json")
	for i, c := range gArr(t, g, "init") {
		data := gObj(c, "data")
		before := Stringify(data)
		ev := InitializeCallEvent(data, gStr(c, "act"), gStr(c, "actType"))
		assertSameJSON(t, "init "+gStr(c, "act"), ev.Object(), jsGet(c, "result"))
		if Stringify(data) != before {
			t.Errorf("init[%d] modified its input", i)
		}
	}
	for _, c := range gArr(t, g, "actTypes") {
		if got, want := InitializeCallEvent(nil, gStr(c, "act"), "voip").Type, CallEventType(gStr(c, "type")); got != want {
			t.Errorf("act %q -> %q, want %q", gStr(c, "act"), got, want)
		}
	}
}

func TestJSCoercionsGolden(t *testing.T) {
	g := loadGolden(t, "call_event_golden.json")
	for _, c := range gArr(t, g, "coercions") {
		src := gStr(c, "json")
		v, err := ParseJSON([]byte(src))
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got, want := jsToString(v), gStr(c, "string"); got != want {
			t.Errorf("String(%s) = %q, want %q", src, got, want)
		}
		got, want := jsToNumber(v), gNum(jsGet(c, "number"))
		if !(got == want || (math.IsNaN(got) && math.IsNaN(want))) {
			t.Errorf("Number(%s) = %v, want %v", src, got, want)
		}
		if got, want := jsTruthy(v), gBool(c, "truthy"); got != want {
			t.Errorf("Boolean(%s) = %v, want %v", src, got, want)
		}
		if got, want := jsToUint32(jsToNumber(v)), gU32(c, "uint32"); got != want {
			t.Errorf("Number(%s) >>> 0 = %d, want %d", src, got, want)
		}
	}
	for _, c := range gArr(t, g, "parseInts") {
		got, want := jsParseInt10(gStr(c, "in")), gNum(jsGet(c, "out"))
		if !(got == want || (math.IsNaN(got) && math.IsNaN(want))) {
			t.Errorf("parseInt(%q) = %v, want %v", gStr(c, "in"), got, want)
		}
	}
}

// Stringify(ParseJSON(text)) equals JSON.stringify(JSON.parse(text)): JS
// property order (integer keys first), number formatting and string escapes.
func TestStringifyRoundTripGolden(t *testing.T) {
	g := loadGolden(t, "call_event_golden.json")
	for _, c := range gArr(t, g, "roundTrips") {
		v, err := ParseJSON([]byte(gStr(c, "text")))
		if err != nil {
			t.Fatalf("%s: %v", gStr(c, "text"), err)
		}
		if got, want := Stringify(v), gStr(c, "json"); got != want {
			t.Errorf("round trip of %s\n got %s\nwant %s", gStr(c, "text"), got, want)
		}
	}
}

func TestJSONObject(t *testing.T) {
	o := NewJSONObject("b", 1, "a", "x")
	o.Set("10", true).Set("2", nil).Set("b", 2)
	if got := o.String(); got != `{"2":null,"10":true,"b":2,"a":"x"}` {
		t.Errorf("order: %s", got)
	}
	if o.Len() != 4 || !o.Has("2") || o.Has("zz") || o.GetString("a") != "x" || o.GetString("b") != "" {
		t.Errorf("accessors: %s", o)
	}
	clone := o.Clone()
	clone.Delete("a")
	clone.Delete("missing")
	if o.Len() != 4 || clone.Len() != 3 || clone.Has("a") {
		t.Errorf("clone/delete: %s / %s", o, clone)
	}

	var nilObj *JSONObject
	if nilObj.Len() != 0 || nilObj.Has("a") || nilObj.Keys() != nil || nilObj.GetObject("a") != nil || nilObj.Clone().Len() != 0 {
		t.Error("nil object is not an empty object")
	}
	if got := Stringify(nilObj); got != "null" {
		t.Errorf("Stringify(nil object) = %s", got)
	}

	// undefined properties are dropped, like JSON.stringify.
	withUndef := NewJSONObject("a", jsUndefined, "b", []any{jsUndefined, 1})
	if got := withUndef.String(); got != `{"b":[null,1]}` {
		t.Errorf("undefined handling: %s", got)
	}

	// encoding/json interop in both directions.
	raw, err := json.Marshal(map[string]any{"wrapped": NewJSONObject("z", 1, "y", "<&>")})
	if err != nil || string(raw) != `{"wrapped":{"z":1,"y":"\u003c\u0026\u003e"}}` {
		t.Errorf("json.Marshal: %s %v", raw, err)
	}
	var back JSONObject
	if err := json.Unmarshal([]byte(`{"k":{"n":[1,"s"]}}`), &back); err != nil || back.GetObject("k").String() != `{"n":[1,"s"]}` {
		t.Errorf("json.Unmarshal: %s %v", back.String(), err)
	}
	if err := json.Unmarshal([]byte(`[1]`), &back); err == nil {
		t.Error("array accepted as an object")
	}
	for _, bad := range []string{"", "{", `{"a":1}x`, "{'a':1}", "undefined"} {
		if _, err := ParseJSON([]byte(bad)); err == nil {
			t.Errorf("ParseJSON(%q) succeeded", bad)
		}
	}
	if _, err := ParseJSONObject([]byte("null")); err == nil {
		t.Error("ParseJSONObject(null) succeeded")
	}
}

func TestCallEventObject(t *testing.T) {
	ev := CallEvent{Type: CallEventTypeRequest, Act: "request", ActType: "voip"}
	if got := ev.Object().String(); got != `{"type":"request","act":"request","act_type":"voip","data":{}}` {
		t.Errorf("Object() = %s", got)
	}
}
