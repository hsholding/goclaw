package callengine

// Call events and the incoming-call parser.
//
// The controller needs two things that live outside the four call-engine
// files it is ported from, so they are ported here:
//
//   - models/CallEvent.js: CallEventType, CallEvent, initializeCallEvent
//   - ZaloRtcSession.js (top of the file only): parseIncomingCallEvent and its
//     private helpers parseEndpoint, safeJsonParseRecord, safeJsonParseArray,
//     extractSrtpConfigFromSource
//
// JS name -> Go name
//
//	CallEventType (enum)            -> CallEventType + CallEventType<Member>
//	CallEvent                       -> CallEvent
//	initializeCallEvent             -> InitializeCallEvent
//	CallType (enum, sendVoiceCall)  -> CallTypeAudio / CallTypeVideo / CallTypeGroupAudio / CallTypeGroupVideo
//	GroupCallPartnerInfo            -> GroupCallPartnerInfo
//	ParsedIncomingCallInfo          -> ParsedIncomingCallInfo
//	parseIncomingCallEvent          -> ParseIncomingCallEvent
//	(private) parseEndpoint         -> parseEndpoint
//	(private) safeJsonParseRecord   -> safeJSONParseRecord
//	(private) safeJsonParseArray    -> safeJSONParseArray
//	(private) extractSrtpConfigFromSource -> extractSrtpConfigFromSource

import (
	"math"
	"reflect"
	"strings"
	"unicode/utf16"
)

// zca-js CallType enum (same values as protocol.CallType*).
const (
	CallTypeAudio      = 1
	CallTypeVideo      = 3
	CallTypeGroupAudio = 5
	CallTypeGroupVideo = 6
)

// CallEventType classifies a `call_event` by its `act`.
type CallEventType string

const (
	CallEventTypeRequest              CallEventType = "request"
	CallEventTypeAnswer               CallEventType = "answer"
	CallEventTypeAnswerAck            CallEventType = "answer_ack"
	CallEventTypeCancel               CallEventType = "cancel"
	CallEventTypeEnd                  CallEventType = "end"
	CallEventTypeRingRing             CallEventType = "ringring"
	CallEventTypeOnOffCamera          CallEventType = "onoff_camera"
	CallEventTypeMuteAudio            CallEventType = "mute_audio"
	CallEventTypeAudioToVideo         CallEventType = "audio_to_video"
	CallEventTypeShareScreen          CallEventType = "share_screen"
	CallEventTypeGroupRequest         CallEventType = "group_request"
	CallEventTypeGroupRingRing        CallEventType = "group_ring_ring"
	CallEventTypeGroupAnswer          CallEventType = "group_answer"
	CallEventTypeGroupAnswerAck       CallEventType = "group_answer_ack"
	CallEventTypeGroupCancel          CallEventType = "group_cancel"
	CallEventTypeGroupEnd             CallEventType = "group_end_call"
	CallEventTypeGroupAddUser         CallEventType = "group_add_user"
	CallEventTypeGroupJoin            CallEventType = "group_join_call"
	CallEventTypeGroupNotify          CallEventType = "group_notify"
	CallEventTypeGroupBroadcast       CallEventType = "group_broadcast"
	CallEventTypeGroupBroadcastConfig CallEventType = "group_broadcast_config"
	CallEventTypeUnknown              CallEventType = "unknown"
)

// CallEvent is a call signalling event received on the Zalo WebSocket
// (zca-js listener event "call_event").
type CallEvent struct {
	Type    CallEventType
	Act     string      // raw `act` of the frame, e.g. "request", "ringring", "group_request"
	ActType string      // raw `act_type`, usually "voip"
	Data    *JSONObject // the frame's data object (enriched by InitializeCallEvent)
}

// Object returns the event as the generic object the JS code passes around:
// {type, act, act_type, data}. This is the value to hand to
// ParseIncomingCallEvent and to the RtcSession / controller methods that take
// a raw call event.
func (e CallEvent) Object() *JSONObject {
	data := e.Data
	if data == nil {
		data = NewJSONObject()
	}
	return NewJSONObject("type", string(e.Type), "act", e.Act, "act_type", e.ActType, "data", data)
}

// jsNum boxes a JS number: integral values become int64 (so they print
// without an exponent), the rest stay float64.
func jsNum(f float64) any {
	if !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f) && math.Abs(f) < 1<<63 {
		return int64(f)
	}
	return f
}

// InitializeCallEvent builds a CallEvent from a raw WebSocket frame: it maps
// `act` to a CallEventType and copies `data`, filling in `callId` (from
// call_id / id / params.callId ...) and `callerId` (from uidN / uidFrom /
// fromId ...) when they are missing. `data.params` may be a JSON string or an
// object.
func InitializeCallEvent(data *JSONObject, act, actType string) CallEvent {
	typ := CallEventTypeUnknown
	switch act {
	case "request":
		typ = CallEventTypeRequest
	case "answer":
		typ = CallEventTypeAnswer
	case "answer_ack", "answerack":
		typ = CallEventTypeAnswerAck
	case "cancel":
		typ = CallEventTypeCancel
	case "end", "endcall", "end_call":
		typ = CallEventTypeEnd
	case "ringring", "ring_ring":
		typ = CallEventTypeRingRing
	case "onoff_camera":
		typ = CallEventTypeOnOffCamera
	case "mute_audio":
		typ = CallEventTypeMuteAudio
	case "audio_to_video":
		typ = CallEventTypeAudioToVideo
	case "share_screen", "group_sharescreen":
		typ = CallEventTypeShareScreen
	case "group_request":
		typ = CallEventTypeGroupRequest
	case "group_ring_ring", "group_ringring":
		typ = CallEventTypeGroupRingRing
	case "group_answer":
		typ = CallEventTypeGroupAnswer
	case "group_answer_ack", "group_answerack":
		typ = CallEventTypeGroupAnswerAck
	case "group_cancel":
		typ = CallEventTypeGroupCancel
	case "group_end_call", "group_endcall", "group_end":
		typ = CallEventTypeGroupEnd
	case "group_add_user":
		typ = CallEventTypeGroupAddUser
	case "group_join_call", "group_join":
		typ = CallEventTypeGroupJoin
	case "group_notify":
		typ = CallEventTypeGroupNotify
	case "group_broadcast":
		typ = CallEventTypeGroupBroadcast
	case "group_broadcast_config":
		typ = CallEventTypeGroupBroadcastConfig
	}

	enriched := data.Clone()
	var parsedParams any = jsUndefined
	params := jsGet(enriched, "params")
	if s, ok := jsIsString(params); ok {
		if p, err := ParseJSON([]byte(s)); err == nil && p != nil {
			if _, isObj := p.(*JSONObject); isObj {
				parsedParams = p
			}
		}
	} else if o, ok := params.(*JSONObject); ok && o != nil {
		parsedParams = o
	}
	if jsIsUndefined(jsGet(enriched, "callId")) {
		extracted := jsToNumber(jsCoalesce(
			jsGet(enriched, "call_id"),
			jsGet(enriched, "id"),
			jsGet(parsedParams, "callId"),
			jsGet(parsedParams, "call_id"),
			jsGet(parsedParams, "id"),
			0,
		))
		if extracted > 0 {
			enriched.Set("callId", jsNum(extracted))
		}
	}
	if jsIsUndefined(jsGet(enriched, "callerId")) {
		extracted := jsCoalesce(
			jsGet(enriched, "uidN"),
			jsGet(parsedParams, "uidN"),
			jsGet(enriched, "uidFrom"),
			jsGet(enriched, "fromId"),
			jsGet(parsedParams, "uidFrom"),
		)
		if !jsIsUndefined(extracted) {
			enriched.Set("callerId", jsToString(extracted))
		}
	}
	return CallEvent{Type: typ, Act: act, ActType: actType, Data: enriched}
}

// GroupCallPartnerInfo describes one member of a group call.
type GroupCallPartnerInfo struct {
	ID     string  // Zalo UID (19-digit "noise" ID) when known, else the VoIP ID as text
	UserID *uint32 // 32-bit VoIP ID (also the member's SSRC), nil when unknown
	Name   string
	Avatar string
	// State is the member's call state (ZCallGroupInfo::_processUpdatePing @
	// 0x10012b2cc: 1 invited, 2 ringing, 3 answered / in call, 4 timeout /
	// left); nil when unknown. A non-integral JS value is truncated.
	State *int
	// Extra holds the source object's properties (the JS type has an index
	// signature and spreads the server object into the entry). May be nil.
	Extra *JSONObject
}

// Object returns the entry as JS builds it:
// {...extra, id, userId?, state?, name, avatar}.
func (p GroupCallPartnerInfo) Object() *JSONObject {
	o := p.Extra.Clone()
	o.Set("id", p.ID)
	if p.UserID != nil {
		o.Set("userId", *p.UserID)
	}
	if p.State != nil {
		o.Set("state", *p.State)
	}
	o.Set("name", p.Name)
	o.Set("avatar", p.Avatar)
	return o
}

// ParsedIncomingCallInfo is the decoded form of an incoming call event
// (`act: "request"` 1-1 or `act: "group_request"`).
type ParsedIncomingCallInfo struct {
	CallID       int64
	CallerID     string
	CallerName   string
	CallerAvatar string
	// FromUid32 / ToUid32 are the header UIDs to use as the callee
	// (ZCallInfo::_prepareCallConfig @ 0x1000cd5c4): the local UID is uidTo
	// (or receiverId), the partner UID is the 32-bit group ID for a group call
	// or uidFrom / fromId for a 1-1 call.
	FromUid32       uint32
	ToUid32         uint32
	ReceiverID      *int64 // local 32-bit VoIP ID announced by the event, nil when absent
	SessID          string
	CallType        int // CallTypeAudio / Video / GroupAudio / GroupVideo
	IsVideo         bool
	IsGroupCall     bool
	GroupID         string  // "" for a 1-1 call
	InternalGroupID *string // nil for a 1-1 call
	GroupName       string
	GroupAvatar     string
	HostCall        string
	Partners        []string // PartnerInfo IDs
	PartnerInfo     []GroupCallPartnerInfo
	RtpAddress      string // "host:port"
	RtpHost         string
	RtpPort         int
	RtcpAddress     string
	RtcpHost        string
	RtcpPort        int
	Codec           string
	SrtpKey         string  // "" = none
	SrtpMode        *int    // nil = not announced
	ZrtpKey         *string // nil = not announced
	ExtendData      *JSONObject
	RawEvent        *JSONObject
}

// parseEndpoint splits "host:port". "" gives host 127.0.0.1 and port 0.
func parseEndpoint(addr string) (address, host string, port int) {
	if addr == "" {
		return "", "127.0.0.1", 0
	}
	idx := strings.LastIndex(addr, ":")
	if idx == -1 {
		return addr, addr, 0
	}
	p := jsParseInt10(addr[idx+1:])
	if math.IsNaN(p) {
		p = 0
	}
	return addr, addr[:idx], jsToInt(p)
}

// safeJSONParseRecord returns value when it is an object, the parsed object
// when it is a JSON string of an object, and an empty object otherwise.
func safeJSONParseRecord(value any) *JSONObject {
	if !jsTruthy(value) {
		return NewJSONObject()
	}
	if o, ok := value.(*JSONObject); ok {
		return o
	}
	if s, ok := value.(string); ok {
		if parsed, err := ParseJSON([]byte(s)); err == nil {
			if o, ok := parsed.(*JSONObject); ok && o != nil {
				return o
			}
		}
	}
	return NewJSONObject()
}

// safeJSONParseArray is safeJSONParseRecord for arrays.
func safeJSONParseArray(value any) []any {
	if !jsTruthy(value) {
		return []any{}
	}
	if arr, ok := value.([]any); ok {
		return arr
	}
	if s, ok := value.(string); ok {
		if parsed, err := ParseJSON([]byte(s)); err == nil {
			if arr, ok := parsed.([]any); ok {
				return arr
			}
		}
	}
	return []any{}
}

// extractedSrtpConfig is the result of extractSrtpConfigFromSource. OK is
// false when no key was found (JS returns {}).
type extractedSrtpConfig struct {
	OK           bool
	SrtpKey      string
	SrtpMode     int
	SrtpNoSeq    bool // video stream uses zero-seq (NULL_AUTH) mode
	AudSrtpNoSeq bool // audio stream uses zero-seq mode
}

// extractSrtpConfigFromSource looks for an SRTP master key (a string of at
// least 40 characters under enc.key / enc.srtpKey / srtpKey / masterKey /
// encKey) in every nesting level a Zalo call response or event may use
// (callSetting, zrtcConfig, extendData, params, data, inner data, top level).
// rawSource is an object or a JSON string.
func extractSrtpConfigFromSource(rawSource any) extractedSrtpConfig {
	topObj := safeJSONParseRecord(rawSource)
	dataObj := NewJSONObject()
	if v := jsGet(topObj, "data"); !jsIsUndefined(v) {
		dataObj = safeJSONParseRecord(v)
	}
	paramsObj := NewJSONObject()
	if v := jsGet(topObj, "params"); !jsIsUndefined(v) {
		paramsObj = safeJSONParseRecord(v)
	} else if v := jsGet(dataObj, "params"); !jsIsUndefined(v) {
		paramsObj = safeJSONParseRecord(v)
	}
	innerDataObj := NewJSONObject()
	if v := jsGet(paramsObj, "data"); !jsIsUndefined(v) {
		innerDataObj = safeJSONParseRecord(v)
	} else if v := jsGet(dataObj, "data"); !jsIsUndefined(v) {
		innerDataObj = safeJSONParseRecord(v)
	}
	extendObj := safeJSONParseRecord(jsCoalesce(
		jsGet(paramsObj, "extendData"), jsGet(dataObj, "extendData"),
		jsGet(topObj, "extendData"), jsGet(innerDataObj, "extendData")))
	callSettingObj := safeJSONParseRecord(jsCoalesce(
		jsGet(paramsObj, "callSetting"), jsGet(dataObj, "callSetting"),
		jsGet(topObj, "callSetting"), jsGet(innerDataObj, "callSetting")))
	zrtcConfigObj := safeJSONParseRecord(jsCoalesce(
		jsGet(callSettingObj, "zrtcConfig"), jsGet(paramsObj, "zrtcConfig"),
		jsGet(dataObj, "zrtcConfig"), jsGet(topObj, "zrtcConfig"), jsGet(extendObj, "zrtcConfig")))

	for _, obj := range []*JSONObject{callSettingObj, zrtcConfigObj, extendObj, paramsObj, dataObj, innerDataObj, topObj} {
		encObj := safeJSONParseRecord(jsCoalesce(jsGet(obj, "enc"), jsGet(obj, "srtp"), jsGet(obj, "encryption")))
		candidateKey := ""
		for _, c := range []any{
			jsGet(encObj, "key"), jsGet(encObj, "srtpKey"),
			jsGet(obj, "srtpKey"), jsGet(obj, "masterKey"), jsGet(obj, "encKey"),
		} {
			if s, ok := c.(string); ok && s != "" {
				candidateKey = s
				break
			}
		}
		if jsLen(candidateKey) < 40 {
			continue
		}
		vidNoSeqVal := jsCoalesce(jsGet(encObj, "noSeq"), jsGet(encObj, "srtpNoSeq"),
			jsGet(obj, "srtpNoSeq"), jsGet(obj, "vidSrtpNoSeq"), jsGet(callSettingObj, "srtpNoSeq"))
		audNoSeqVal := jsCoalesce(jsGet(encObj, "audSrtpNoSeq"), jsGet(obj, "audSrtpNoSeq"),
			jsGet(callSettingObj, "audSrtpNoSeq"))
		vidNoSeq := true
		if !jsIsUndefined(vidNoSeqVal) {
			vidNoSeq = jsTruthy(jsToNumber(vidNoSeqVal))
		}
		audNoSeq := vidNoSeq
		if !jsIsUndefined(audNoSeqVal) {
			audNoSeq = jsTruthy(jsToNumber(audNoSeqVal))
		}
		modeVal := jsCoalesce(jsGet(encObj, "enable"), jsGet(encObj, "mode"),
			jsGet(obj, "srtpMode"), jsGet(callSettingObj, "srtpMode"))
		mode := 1
		if !jsIsUndefined(modeVal) {
			mode = jsToInt(jsToNumber(modeVal))
		}
		return extractedSrtpConfig{OK: true, SrtpKey: candidateKey, SrtpMode: mode, SrtpNoSeq: vidNoSeq, AudSrtpNoSeq: audNoSeq}
	}
	return extractedSrtpConfig{}
}

// jsLen is the JS string length (UTF-16 code units).
func jsLen(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return len(utf16.Encode([]rune(s)))
		}
	}
	return len(s)
}

// jsStrictEqual is `a === b` for dynamic JSON values.
func jsStrictEqual(a, b any) bool {
	if jsIsUndefined(a) || jsIsUndefined(b) {
		return jsIsUndefined(a) && jsIsUndefined(b)
	}
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch at := a.(type) {
	case *JSONObject:
		bt, ok := b.(*JSONObject)
		return ok && at == bt
	case []any:
		bt, ok := b.([]any)
		return ok && len(at) == len(bt) && reflect.ValueOf(at).Pointer() == reflect.ValueOf(bt).Pointer()
	case string:
		bt, ok := b.(string)
		return ok && at == bt
	case bool:
		bt, ok := b.(bool)
		return ok && at == bt
	}
	if jsIsNumber(a) && jsIsNumber(b) {
		return jsToNumber(a) == jsToNumber(b)
	}
	return false
}

// noiseIDMap is an insertion-ordered map noise ID (Zalo UID) -> VoIP ID,
// like the JS Map the parser iterates.
type noiseIDMap struct {
	keys []string
	vals map[string]uint32
}

func (m *noiseIDMap) set(k string, v uint32) {
	if m.vals == nil {
		m.vals = map[string]uint32{}
	}
	if _, ok := m.vals[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.vals[k] = v
}

func (m *noiseIDMap) get(k string) (uint32, bool) {
	v, ok := m.vals[k]
	return v, ok
}

func inUint32Range(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 && f <= 0xffffffff
}

func isFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// ParseIncomingCallEvent decodes an incoming call event (`act: "request"` 1-1
// or `act: "group_request"`), matching
// zrtc_call::ZMessageDeserializer::_parseActRequest (0x10001c824),
// _parseActRequestDetail (0x10001dfa0), _parseActRequestGroup (0x10001ffc4)
// and ZCallInfo::_prepareCallConfig (0x1000cd588).
//
// callEvent is either a whole event ({type, act, act_type, data}; see
// CallEvent.Object) or just its data object. localUID is the logged-in user's
// Zalo UID ("" when unknown); it is used to resolve the local VoIP ID through
// `mapNoiseId` and to drop the local user from the partner list.
//
// The server uses two ID spaces: 19-digit Zalo UIDs ("noise IDs") and 32-bit
// VoIP IDs. `mapNoiseId` maps between them, in either direction depending on
// the event, and the parser normalises both directions.
//
// Differences from JS: numeric results are fixed-width (CallID int64 with NaN
// as 0, FromUid32 / ToUid32 reduced modulo 2^32), and a non-object `data`
// (array) is treated as an empty object.
func ParseIncomingCallEvent(callEvent *JSONObject, localUID string) *ParsedIncomingCallInfo {
	if callEvent == nil {
		callEvent = NewJSONObject()
	}
	rawData := callEvent
	if callEvent.Has("data") {
		switch d := jsGet(callEvent, "data").(type) {
		case *JSONObject:
			if d != nil {
				rawData = d
			}
		case []any:
			rawData = NewJSONObject()
		}
	}
	g := jsGet
	var act string
	if s, ok := jsIsString(g(callEvent, "act")); ok && callEvent.Has("act") {
		act = s
	} else {
		act = jsToString(jsCoalesce(g(rawData, "act"), ""))
	}

	parsedParams := rawData
	if v := g(rawData, "params"); !jsIsUndefined(v) {
		parsedParams = safeJSONParseRecord(v)
	} else if v := g(rawData, "data"); !jsIsUndefined(v) {
		parsedParams = safeJSONParseRecord(v)
	}
	extendRaw := parsedParams
	if v := g(parsedParams, "extendData"); !jsIsUndefined(v) {
		extendRaw = safeJSONParseRecord(v)
	} else if v := g(rawData, "extendData"); !jsIsUndefined(v) {
		extendRaw = safeJSONParseRecord(v)
	}
	innerData := NewJSONObject()
	if v := g(parsedParams, "data"); !jsIsUndefined(v) && !jsStrictEqual(v, g(rawData, "data")) {
		innerData = safeJSONParseRecord(v)
	}
	callSetting := safeJSONParseRecord(jsCoalesce(g(rawData, "callSetting"), g(parsedParams, "callSetting"), g(innerData, "callSetting")))

	rawDataCallType := jsToNumber(g(rawData, "callType"))
	isGroupCall := strings.HasPrefix(act, "group_") ||
		jsTruthy(g(rawData, "groupId")) ||
		jsTruthy(g(rawData, "groupNoiseId")) ||
		jsTruthy(g(rawData, "hostCall")) ||
		jsTruthy(g(parsedParams, "hostCall")) ||
		jsTruthy(g(innerData, "hostCall")) ||
		jsTruthy(g(innerData, "groupId")) ||
		rawDataCallType == CallTypeGroupAudio ||
		rawDataCallType == CallTypeGroupVideo

	callID := jsToNumber(jsCoalesce(
		g(rawData, "callId"), g(rawData, "call_id"), g(rawData, "id"),
		g(parsedParams, "callId"), g(parsedParams, "call_id"), g(parsedParams, "id"),
		g(extendRaw, "callId"), g(extendRaw, "id"), 0))

	// mapNoiseId: {noiseId: voipId} or {voipId: noiseId}.
	mapNoiseID := safeJSONParseRecord(jsCoalesce(
		g(rawData, "mapNoiseId"), g(parsedParams, "mapNoiseId"), g(innerData, "mapNoiseId"), g(extendRaw, "mapNoiseId")))
	forward := &noiseIDMap{}       // noise ID -> VoIP ID
	reverse := map[uint32]string{} // VoIP ID -> noise ID
	for _, key := range mapNoiseID.Keys() {
		val, _ := mapNoiseID.Get(key)
		numVal := jsToNumber(val)
		numKey := jsToNumber(key)
		valStr, valIsString := jsIsString(val)
		switch {
		case inUint32Range(numVal) && (jsLen(key) > 10 || math.IsNaN(numKey) || numKey > 0xffffffff):
			voipID := jsToUint32(numVal)
			forward.set(key, voipID)
			reverse[voipID] = key
		case inUint32Range(numKey) && valIsString:
			voipID := jsToUint32(numKey)
			forward.set(valStr, voipID)
			reverse[voipID] = valStr
		case isFinite(numVal) && numVal > 0:
			voipID := jsToUint32(numVal)
			forward.set(key, voipID)
			reverse[voipID] = key
		}
	}

	rawCallerID := jsToString(jsCoalesce(
		g(rawData, "uidN"), g(rawData, "callerId"), g(parsedParams, "uidN"), g(parsedParams, "callerId"),
		g(rawData, "uidFrom"), g(rawData, "fromId"), g(parsedParams, "uidFrom"), g(parsedParams, "fromId"),
		g(rawData, "hostCall"), g(parsedParams, "hostCall"), g(innerData, "hostCall"), ""))
	callerID := rawCallerID
	if n := jsToNumber(rawCallerID); inUint32Range(n) {
		if mapped, ok := reverse[jsToUint32(n)]; ok {
			callerID = mapped
		}
	}
	hostCall := jsToString(jsCoalesce(
		g(rawData, "hostCall"), g(parsedParams, "hostCall"), g(innerData, "hostCall"),
		g(rawData, "groupNoiseId"), g(rawData, "groupId"), rawCallerID))
	groupID := ""
	var internalGroupID *string
	if isGroupCall {
		groupID = jsToString(jsCoalesce(
			g(rawData, "groupNoiseId"), g(innerData, "groupId"), g(rawData, "groupId"), g(parsedParams, "groupId"), hostCall))
		internalGroupID = Ptr(jsToString(jsCoalesce(
			g(rawData, "groupId"), g(parsedParams, "groupId"), g(innerData, "groupId"), groupID)))
	}
	hostCallNum := jsToNumber(hostCall)
	if isGroupCall && callerID != "" && jsLen(callerID) > 10 && callerID != groupID && inUint32Range(hostCallNum) {
		if _, has := forward.get(callerID); !has {
			forward.set(callerID, jsToUint32(hostCallNum))
			reverse[jsToUint32(hostCallNum)] = callerID
		}
	}

	var mappedLocalVoipID any = jsUndefined
	if localUID != "" {
		if v, ok := forward.get(localUID); ok {
			mappedLocalVoipID = v
		}
	}
	rawReceiverID := jsToNumber(jsCoalesce(
		g(rawData, "receiverId"), g(parsedParams, "receiverId"), g(rawData, "uidTo"), g(parsedParams, "uidTo"), mappedLocalVoipID, 0))
	var receiverID *int64
	if rawReceiverID > 0 {
		receiverID = Ptr(jsToInt64(rawReceiverID))
	}
	groupName := jsToString(jsCoalesce(g(rawData, "groupName"), g(parsedParams, "groupName"), g(innerData, "groupName"), ""))
	groupAvatar := jsToString(jsCoalesce(g(rawData, "groupAvatar"), g(parsedParams, "groupAvatar"), g(innerData, "groupAvatar"), ""))
	callerName := jsToString(jsCoalesce(
		g(parsedParams, "Dname"), g(rawData, "Dname"), g(parsedParams, "callerName"), g(rawData, "callerName"),
		g(parsedParams, "name"), g(rawData, "name"), groupName))
	callerAvatar := jsToString(jsCoalesce(
		g(parsedParams, "avatar"), g(rawData, "avatar"), g(parsedParams, "callerAvatar"), g(rawData, "callerAvatar"), groupAvatar))

	// As the callee (ZCallInfo::_prepareCallConfig @ 0x1000cd5c4):
	// localUid32 = uidTo (or receiverId); partnerUid32 = the 32-bit group ID
	// (group call) or uidFrom / fromId (1-1 call).
	var fromUid32 uint32
	if f := jsToNumber(jsCoalesce(
		g(rawData, "uidTo"), g(rawData, "receiverId"), g(parsedParams, "uidTo"), g(parsedParams, "receiverId"), mappedLocalVoipID, 0)); f != 0 && !math.IsNaN(f) {
		fromUid32 = jsToUint32(f)
	} else {
		fromUid32 = UidToUint32(localUID)
	}
	var toUid32 uint32
	groupToCandidate := 0.0
	if isGroupCall {
		groupToCandidate = jsToNumber(*internalGroupID)
	}
	if isGroupCall && inUint32Range(groupToCandidate) {
		toUid32 = jsToUint32(groupToCandidate)
	} else if f := jsToNumber(jsCoalesce(
		g(rawData, "uidFrom"), g(rawData, "fromId"), g(parsedParams, "uidFrom"), g(parsedParams, "fromId"), 0)); f != 0 && !math.IsNaN(f) {
		toUid32 = jsToUint32(f)
	} else if isGroupCall && groupID != "" {
		toUid32 = UidToUint32(groupID)
	} else {
		toUid32 = UidToUint32(callerID)
	}

	// Relay endpoints: explicit address fields, then callSetting.servers /
	// params.servers / data.servers, then extendData.serverAddr, then the
	// extendData.rtp / rtcp [{ip, port}] arrays.
	serversList := safeJSONParseArray(g(callSetting, "servers"))
	if len(serversList) == 0 {
		serversList = safeJSONParseArray(g(parsedParams, "servers"))
	}
	if len(serversList) == 0 {
		serversList = safeJSONParseArray(g(rawData, "servers"))
	}
	firstServersEntry := jsIndex(serversList, 0)
	serverAddrList := safeJSONParseArray(g(extendRaw, "serverAddr"))
	if len(serverAddrList) == 0 {
		serverAddrList = safeJSONParseArray(g(parsedParams, "serverAddr"))
	}
	firstServerAddr := jsIndex(serverAddrList, 0)
	pickArray := func(key string) []any {
		if arr, ok := jsIsArray(g(extendRaw, key)); ok {
			return arr
		}
		if arr, ok := jsIsArray(g(parsedParams, key)); ok {
			return arr
		}
		return nil
	}
	ipPort := func(arr []any) string {
		first := jsIndex(arr, 0)
		ip, port := g(first, "ip"), g(first, "port")
		if jsTruthy(ip) && jsTruthy(port) {
			return jsToString(ip) + ":" + jsToString(port)
		}
		return ""
	}
	rtpAddr := jsToString(jsCoalesce(
		g(rawData, "rtpAddress"), g(rawData, "rtpIP"), g(rawData, "rtpServer"),
		g(parsedParams, "rtpAddress"), g(parsedParams, "rtpIP"), g(parsedParams, "rtpServer"),
		g(firstServersEntry, "rtpaddr"), g(firstServersEntry, "rtp"),
		g(firstServerAddr, "rtp"), g(firstServerAddr, "rtpaddr"),
		ipPort(pickArray("rtp"))))
	rtcpFallback := ipPort(pickArray("rtcp"))
	if rtcpFallback == "" {
		rtcpFallback = rtpAddr
	}
	rtcpAddr := jsToString(jsCoalesce(
		g(rawData, "rtcpAddress"), g(rawData, "rtcpIP"), g(rawData, "rtcpServer"),
		g(parsedParams, "rtcpAddress"), g(parsedParams, "rtcpIP"), g(parsedParams, "rtcpServer"),
		g(firstServersEntry, "rtcpaddr"), g(firstServersEntry, "rtcp"),
		g(firstServerAddr, "rtcp"), g(firstServerAddr, "rtcpaddr"),
		rtcpFallback))
	rtpAddress, rtpHost, rtpPort := parseEndpoint(rtpAddr)
	if rtcpAddr == "" {
		rtcpAddr = rtpAddr
	}
	rtcpAddress, rtcpHost, rtcpPort := parseEndpoint(rtcpAddr)

	rawCallType := jsToNumber(jsCoalesce(g(extendRaw, "callType"), g(parsedParams, "callType"), g(rawData, "callType"), 0))
	isVideo := rawCallType == 1 || rawCallType == CallTypeVideo || rawCallType == CallTypeGroupVideo || jsTruthy(g(extendRaw, "video"))
	callType := CallTypeAudio
	switch {
	case isGroupCall && isVideo:
		callType = CallTypeGroupVideo
	case isGroupCall:
		callType = CallTypeGroupAudio
	case isVideo:
		callType = CallTypeVideo
	}

	var defaultSessID string
	if isGroupCall {
		host := hostCall
		if host == "" {
			host = callerID
		}
		defaultSessID = host + "_" + jsNumberString(callID) + "_501"
	} else {
		defaultSessID = callerID + "_" + jsNumberString(callID) + "_401"
	}
	sessID := jsToString(jsCoalesce(
		g(rawData, "session"), g(rawData, "sessId"), g(callSetting, "session"),
		g(parsedParams, "sessId"), g(parsedParams, "session"), g(extendRaw, "sessId"), defaultSessID))

	// Partner list: partnerInfo / partners (arrays or a JSON array string) or
	// the noiseId list of the inner data.
	rawPartnersSource := jsCoalesce(
		g(rawData, "partnerInfo"), g(parsedParams, "partnerInfo"), g(rawData, "partners"), g(parsedParams, "partners"),
		g(innerData, "noiseId"), g(extendRaw, "noiseId"))
	var rawPartners []any
	if arr, ok := jsIsArray(rawPartnersSource); ok {
		rawPartners = arr
	} else if s, ok := jsIsString(rawPartnersSource); ok && strings.HasPrefix(jsTrim(s), "[") {
		if parsed, err := ParseJSON([]byte(s)); err == nil {
			if arr, ok := parsed.([]any); ok {
				rawPartners = arr
			}
		}
	}
	partnerInfo := []GroupCallPartnerInfo{}
	for _, p := range rawPartners {
		_, pIsString := p.(string)
		if pIsString || jsIsNumber(p) {
			rawStr := jsTrim(jsToString(p))
			if rawStr == "" {
				continue
			}
			numVal := jsToNumber(rawStr)
			id := rawStr
			mappedFromVoip := false
			if inUint32Range(numVal) {
				if mapped, ok := reverse[jsToUint32(numVal)]; ok {
					id, mappedFromVoip = mapped, true
				}
			}
			entry := GroupCallPartnerInfo{ID: id}
			if v, ok := forward.get(id); ok {
				entry.UserID = Ptr(v)
			} else if mappedFromVoip {
				entry.UserID = Ptr(jsToUint32(numVal))
			}
			partnerInfo = append(partnerInfo, entry)
			continue
		}
		obj, isObj := p.(*JSONObject)
		if !isObj || obj == nil {
			continue
		}
		objUserID, objID := g(obj, "userId"), g(obj, "id")
		rawIDNum := jsToNumber(jsCoalesce(objUserID, objID))
		var candidateVoipID *uint32
		switch {
		case !jsIsUndefined(objUserID) && isFinite(jsToNumber(objUserID)) && jsToNumber(objUserID) > 0:
			candidateVoipID = Ptr(jsToUint32(jsToNumber(objUserID)))
		case jsIsNumber(objID) && inUint32Range(jsToNumber(objID)):
			candidateVoipID = Ptr(jsToUint32(jsToNumber(objID)))
		case inUint32Range(rawIDNum):
			if _, ok := reverse[jsToUint32(rawIDNum)]; ok {
				candidateVoipID = Ptr(jsToUint32(rawIDNum))
			}
		}
		var mappedNoiseID any = jsUndefined
		if candidateVoipID != nil {
			if mapped, ok := reverse[*candidateVoipID]; ok {
				mappedNoiseID = mapped
			}
		}
		var rawStrID any = jsUndefined
		if s, ok := jsIsString(g(obj, "uid")); ok {
			rawStrID = s
		} else if s, ok := jsIsString(g(obj, "noiseId")); ok {
			rawStrID = s
		} else if s, ok := jsIsString(objID); ok && (jsLen(s) > 10 || jsIsUndefined(mappedNoiseID)) {
			rawStrID = s
		}
		id := jsTrim(jsToString(jsCoalesce(rawStrID, mappedNoiseID, objID, objUserID, "")))
		if id == "" {
			continue
		}
		entry := GroupCallPartnerInfo{
			ID:     id,
			UserID: candidateVoipID,
			Name:   jsToString(jsCoalesce(g(obj, "name"), g(obj, "dName"), g(obj, "Dname"), g(obj, "displayName"), "")),
			Avatar: jsToString(jsCoalesce(g(obj, "avatar"), g(obj, "zpw_avatar"), "")),
			Extra:  obj,
		}
		if entry.UserID == nil {
			if v, ok := forward.get(id); ok {
				entry.UserID = Ptr(v)
			}
		}
		rawState := jsCoalesce(g(obj, "state"), g(obj, "callstate"), g(obj, "callState"))
		if !jsIsUndefined(rawState) && isFinite(jsToNumber(rawState)) {
			entry.State = Ptr(jsToInt(jsToNumber(rawState)))
		}
		partnerInfo = append(partnerInfo, entry)
	}

	normalizedLocalUID := jsTrim(localUID)
	if isGroupCall {
		// Add every mapped member the event did not list (except ourselves);
		// the caller is already in the call (state 2).
		for _, noiseUID := range forward.keys {
			voipUID := forward.vals[noiseUID]
			if normalizedLocalUID != "" && noiseUID == normalizedLocalUID {
				continue
			}
			if receiverID != nil && int64(voipUID) == *receiverID {
				continue
			}
			exists := false
			for _, p := range partnerInfo {
				if p.ID == noiseUID || (p.UserID != nil && *p.UserID == voipUID) {
					exists = true
					break
				}
			}
			if exists {
				continue
			}
			entry := GroupCallPartnerInfo{ID: noiseUID, UserID: Ptr(voipUID)}
			if noiseUID == callerID {
				if callerName != groupName {
					entry.Name = callerName
				}
				if callerAvatar != groupAvatar {
					entry.Avatar = callerAvatar
				}
				entry.State = Ptr(2)
			}
			partnerInfo = append(partnerInfo, entry)
		}
		if normalizedLocalUID != "" {
			kept := partnerInfo[:0]
			for _, item := range partnerInfo {
				isLocal := item.ID == normalizedLocalUID
				if !isLocal && receiverID != nil {
					isLocal = (item.UserID != nil && int64(*item.UserID) == *receiverID) ||
						item.ID == jsNumberString(rawReceiverID)
				}
				if !isLocal {
					kept = append(kept, item)
				}
			}
			partnerInfo = kept
		}
	}
	partners := make([]string, 0, len(partnerInfo))
	for _, p := range partnerInfo {
		partners = append(partners, p.ID)
	}

	codec := DefaultZaloAudioCodec
	if s, ok := jsIsString(g(parsedParams, "codec")); ok && s != "[]" {
		codec = s
	} else if s, ok := jsIsString(g(rawData, "codec")); ok && s != "[]" {
		codec = s
	}

	extractedSrtp := extractSrtpConfigFromSource(callEvent)
	srtpKey := extractedSrtp.SrtpKey
	if s, ok := jsIsString(g(extendRaw, "srtpKey")); ok && jsLen(s) >= 40 {
		srtpKey = s
	}
	var srtpMode *int
	if v := g(extendRaw, "srtpMode"); !jsIsUndefined(v) {
		srtpMode = Ptr(jsToInt(jsToNumber(v)))
	} else if extractedSrtp.OK {
		srtpMode = Ptr(extractedSrtp.SrtpMode)
	}
	var zrtpKey *string
	if s, ok := jsIsString(g(parsedParams, "zrtpKey")); ok {
		zrtpKey = &s
	} else if s, ok := jsIsString(g(extendRaw, "zrtpKey")); ok {
		zrtpKey = &s
	}

	return &ParsedIncomingCallInfo{
		CallID:          jsToInt64(callID),
		CallerID:        callerID,
		CallerName:      callerName,
		CallerAvatar:    callerAvatar,
		FromUid32:       fromUid32,
		ToUid32:         toUid32,
		ReceiverID:      receiverID,
		SessID:          sessID,
		CallType:        callType,
		IsVideo:         isVideo,
		IsGroupCall:     isGroupCall,
		GroupID:         groupID,
		InternalGroupID: internalGroupID,
		GroupName:       groupName,
		GroupAvatar:     groupAvatar,
		HostCall:        hostCall,
		Partners:        partners,
		PartnerInfo:     partnerInfo,
		RtpAddress:      rtpAddress,
		RtpHost:         rtpHost,
		RtpPort:         rtpPort,
		RtcpAddress:     rtcpAddress,
		RtcpHost:        rtcpHost,
		RtcpPort:        rtcpPort,
		Codec:           codec,
		SrtpKey:         srtpKey,
		SrtpMode:        srtpMode,
		ZrtpKey:         zrtpKey,
		ExtendData:      extendRaw,
		RawEvent:        callEvent,
	}
}
