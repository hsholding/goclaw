package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Port of the zca-js `call` domain (@softtynet/zca-js 2.3.12, dist/apis/call).
//
// Every signalling API is a GET on the `voice_call` service with the encrypted
// params in the query string and `zpw_type=24` (VOICECALL_API_TYPE) instead of
// the default 30. The Ant CRM fork (zca-js 3.0.1) has no call APIs, so softty
// is the only source.
//
// The media engine (dist/call-engine: UDP transport, SRTP, ZRTP packet codec,
// H.264) is not ported; only its pure payload builders are (extendData).

func init() {
	register("addUserGroupCall", "call", (*API).AddUserGroupCall)
	register("answerAckVoiceCall", "call", (*API).AnswerAckVoiceCall)
	register("answerGroupCall", "call", (*API).AnswerGroupCall)
	register("answerVoiceCall", "call", (*API).AnswerVoiceCall)
	register("broadcastGroupCallState", "call", (*API).BroadcastGroupCallState)
	register("cancelGroupCall", "call", (*API).CancelGroupCall)
	register("cancelVoiceCall", "call", (*API).CancelVoiceCall)
	register("createController", "call", (*API).CreateController)
	register("createRtcSession", "call", (*API).CreateRtcSession)
	register("endGroupCall", "call", (*API).EndGroupCall)
	register("endVoiceCall", "call", (*API).EndVoiceCall)
	register("finishGroupCall", "call", (*API).FinishGroupCall)
	register("getGroupCallState", "call", (*API).GetGroupCallState)
	register("holdVoiceCall", "call", (*API).HoldVoiceCall)
	register("joinGroupCall", "call", (*API).JoinGroupCall)
	register("logEndVoiceCall", "call", (*API).LogEndVoiceCall)
	register("notifyGroupCall", "call", (*API).NotifyGroupCall)
	register("pingGroupCall", "call", (*API).PingGroupCall)
	register("requestAudioToVideoCall", "call", (*API).RequestAudioToVideoCall)
	register("requestGroupCall", "call", (*API).RequestGroupCall)
	register("requestShareScreenCall", "call", (*API).RequestShareScreenCall)
	register("requestVoiceCall", "call", (*API).RequestVoiceCall)
	register("ringRingGroupCall", "call", (*API).RingRingGroupCall)
	register("ringRingVoiceCall", "call", (*API).RingRingVoiceCall)
	register("sendRequestGroupCall", "call", (*API).SendRequestGroupCall)
	register("sendRequestVoiceCall", "call", (*API).SendRequestVoiceCall)
	register("sendVoiceCall", "call", (*API).SendVoiceCall)
	register("shareScreenGroupCall", "call", (*API).ShareScreenGroupCall)
	register("unholdVoiceCall", "call", (*API).UnholdVoiceCall)
	register("updateCallMediaState", "call", (*API).UpdateCallMediaState)
}

// zca-js CallType enum.
const (
	CallTypeAudio      = 1
	CallTypeVideo      = 3
	CallTypeGroupAudio = 5
	CallTypeGroupVideo = 6
)

// voiceCallAPIType is zca-js VOICECALL_API_TYPE (the `zpw_type` of call signalling).
const voiceCallAPIType = 24

// DefaultZaloAudioCodec is zca-js DEFAULT_ZALO_AUDIO_CODEC.
const DefaultZaloAudioCodec = `[{"dynamicFptime":0,"frmPtime":20,"name":"opus/16000/1","payload":112}]`

// VoipID is an ID that zca-js accepts as `string | number` (hostCall, groupId,
// userId, partners). It decodes from either JSON form and is kept as text.
type VoipID string

// UnmarshalJSON accepts a JSON string or number.
func (v *VoipID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*v = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*v = VoipID(s)
		return nil
	}
	*v = VoipID(b)
	return nil
}

// --- pure helpers ported from sendVoiceCall.js / ZRTPPacketCodec.js ---

// normalizeGroupCallType ports zca-js normalizeGroupCallType:
// GroupVideo(6), Video(3) or 1 -> 1 (group video); anything else -> 0.
func normalizeGroupCallType(callType int) int {
	if callType == CallTypeGroupVideo || callType == CallTypeVideo || callType == 1 {
		return 1
	}
	return 0
}

var callIntRe = regexp.MustCompile(`^-?\d+$`)

// toVoipInt ports zca-js toVoipInt: a decimal string that fits in 32 bits
// becomes a JSON number, a 64-bit Zalo ID stays a string.
//
// Difference from JS: a value given as a JS *number* above 2^32 stays a number
// in JS; here VoipID is text, so it is sent as a string.
func toVoipInt(val string) any {
	trimmed := strings.TrimSpace(val)
	if callIntRe.MatchString(trimmed) {
		if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil && n >= -4294967295 && n <= 4294967295 {
			return json.Number(strconv.FormatInt(n, 10))
		}
	}
	return trimmed
}

// toVoipIntRaw applies toVoipInt to a raw JSON value (number kept, string
// converted, anything else "").
func toVoipIntRaw(raw json.RawMessage) any {
	if s, ok := callRawString(raw); ok {
		return toVoipInt(s)
	}
	if callRawIsNumber(raw) {
		return json.Number(strings.TrimSpace(string(raw)))
	}
	return ""
}

// callObj is a JSON object that keeps insertion order, so stringified payloads
// (`data`, `extendData`) come out with the same key order as JS JSON.stringify.
// set on an existing key keeps its position, like a JS object spread.
type callObj struct {
	keys []string
	vals map[string]any
}

func callNewObj(kv ...any) *callObj {
	o := &callObj{vals: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		o.set(kv[i].(string), kv[i+1])
	}
	return o
}

func (o *callObj) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

// raw returns the value of k as raw JSON, nil when the key is absent.
func (o *callObj) raw(k string) json.RawMessage {
	v, ok := o.vals[k]
	if !ok {
		return nil
	}
	if r, isRaw := v.(json.RawMessage); isRaw {
		return r
	}
	return callMarshal(v)
}

func (o *callObj) has(k string) bool { _, ok := o.vals[k]; return ok }

func (o *callObj) clone() *callObj {
	c := callNewObj()
	c.merge(o)
	return c
}

func (o *callObj) merge(other *callObj) *callObj {
	for _, k := range other.keys {
		o.set(k, other.vals[k])
	}
	return o
}

// MarshalJSON writes the keys in insertion order.
func (o *callObj) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(callMarshal(k))
		buf.WriteByte(':')
		buf.Write(callMarshal(o.vals[k]))
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// callMarshal is JSON.stringify: compact and without Go's HTML escaping.
func callMarshal(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return []byte("null")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func callStringify(v any) string { return string(callMarshal(v)) }

// callParseObj parses a JSON object keeping key order; ok is false when raw is
// not a JSON object.
func callParseObj(raw []byte) (*callObj, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if d, isDelim := tok.(json.Delim); err != nil || !isDelim || d != '{' {
		return nil, false
	}
	o := callNewObj()
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, false
		}
		k, isStr := kt.(string)
		if !isStr {
			return nil, false
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		o.set(k, v)
	}
	if _, err := dec.Token(); err != nil { // closing brace
		return nil, false
	}
	if dec.More() {
		return nil, false
	}
	return o, true
}

// callNullish reports JS `x == null` (undefined or null) for a raw value.
func callNullish(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || string(t) == "null"
}

// callRawString returns the value when raw is a JSON string.
func callRawString(raw json.RawMessage) (string, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(t, &s); err != nil {
		return "", false
	}
	return s, true
}

func callRawIsNumber(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && (t[0] == '-' || (t[0] >= '0' && t[0] <= '9'))
}

// callRawIsObject reports `x && typeof x === "object"`.
func callRawIsObject(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && (t[0] == '{' || t[0] == '[')
}

// callJSString is JS String(x) for a raw scalar: strings unquoted, the rest verbatim.
func callJSString(raw json.RawMessage) string {
	if s, ok := callRawString(raw); ok {
		return s
	}
	return strings.TrimSpace(string(raw))
}

// callCompact is JSON.stringify of a value that already is JSON.
func callCompact(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

// callStrOrJSON resolves a `string | object | undefined` option: a JSON string
// is used verbatim, any other JSON value is stringified. present is false for
// an absent (or null) option.
func callStrOrJSON(raw json.RawMessage) (s string, present bool) {
	if callNullish(raw) {
		return "", false
	}
	if str, ok := callRawString(raw); ok {
		return str, true
	}
	return callCompact(raw), true
}

func callStrOrJSONDefault(raw json.RawMessage, def string) string {
	if s, ok := callStrOrJSON(raw); ok {
		return s
	}
	return def
}

func callPartners(ids []VoipID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(id))
	}
	return out
}

func callIntOr(p *int, def int) int {
	if p != nil {
		return *p
	}
	return def
}

func callFirstID(ids ...VoipID) VoipID {
	for _, id := range ids {
		if id != "" {
			return id
		}
	}
	return ""
}

// callNormalizeRaw is normalizeGroupCallType(raw ?? fallback) for a raw JSON value.
func callNormalizeRaw(raw json.RawMessage, fallback int) int {
	if callNullish(raw) {
		return normalizeGroupCallType(fallback)
	}
	if !callRawIsNumber(raw) {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
	if err != nil {
		return 0
	}
	if f == CallTypeGroupVideo || f == CallTypeVideo || f == 1 {
		return 1
	}
	return 0
}

// ZrtcExtendDataOptions are the inputs of zca-js buildZrtcExtendData.
type ZrtcExtendDataOptions struct {
	RtpAddress  string
	RtcpAddress string
	IsVideo     bool
	PacketMode  *int
	Platform    *int
	SrtpMode    *int
	SrtpKey     string
}

// buildZrtcExtendData ports call-engine/ZRTPPacketCodec.js buildZrtcExtendData
// (the `extendData` of signal 416 / answer 402).
func buildZrtcExtendData(o ZrtcExtendDataOptions) *callObj {
	rtp := o.RtpAddress
	rtcp := o.RtcpAddress
	if rtcp == "" {
		rtcp = rtp
	}
	callType := 0
	if o.IsVideo {
		callType = 1
	}
	ext := callNewObj(
		"callType", callType,
		"fecTP", 0,
		"gccAudio", 0,
		"gccEarlyCall", 0,
		"gccMode", 0,
		"gccSVLR", 0,
		"maxFT", 120,
		"newZrtc", 1,
		"packetMode", callIntOr(o.PacketMode, 2),
		"platform", callIntOr(o.Platform, 2),
		"sP2P", 0,
		"serverAddr", []any{callNewObj(
			"rtcp", rtcp,
			"rtcpIPv6", "::FFFF:"+rtcp,
			"rtp", rtp,
			"rtpIPv6", "::FFFF:"+rtp,
			"tpType", 0,
		)},
		"spTcp", 0,
		"srtcp", 0,
		"srtpMode", callIntOr(o.SrtpMode, 0),
		"supportCallBusy", 0,
		"supportHevcDecode", 0,
		"tpType", 0,
	)
	if o.SrtpKey != "" {
		ext.set("srtpKey", o.SrtpKey)
	}
	ext.set("video", callNewObj("codec", []any{callNewObj("name", "h264", "payload", 97)}))
	return ext
}

type callEndpoint struct {
	host string
	ip   string
	port int
}

// parseCallServerEndpoint ports sendVoiceCall.js parseServerEndpoint ("ip:port").
func parseCallServerEndpoint(addr string) callEndpoint {
	if addr == "" {
		return callEndpoint{host: "", ip: "0.0.0.0", port: 0}
	}
	idx := strings.LastIndex(addr, ":")
	if idx == -1 {
		return callEndpoint{host: addr, ip: addr, port: 0}
	}
	// parseInt(s, 10) || 0: leading digits only.
	digits := strings.TrimSpace(addr[idx+1:])
	end := 0
	for end < len(digits) && digits[end] >= '0' && digits[end] <= '9' {
		end++
	}
	port, _ := strconv.Atoi(digits[:end])
	return callEndpoint{host: addr, ip: addr[:idx], port: port}
}

func callRandomID() int64 { return rand.Int63n(2_000_000_000) }

// voiceCall performs one signalling GET on the voice_call service with zpw_type=24.
func (a *API) voiceCall(ctx context.Context, op, path string, payload map[string]any) (Raw, error) {
	return a.do(ctx, req{
		Op: op, Service: "voice_call", Path: path, Method: http.MethodGet,
		Payload: payload, Query: map[string]any{"zpw_type": voiceCallAPIType},
	})
}

// --- response shaping ---

// callUnwrapString returns the JSON carried inside a JSON string response
// (JS: `typeof raw === "string" ? JSON.parse(raw) : raw`).
func callUnwrapString(raw Raw) Raw {
	if s, ok := callRawString(json.RawMessage(raw)); ok && json.Valid([]byte(s)) {
		return Raw(s)
	}
	return raw
}

func callDecodeMap(raw []byte) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	m, ok := v.(map[string]any)
	return m, ok
}

type callFlattenOpts struct {
	fields           []string // response fields that carry a JSON object as a string
	keepParsed       bool     // replace the field with the parsed object
	parseCallSetting bool     // also parse inner.callSetting when it is a JSON string
	lenient          bool     // unwrap a string response and turn null into {}
}

// callFlatten ports the response post-processing of the group call APIs: the
// real answer sits in a JSON string field (`params` / `data`), which zca-js
// spreads into the top level (`{...inner, ...res}`).
func callFlatten(raw Raw, o callFlattenOpts) Raw {
	if o.lenient {
		raw = callUnwrapString(raw)
		if callNullish(json.RawMessage(raw)) {
			return Raw(`{}`)
		}
	}
	res, ok := callDecodeMap(raw)
	if !ok {
		return raw
	}
	for _, field := range o.fields {
		s, isStr := res[field].(string)
		if !isStr || s == "" {
			continue
		}
		inner, ok := callDecodeMap([]byte(s))
		if !ok {
			continue
		}
		if o.parseCallSetting {
			if cs, isStr := inner["callSetting"].(string); isStr {
				dec := json.NewDecoder(strings.NewReader(cs))
				dec.UseNumber()
				var parsed any
				if err := dec.Decode(&parsed); err == nil {
					inner["callSetting"] = parsed
				}
			}
		}
		out := make(map[string]any, len(inner)+len(res))
		for k, v := range inner {
			out[k] = v
		}
		for k, v := range res {
			out[k] = v
		}
		if o.keepParsed {
			out[field] = inner
		}
		b, err := json.Marshal(out)
		if err != nil {
			return raw
		}
		return b
	}
	return raw
}

// --- 1-1 calls ---

// RequestVoiceCallParams are the arguments of requestVoiceCall.
type RequestVoiceCallParams struct {
	CalleeID string  `json:"calleeId"`
	CallType *int    `json:"callType"` // default CallTypeAudio (1)
	CallID   int64   `json:"callId"`   // 0 = generate a random one
	Codec    *string `json:"codec"`    // default "[]"
}

// requestCallSession runs /api/voicecall/requestcall and returns the server
// info object (nil when the server did not answer with an object).
func (a *API) requestCallSession(ctx context.Context, op, calleeID string, callID int64, codec string, callType int) (map[string]any, error) {
	raw, err := a.voiceCall(ctx, op, "/api/voicecall/requestcall", map[string]any{
		"calleeId":    calleeID,
		"callId":      callID,
		"codec":       codec,
		"typeRequest": callType,
		"imei":        a.sess.IMEI,
	})
	if err != nil {
		return nil, err
	}
	info, _ := callDecodeMap(callUnwrapString(raw))
	return info, nil
}

// RequestVoiceCall ports zca-js call.requestVoiceCall.
// GET {voice_call}/api/voicecall/requestcall (cmd 11300, signal 401)
//
// Like JS, the result is the server info (parsed when the server sends it as a
// JSON string) with the `callId` used for the request added.
func (a *API) RequestVoiceCall(ctx context.Context, p RequestVoiceCallParams) (Raw, error) {
	if p.CalleeID == "" {
		return nil, fmt.Errorf("zalo_personal: requestVoiceCall: missing calleeId")
	}
	callID := p.CallID
	if callID == 0 {
		callID = callRandomID()
	}
	codec := "[]"
	if p.Codec != nil {
		codec = *p.Codec
	}
	info, err := a.requestCallSession(ctx, "requestVoiceCall", p.CalleeID, callID, codec, callIntOr(p.CallType, CallTypeAudio))
	if err != nil {
		return nil, err
	}
	if info == nil {
		info = map[string]any{}
	}
	info["callId"] = callID
	return json.Marshal(info)
}

// SendRequestVoiceCallParams are the arguments of sendRequestVoiceCall.
// ExtendData is a JSON string or a JSON object (stringified before sending).
type SendRequestVoiceCallParams struct {
	CalleeID    string          `json:"calleeId"`
	CallID      int64           `json:"callId"`
	Session     string          `json:"session"`
	RtpAddress  string          `json:"rtpAddress"`
	RtcpAddress string          `json:"rtcpAddress"`
	Codec       *string         `json:"codec"` // default "[]"
	ExtendData  json.RawMessage `json:"extendData"`
	SubCommand  *int            `json:"subCommand"` // default 3, only sent with extendData
}

// SendRequestVoiceCall ports zca-js call.sendRequestVoiceCall.
// GET {voice_call}/api/voicecall/request (cmd 11301, signal 416)
func (a *API) SendRequestVoiceCall(ctx context.Context, p SendRequestVoiceCallParams) (Raw, error) {
	if p.CalleeID == "" {
		return nil, fmt.Errorf("zalo_personal: sendRequestVoiceCall: missing calleeId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: sendRequestVoiceCall: missing callId")
	}
	if p.Session == "" {
		return nil, fmt.Errorf("zalo_personal: sendRequestVoiceCall: missing session")
	}
	codec := "[]"
	if p.Codec != nil {
		codec = *p.Codec
	}
	payload := map[string]any{
		"calleeId":    p.CalleeID,
		"rtcpAddress": p.RtcpAddress,
		"rtpAddress":  p.RtpAddress,
		"codec":       codec,
		"session":     p.Session,
		"callId":      p.CallID,
		"imei":        a.sess.IMEI,
	}
	if ext, _ := callStrOrJSON(p.ExtendData); ext != "" {
		payload["extendData"] = ext
		payload["subCommand"] = callIntOr(p.SubCommand, 3)
	}
	return a.voiceCall(ctx, "sendRequestVoiceCall", "/api/voicecall/request", payload)
}

// SendVoiceCallParams are the arguments of sendVoiceCall.
type SendVoiceCallParams struct {
	CalleeID string  `json:"calleeId"`
	CallType *int    `json:"callType"` // default CallTypeAudio (1); CallTypeVideo (3) for video
	CallID   int64   `json:"callId"`   // 0 = generate a random one
	Codec    *string `json:"codec"`    // default DefaultZaloAudioCodec
}

// SendVoiceCall ports zca-js call.sendVoiceCall.
// GET {voice_call}/api/voicecall/requestcall (cmd 11300) then
// GET {voice_call}/api/voicecall/request (cmd 11301)
//
// Composite: allocates the call session and relay servers, then sends the ring
// signal with the ZRTC extendData. Returns the same object as JS: callId,
// sessId, rtpServer, rtcpServer, zrtpKey, expiredTime, codec, serverInfo,
// requestResult. It only makes the callee's device ring; no media flows
// because the media engine is not ported.
func (a *API) SendVoiceCall(ctx context.Context, p SendVoiceCallParams) (Raw, error) {
	if p.CalleeID == "" {
		return nil, fmt.Errorf("zalo_personal: sendVoiceCall: missing calleeId")
	}
	callType := callIntOr(p.CallType, CallTypeAudio)
	callID := p.CallID
	if callID == 0 {
		callID = callRandomID()
	}
	codec := DefaultZaloAudioCodec
	if p.Codec != nil {
		codec = *p.Codec
	}

	// Step 1: allocate the session and RTP/RTCP relay endpoints.
	info, err := a.requestCallSession(ctx, "sendVoiceCall", p.CalleeID, callID, codec, callType)
	if err != nil {
		return nil, err
	}
	var firstServer map[string]any
	if servers, ok := info["servers"].([]any); ok && len(servers) > 0 {
		firstServer, _ = servers[0].(map[string]any)
	}
	pick := func(vals ...any) string {
		for _, v := range vals {
			if v != nil {
				s, _ := v.(string)
				return s
			}
		}
		return ""
	}
	rtpServer := pick(info["rtpServer"], info["rtpIP"], firstServer["rtpaddr"])
	rtcpServer := pick(info["rtcpServer"], info["rtcpIP"], firstServer["rtcpaddr"])
	rtp := parseCallServerEndpoint(rtpServer)
	rtcp := parseCallServerEndpoint(rtcpServer)

	var sessID any = fmt.Sprintf("%s_%d_401", p.CalleeID, callID)
	if v := info["sessId"]; v != nil {
		sessID = v
	}
	var resolvedCodec any = codec
	if c, ok := info["codec"].(string); ok && c != "" && c != "[]" {
		resolvedCodec = c
	}

	// Step 2: ring signal.
	ext := buildZrtcExtendData(ZrtcExtendDataOptions{
		RtpAddress: rtp.host, RtcpAddress: rtcp.host, IsVideo: callType == CallTypeVideo,
	})
	ext.set("rtcpDiff", 0)
	ext.set("rtcp", []any{callNewObj("ip", rtcp.ip, "port", rtcp.port)})
	ext.set("rtp", []any{callNewObj("ip", rtp.ip, "port", rtp.port)})
	ext.set("status", 0)

	result, err := a.voiceCall(ctx, "sendVoiceCall", "/api/voicecall/request", map[string]any{
		"calleeId":    p.CalleeID,
		"rtcpAddress": rtcp.host,
		"rtpAddress":  rtp.host,
		"codec":       resolvedCodec,
		"session":     sessID,
		"callId":      callID,
		"imei":        a.sess.IMEI,
		"subCommand":  3,
		"extendData":  callStringify(ext),
	})
	if err != nil {
		return nil, err
	}

	out := map[string]any{
		"callId":      callID,
		"sessId":      sessID,
		"rtpServer":   rtpServer,
		"rtcpServer":  rtcpServer,
		"zrtpKey":     info["zrtpKey"],
		"expiredTime": info["expiredTime"],
		"codec":       resolvedCodec,
	}
	if info != nil {
		out["serverInfo"] = info
	}
	if len(result) > 0 {
		out["requestResult"] = json.RawMessage(result)
	}
	return json.Marshal(compact(out))
}

// AnswerVoiceCallParams are the arguments of answerVoiceCall.
// ExtendData is a JSON string or a JSON object.
type AnswerVoiceCallParams struct {
	CallerID    string          `json:"callerId"`
	CallID      int64           `json:"callId"`
	SessionID   string          `json:"sessionId"`
	RtpAddress  string          `json:"rtpAddress"`
	RtcpAddress string          `json:"rtcpAddress"`
	Codec       string          `json:"codec"`
	ExtendData  json.RawMessage `json:"extendData"`
	SubCommand  *int            `json:"subCommand"` // default 3, only sent with extendData
	Status      int             `json:"status"`
}

// AnswerVoiceCall ports zca-js call.answerVoiceCall.
// GET {voice_call}/api/voicecall/answer (cmd 11303, signal 402)
func (a *API) AnswerVoiceCall(ctx context.Context, p AnswerVoiceCallParams) (Raw, error) {
	if p.CallerID == "" {
		return nil, fmt.Errorf("zalo_personal: answerVoiceCall: missing callerId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: answerVoiceCall: missing callId")
	}
	payload := map[string]any{
		"callerId":    p.CallerID,
		"callId":      p.CallID,
		"status":      p.Status,
		"codec":       p.Codec,
		"rtcpAddress": p.RtcpAddress,
		"rtpAddress":  p.RtpAddress,
		"session_id":  p.SessionID,
	}
	if ext, _ := callStrOrJSON(p.ExtendData); ext != "" {
		payload["extendData"] = ext
		payload["subCommand"] = callIntOr(p.SubCommand, 3)
	}
	return a.voiceCall(ctx, "answerVoiceCall", "/api/voicecall/answer", payload)
}

// AnswerAckVoiceCallParams are the arguments of answerAckVoiceCall.
type AnswerAckVoiceCallParams struct {
	CalleeID string `json:"calleeId"`
	CallID   int64  `json:"callId"`
	Status   int    `json:"status"`
}

// AnswerAckVoiceCall ports zca-js call.answerAckVoiceCall.
// GET {voice_call}/api/voicecall/answerack (cmd 11304, signal 408)
func (a *API) AnswerAckVoiceCall(ctx context.Context, p AnswerAckVoiceCallParams) (Raw, error) {
	if p.CalleeID == "" {
		return nil, fmt.Errorf("zalo_personal: answerAckVoiceCall: missing calleeId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: answerAckVoiceCall: missing callId")
	}
	return a.voiceCall(ctx, "answerAckVoiceCall", "/api/voicecall/answerack", map[string]any{
		"calleeId": p.CalleeID,
		"callId":   p.CallID,
		"status":   p.Status,
		"imei":     a.sess.IMEI,
	})
}

// CancelVoiceCallParams are the arguments of cancelVoiceCall.
type CancelVoiceCallParams struct {
	CalleeID string `json:"calleeId"`
	CallID   int64  `json:"callId"`
	CallType int    `json:"callType"` // 0 / CallTypeAudio -> audio, anything else -> video
	Status   int    `json:"status"`
}

// CancelVoiceCall ports zca-js call.cancelVoiceCall.
// GET {voice_call}/api/voicecall/cancel (cmd 11305)
//
// As in JS the callee ID is sent under the key `callerId`, and callType is
// normalised to 0 (audio) / 1 (video).
func (a *API) CancelVoiceCall(ctx context.Context, p CancelVoiceCallParams) (Raw, error) {
	if p.CalleeID == "" {
		return nil, fmt.Errorf("zalo_personal: cancelVoiceCall: missing calleeId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: cancelVoiceCall: missing callId")
	}
	callType := 1
	if p.CallType == 0 || p.CallType == CallTypeAudio {
		callType = 0
	}
	return a.voiceCall(ctx, "cancelVoiceCall", "/api/voicecall/cancel", map[string]any{
		"callerId": p.CalleeID,
		"callId":   p.CallID,
		"callType": callType,
		"status":   p.Status,
		"imei":     a.sess.IMEI,
	})
}

// EndVoiceCallParams are the arguments of endVoiceCall.
type EndVoiceCallParams struct {
	CalleeID string `json:"calleeId"`
	CallID   int64  `json:"callId"`
	Status   *int   `json:"status"` // default 3
}

// EndVoiceCall ports zca-js call.endVoiceCall.
// GET {voice_call}/api/voicecall/endcall (cmd 11306)
func (a *API) EndVoiceCall(ctx context.Context, p EndVoiceCallParams) (Raw, error) {
	if p.CalleeID == "" {
		return nil, fmt.Errorf("zalo_personal: endVoiceCall: missing calleeId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: endVoiceCall: missing callId")
	}
	return a.voiceCall(ctx, "endVoiceCall", "/api/voicecall/endcall", map[string]any{
		"uidTo":  p.CalleeID,
		"callId": p.CallID,
		"status": callIntOr(p.Status, 3),
		"imei":   a.sess.IMEI,
	})
}

// HoldVoiceCallParams are the arguments of holdVoiceCall.
type HoldVoiceCallParams struct {
	ToID       string `json:"toId"`
	IsResponse bool   `json:"isResponse"`
}

// HoldVoiceCall ports zca-js call.holdVoiceCall.
// GET {voice_call}/api/voicecall/holdreq (cmd 11307, signal 411), or
// /api/voicecall/holdresp (cmd 11308, signal 412) when IsResponse is set.
func (a *API) HoldVoiceCall(ctx context.Context, p HoldVoiceCallParams) (Raw, error) {
	if p.ToID == "" {
		return nil, fmt.Errorf("zalo_personal: holdVoiceCall: missing toId")
	}
	endpoint := "holdreq"
	if p.IsResponse {
		endpoint = "holdresp"
	}
	return a.voiceCall(ctx, "holdVoiceCall", "/api/voicecall/"+endpoint, map[string]any{"toId": p.ToID})
}

// UnholdVoiceCallParams are the arguments of unholdVoiceCall.
type UnholdVoiceCallParams struct {
	ToID       string `json:"toId"`
	IsResponse bool   `json:"isResponse"`
}

// UnholdVoiceCall ports zca-js call.unholdVoiceCall.
// GET {voice_call}/api/voicecall/unholdreq (cmd 11309, signal 413), or
// /api/voicecall/unholdresp (cmd 11310, signal 414) when IsResponse is set.
func (a *API) UnholdVoiceCall(ctx context.Context, p UnholdVoiceCallParams) (Raw, error) {
	if p.ToID == "" {
		return nil, fmt.Errorf("zalo_personal: unholdVoiceCall: missing toId")
	}
	endpoint := "unholdreq"
	if p.IsResponse {
		endpoint = "unholdresp"
	}
	return a.voiceCall(ctx, "unholdVoiceCall", "/api/voicecall/"+endpoint, map[string]any{"toId": p.ToID})
}

// LogEndVoiceCallParams are the arguments of logEndVoiceCall.
// LogData is a JSON string or a JSON object; Role is a bool or a number.
type LogEndVoiceCallParams struct {
	PartnerID string          `json:"partnerId"`
	CallID    int64           `json:"callId"`
	Status    int             `json:"status"`
	LogData   json.RawMessage `json:"logData"`
	Duration  int64           `json:"duration"`
	Role      any             `json:"role"` // default true
}

// LogEndVoiceCall ports zca-js call.logEndVoiceCall.
// GET {voice_call}/api/voicecall/logendcall (cmd 11311, signal 406)
func (a *API) LogEndVoiceCall(ctx context.Context, p LogEndVoiceCallParams) (Raw, error) {
	if p.PartnerID == "" {
		return nil, fmt.Errorf("zalo_personal: logEndVoiceCall: missing partnerId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: logEndVoiceCall: missing callId")
	}
	var role any = true
	if p.Role != nil {
		role = p.Role
	}
	return a.voiceCall(ctx, "logEndVoiceCall", "/api/voicecall/logendcall", map[string]any{
		"call_id":    p.CallID,
		"partner_id": p.PartnerID,
		"status":     p.Status,
		"logdata":    callStrOrJSONDefault(p.LogData, "{}"),
		"duration":   p.Duration,
		"role":       role,
		"imei":       a.sess.IMEI,
	})
}

// RingRingVoiceCallParams are the arguments of ringRingVoiceCall.
type RingRingVoiceCallParams struct {
	CallerID string `json:"callerId"`
	CallID   int64  `json:"callId"`
	Status   int    `json:"status"`
}

// RingRingVoiceCall ports zca-js call.ringRingVoiceCall.
// GET {voice_call}/api/voicecall/ringring (cmd 11302, signal 407)
func (a *API) RingRingVoiceCall(ctx context.Context, p RingRingVoiceCallParams) (Raw, error) {
	if p.CallerID == "" {
		return nil, fmt.Errorf("zalo_personal: ringRingVoiceCall: missing callerId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: ringRingVoiceCall: missing callId")
	}
	return a.voiceCall(ctx, "ringRingVoiceCall", "/api/voicecall/ringring", map[string]any{
		"callerId": p.CallerID,
		"callId":   p.CallID,
		"status":   p.Status,
		"imei":     a.sess.IMEI,
	})
}

// RequestAudioToVideoCallParams are the arguments of requestAudioToVideoCall.
type RequestAudioToVideoCallParams struct {
	UIDTo  string `json:"uidTo"`
	CallID int64  `json:"callId"`
	Status *int   `json:"status"` // default 1
}

// RequestAudioToVideoCall ports zca-js call.requestAudioToVideoCall.
// GET {voice_call}/api/voicecall/requestaudio2video (cmd 12056)
func (a *API) RequestAudioToVideoCall(ctx context.Context, p RequestAudioToVideoCallParams) (Raw, error) {
	if p.UIDTo == "" {
		return nil, fmt.Errorf("zalo_personal: requestAudioToVideoCall: missing uidTo")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: requestAudioToVideoCall: missing callId")
	}
	return a.voiceCall(ctx, "requestAudioToVideoCall", "/api/voicecall/requestaudio2video", map[string]any{
		"uidTo":  p.UIDTo,
		"callId": p.CallID,
		"status": callIntOr(p.Status, 1),
	})
}

// RequestShareScreenCallParams are the arguments of requestShareScreenCall.
type RequestShareScreenCallParams struct {
	UIDTo  string `json:"uidTo"`
	CallID int64  `json:"callId"`
	Status *int   `json:"status"` // 1 = on (default), 0 = off
}

// RequestShareScreenCall ports zca-js call.requestShareScreenCall.
// GET {voice_call}/api/voicecall/requestsharescreen (cmd 12064)
func (a *API) RequestShareScreenCall(ctx context.Context, p RequestShareScreenCallParams) (Raw, error) {
	if p.UIDTo == "" {
		return nil, fmt.Errorf("zalo_personal: requestShareScreenCall: missing uidTo")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: requestShareScreenCall: missing callId")
	}
	return a.voiceCall(ctx, "requestShareScreenCall", "/api/voicecall/requestsharescreen", map[string]any{
		"uidTo":  p.UIDTo,
		"callId": p.CallID,
		"status": callIntOr(p.Status, 1),
	})
}

// UpdateCallMediaStateParams are the arguments of updateCallMediaState.
// IsOnCam / IsOnMic are a bool, a number, or absent (-1 = unchanged).
// Data is a JSON string or a JSON object.
type UpdateCallMediaStateParams struct {
	CalleeID string          `json:"calleeId"`
	CallID   int64           `json:"callId"`
	IsOnCam  any             `json:"isOnCam"`
	IsOnMic  any             `json:"isOnMic"`
	Data     json.RawMessage `json:"data"`
}

func callMediaFlag(name string, v any) (any, error) {
	switch x := v.(type) {
	case nil:
		return -1, nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return x, nil
	}
	return nil, fmt.Errorf("zalo_personal: updateCallMediaState: %s must be a bool or a number", name)
}

// UpdateCallMediaState ports zca-js call.updateCallMediaState.
// GET {voice_call}/api/voicecall/conf (cmd 12006)
func (a *API) UpdateCallMediaState(ctx context.Context, p UpdateCallMediaStateParams) (Raw, error) {
	if p.CalleeID == "" {
		return nil, fmt.Errorf("zalo_personal: updateCallMediaState: missing calleeId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: updateCallMediaState: missing callId")
	}
	cam, err := callMediaFlag("isOnCam", p.IsOnCam)
	if err != nil {
		return nil, err
	}
	mic, err := callMediaFlag("isOnMic", p.IsOnMic)
	if err != nil {
		return nil, err
	}
	return a.voiceCall(ctx, "updateCallMediaState", "/api/voicecall/conf", map[string]any{
		"calleeId": p.CalleeID,
		"callId":   p.CallID,
		"isOnCam":  cam,
		"isOnMic":  mic,
		"data":     callStrOrJSONDefault(p.Data, ""),
	})
}

// --- media engine (not ported) ---

// CreateControllerParams are the arguments of createController.
type CreateControllerParams struct {
	Options json.RawMessage `json:"options"`
}

// CreateController ports zca-js call.createController.
// No HTTP call: JS builds a ZaloCallController (media engine), which is not ported.
func (a *API) CreateController(ctx context.Context, p CreateControllerParams) (Raw, error) {
	return nil, fmt.Errorf("zalo_personal: createController: not supported in the Go port: the call media engine (UDP/SRTP) is not ported; signalling APIs are available")
}

// CreateRtcSessionParams are the arguments of createRtcSession.
type CreateRtcSessionParams struct {
	Options json.RawMessage `json:"options"`
}

// CreateRtcSession ports zca-js call.createRtcSession.
// No HTTP call: JS builds a ZaloRtcSession (media engine), which is not ported.
func (a *API) CreateRtcSession(ctx context.Context, p CreateRtcSessionParams) (Raw, error) {
	return nil, fmt.Errorf("zalo_personal: createRtcSession: not supported in the Go port: the call media engine (UDP/SRTP) is not ported; signalling APIs are available")
}

// --- group calls ---

// RequestGroupCallParams are the arguments of requestGroupCall.
// Data is a JSON string or a JSON object merged over the default data object.
type RequestGroupCallParams struct {
	GroupID     string          `json:"groupId"`
	CallID      int64           `json:"callId"`      // 0 = generate a random one
	TypeRequest int             `json:"typeRequest"` // 0 / CallTypeGroupAudio or 1 / CallTypeGroupVideo
	Data        json.RawMessage `json:"data"`
	Partners    []VoipID        `json:"partners"` // required (may be empty, not nil)
	GroupName   string          `json:"groupName"`
	GroupAvatar string          `json:"groupAvatar"`
	MaxUsers    *int            `json:"maxUsers"` // default 8
	ExtraData   string          `json:"extraData"`
}

// RequestGroupCall ports zca-js call.requestGroupCall.
// GET {voice_call}/api/voicecall/group/requestcall (cmd 12433)
//
// Like JS, when the response carries a JSON string `params`, it is parsed
// (and its `callSetting`), spread into the top level and kept as an object
// under `params`. JS does not add the generated callId to the result; pass
// CallID yourself when the server answer does not echo it.
func (a *API) RequestGroupCall(ctx context.Context, p RequestGroupCallParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: requestGroupCall: missing groupId")
	}
	if p.Partners == nil {
		return nil, fmt.Errorf("zalo_personal: requestGroupCall: missing partners array")
	}
	callID := p.CallID
	if callID == 0 {
		callID = callRandomID()
	}
	partners := callPartners(p.Partners)
	def := callNewObj(
		"groupId", p.GroupID,
		"groupName", p.GroupName,
		"groupAvatar", p.GroupAvatar,
		"maxUsers", callIntOr(p.MaxUsers, 8),
		"noiseId", callStringify(partners),
		"extraData", p.ExtraData,
	)
	mergeData := func(parsed *callObj) string {
		merged := def.merge(parsed)
		noise := merged.raw("noiseId")
		if _, isStr := callRawString(noise); !isStr {
			if callNullish(noise) {
				merged.set("noiseId", callStringify(partners))
			} else {
				merged.set("noiseId", callCompact(noise))
			}
		}
		return callStringify(merged)
	}
	var dataStr string
	if callNullish(p.Data) {
		dataStr = callStringify(def)
	} else if s, isStr := callRawString(p.Data); isStr {
		if parsed, ok := callParseObj([]byte(s)); ok {
			dataStr = mergeData(parsed)
		} else {
			dataStr = s
		}
	} else if parsed, ok := callParseObj(p.Data); ok {
		dataStr = mergeData(parsed)
	} else {
		dataStr = callCompact(p.Data)
	}
	raw, err := a.voiceCall(ctx, "requestGroupCall", "/api/voicecall/group/requestcall", map[string]any{
		"groupId":     p.GroupID,
		"callId":      callID,
		"typeRequest": normalizeGroupCallType(p.TypeRequest),
		"data":        dataStr,
		"partners":    partners,
	})
	if err != nil {
		return nil, err
	}
	return callFlatten(raw, callFlattenOpts{fields: []string{"params"}, keepParsed: true, parseCallSetting: true}), nil
}

// callInvite holds the options shared by sendRequestGroupCall and addUserGroupCall.
type callInvite struct {
	data, extendData               json.RawMessage
	codec, rtpAddress, rtcpAddress string
	inner                          *callObj // default inner group data
	hostCall                       any
	noiseID                        string
	addUser                        bool
}

// callInviteData builds the stringified `data` of a group invite
// (sendRequestGroupCall / addUserGroupCall).
func callInviteData(c callInvite) string {
	if callNullish(c.data) {
		ext := ""
		if s, isStr := callRawString(c.extendData); isStr {
			ext = s
		} else if callRawIsObject(c.extendData) {
			ext = callCompact(c.extendData)
		}
		rtcp := c.rtcpAddress
		if rtcp == "" {
			rtcp = c.rtpAddress
		}
		return callStringify(callNewObj(
			"codec", c.codec,
			"extendData", ext,
			"rtpAddress", c.rtpAddress,
			"rtcpAddress", rtcp,
			"rtpAddressIPv6", "",
			"rtcpAddressIPv6", "",
			"hostCall", c.hostCall,
			"noiseId", c.noiseID,
			"data", callStringify(c.inner),
		))
	}
	if s, isStr := callRawString(c.data); isStr {
		return s
	}
	rawObj, ok := callParseObj(c.data)
	if !ok {
		return callCompact(c.data)
	}

	var resolvedInner string
	innerRaw := rawObj.raw("data")
	if s, isStr := callRawString(innerRaw); isStr {
		resolvedInner = s
	} else if callRawIsObject(innerRaw) {
		merged := c.inner.clone()
		if o, ok := callParseObj(innerRaw); ok {
			merged.merge(o)
		}
		resolvedInner = callStringify(merged)
	} else {
		merged := c.inner.clone()
		if !c.addUser {
			if rawObj.has("hostCall") {
				merged.set("hostCall", rawObj.vals["hostCall"])
			}
			if rawObj.has("noiseId") {
				merged.set("noiseId", rawObj.vals["noiseId"])
			}
		}
		resolvedInner = callStringify(merged)
	}

	// String(rawObj[k] ?? fallback)
	strOr := func(k, fallback string) string {
		if r := rawObj.raw(k); !callNullish(r) {
			return callJSString(r)
		}
		return fallback
	}
	resolvedRtp := strOr("rtpAddress", c.rtpAddress)
	rtcpFallback := c.rtcpAddress
	if rtcpFallback == "" {
		rtcpFallback = resolvedRtp
	}
	resolvedRtcp := strOr("rtcpAddress", rtcpFallback)

	var resolvedExtend string
	extRaw := rawObj.raw("extendData")
	if s, isStr := callRawString(extRaw); isStr {
		resolvedExtend = s
	} else if callRawIsObject(extRaw) {
		resolvedExtend = callCompact(extRaw)
	} else {
		resolvedExtend = callStringify(rawObj)
	}

	out := rawObj.clone()
	out.set("codec", strOr("codec", c.codec))
	out.set("extendData", resolvedExtend)
	out.set("rtpAddress", resolvedRtp)
	out.set("rtcpAddress", resolvedRtcp)
	out.set("rtpAddressIPv6", strOr("rtpAddressIPv6", ""))
	out.set("rtcpAddressIPv6", strOr("rtcpAddressIPv6", ""))
	hostRaw := rawObj.raw("hostCall")
	switch {
	case c.addUser && rawObj.has("hostCall"):
		out.set("hostCall", toVoipIntRaw(hostRaw))
	case !c.addUser && !callNullish(hostRaw):
		out.set("hostCall", hostRaw)
	default:
		out.set("hostCall", c.hostCall)
	}
	if r := rawObj.raw("noiseId"); !callNullish(r) {
		out.set("noiseId", r)
	} else {
		out.set("noiseId", c.noiseID)
	}
	out.set("data", resolvedInner)
	return callStringify(out)
}

// SendRequestGroupCallParams are the arguments of sendRequestGroupCall.
// Data and ExtendData are a JSON string or a JSON object.
type SendRequestGroupCallParams struct {
	GroupID     string          `json:"groupId"`
	CalleeID    string          `json:"calleeId"`
	CallID      int64           `json:"callId"`
	CallType    int             `json:"callType"` // 0 audio / 1 video (CallType values accepted)
	Data        json.RawMessage `json:"data"`
	Session     string          `json:"session"`
	Partners    []VoipID        `json:"partners"`
	HostCall    VoipID          `json:"hostCall"` // default: the group ID
	RtpAddress  string          `json:"rtpAddress"`
	RtcpAddress string          `json:"rtcpAddress"` // default: RtpAddress
	Codec       string          `json:"codec"`
	ExtendData  json.RawMessage `json:"extendData"`
	GroupName   string          `json:"groupName"`
	GroupAvatar string          `json:"groupAvatar"`
	MaxUsers    *int            `json:"maxUsers"` // default 8
}

// SendRequestGroupCall ports zca-js call.sendRequestGroupCall.
// GET {voice_call}/api/voicecall/group/request (cmd 12434)
//
// Like JS, a JSON string `params` in the response is parsed, spread into the
// top level and kept as an object under `params`.
func (a *API) SendRequestGroupCall(ctx context.Context, p SendRequestGroupCallParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: sendRequestGroupCall: missing groupId")
	}
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: sendRequestGroupCall: missing callId")
	}
	if p.Session == "" {
		return nil, fmt.Errorf("zalo_personal: sendRequestGroupCall: missing session")
	}
	partners := callPartners(p.Partners)
	noiseID := callStringify(partners)
	var hostCall any = p.GroupID
	if p.HostCall != "" {
		hostCall = toVoipInt(string(p.HostCall))
	}
	inner := callNewObj(
		"noiseId", noiseID,
		"hostCall", hostCall,
		"groupId", p.GroupID,
		"groupName", p.GroupName,
		"groupAvatar", p.GroupAvatar,
		"maxUsers", callIntOr(p.MaxUsers, 8),
	)
	dataStr := callInviteData(callInvite{
		data: p.Data, extendData: p.ExtendData, codec: p.Codec,
		rtpAddress: p.RtpAddress, rtcpAddress: p.RtcpAddress,
		inner: inner, hostCall: hostCall, noiseID: noiseID,
	})
	raw, err := a.voiceCall(ctx, "sendRequestGroupCall", "/api/voicecall/group/request", map[string]any{
		"calleeId": p.CalleeID,
		"callId":   p.CallID,
		"callType": normalizeGroupCallType(p.CallType),
		"data":     dataStr,
		"session":  p.Session,
		"partners": partners,
		"groupId":  p.GroupID,
	})
	if err != nil {
		return nil, err
	}
	return callFlatten(raw, callFlattenOpts{fields: []string{"params"}, keepParsed: true}), nil
}

// AddUserGroupCallParams are the arguments of addUserGroupCall.
// Data and ExtendData are a JSON string or a JSON object.
type AddUserGroupCallParams struct {
	CallID      int64           `json:"callId"`
	CalleeID    string          `json:"calleeId"`
	CallType    int             `json:"callType"`
	HostCall    VoipID          `json:"hostCall"`
	GroupID     VoipID          `json:"groupId"` // default: HostCall
	GroupName   string          `json:"groupName"`
	GroupAvatar string          `json:"groupAvatar"`
	MaxUsers    *int            `json:"maxUsers"` // default 8
	RtpAddress  string          `json:"rtpAddress"`
	RtcpAddress string          `json:"rtcpAddress"` // default: RtpAddress
	Codec       string          `json:"codec"`
	ExtendData  json.RawMessage `json:"extendData"`
	Data        json.RawMessage `json:"data"`
	Session     string          `json:"session"`
	Partners    []VoipID        `json:"partners"`
}

// AddUserGroupCall ports zca-js call.addUserGroupCall.
// GET {voice_call}/api/voicecall/group/adduser (cmd 12435)
//
// Like JS, a JSON string `params` in the response is spread into the top level.
func (a *API) AddUserGroupCall(ctx context.Context, p AddUserGroupCallParams) (Raw, error) {
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: addUserGroupCall: missing callId")
	}
	if p.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: addUserGroupCall: missing hostCall")
	}
	if p.Session == "" {
		return nil, fmt.Errorf("zalo_personal: addUserGroupCall: missing session")
	}
	partners := callPartners(p.Partners)
	noiseID := callStringify(partners)
	groupID := toVoipInt(string(callFirstID(p.GroupID, p.HostCall)))
	hostCall := toVoipInt(string(p.HostCall))
	inner := callNewObj(
		"groupId", groupID,
		"hostCall", hostCall,
		"groupName", p.GroupName,
		"groupAvatar", p.GroupAvatar,
		"maxUsers", callIntOr(p.MaxUsers, 8),
		"noiseId", noiseID,
	)
	dataStr := callInviteData(callInvite{
		data: p.Data, extendData: p.ExtendData, codec: p.Codec,
		rtpAddress: p.RtpAddress, rtcpAddress: p.RtcpAddress,
		inner: inner, hostCall: hostCall, noiseID: noiseID, addUser: true,
	})
	raw, err := a.voiceCall(ctx, "addUserGroupCall", "/api/voicecall/group/adduser", map[string]any{
		"calleeId": p.CalleeID,
		"callId":   p.CallID,
		"callType": normalizeGroupCallType(p.CallType),
		"hostCall": hostCall,
		"groupId":  groupID,
		"data":     dataStr,
		"session":  p.Session,
		"partners": partners,
	})
	if err != nil {
		return nil, err
	}
	return callFlatten(raw, callFlattenOpts{fields: []string{"params"}, lenient: true}), nil
}

// GroupCallSignalOptions are the options shared by answerGroupCall,
// ringRingGroupCall, cancelGroupCall and endGroupCall.
// Data is a JSON string or a JSON object merged over the default data object.
type GroupCallSignalOptions struct {
	CallID   int64           `json:"callId"`
	CalleeID string          `json:"calleeId"` // default: own UID
	CallType int             `json:"callType"` // 0 audio / 1 video (CallType values accepted)
	HostCall VoipID          `json:"hostCall"`
	GroupID  VoipID          `json:"groupId"` // default: HostCall
	Session  string          `json:"session"` // default "<hostCall>_<callId>_501"
	Status   int             `json:"status"`
	Data     json.RawMessage `json:"data"`
	Partners []VoipID        `json:"partners"`
}

// groupCallSignal sends one of the four group signals that share the same
// request shape. buildDefault returns the default `data` object.
func (a *API) groupCallSignal(ctx context.Context, op, path string, o GroupCallSignalOptions,
	buildDefault func(callType int, groupID any, session string) *callObj) (Raw, error) {
	if o.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: %s: missing callId", op)
	}
	if o.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing hostCall", op)
	}
	callType := normalizeGroupCallType(o.CallType)
	session := o.Session
	if session == "" {
		session = fmt.Sprintf("%s_%d_501", o.HostCall, o.CallID)
	}
	hostCall := toVoipInt(string(o.HostCall))
	groupID := toVoipInt(string(callFirstID(o.GroupID, o.HostCall)))
	def := buildDefault(callType, groupID, session)

	mergeData := func(parsed *callObj) string {
		merged := def.merge(parsed)
		if parsed.has("groupId") {
			merged.set("groupId", toVoipIntRaw(parsed.raw("groupId")))
		}
		merged.set("callType", callNormalizeRaw(parsed.raw("callType"), o.CallType))
		return callStringify(merged)
	}
	var dataStr string
	if callNullish(o.Data) {
		dataStr = callStringify(def)
	} else if s, isStr := callRawString(o.Data); isStr {
		if parsed, ok := callParseObj([]byte(s)); ok {
			dataStr = mergeData(parsed)
		} else {
			dataStr = s
		}
	} else if parsed, ok := callParseObj(o.Data); ok {
		dataStr = mergeData(parsed)
	} else {
		dataStr = callCompact(o.Data)
	}

	calleeID := o.CalleeID
	if calleeID == "" {
		calleeID = a.sess.UID
	}
	return a.voiceCall(ctx, op, path, map[string]any{
		"calleeId": calleeID,
		"callId":   o.CallID,
		"callType": callType,
		"hostCall": hostCall,
		"session":  session,
		"status":   o.Status,
		"data":     dataStr,
		"partners": callPartners(o.Partners),
	})
}

// AnswerGroupCallParams are the arguments of answerGroupCall.
type AnswerGroupCallParams struct {
	GroupCallSignalOptions
}

// AnswerGroupCall ports zca-js call.answerGroupCall.
// GET {voice_call}/api/voicecall/group/answer (cmd 12436)
//
// Like JS, a JSON string `params` in the response is spread into the top level.
func (a *API) AnswerGroupCall(ctx context.Context, p AnswerGroupCallParams) (Raw, error) {
	o := p.GroupCallSignalOptions
	raw, err := a.groupCallSignal(ctx, "answerGroupCall", "/api/voicecall/group/answer", o,
		func(callType int, groupID any, session string) *callObj {
			extra := ""
			if o.Status != 0 {
				extra = callStringify(callNewObj("status", o.Status))
			}
			return callNewObj(
				"callId", o.CallID,
				"callType", callType,
				"groupId", groupID,
				"session", session,
				"status", o.Status,
				"codec", "[]",
				"extendData", "",
				"extraData", extra,
			)
		})
	if err != nil {
		return nil, err
	}
	return callFlatten(raw, callFlattenOpts{fields: []string{"params"}, lenient: true}), nil
}

// RingRingGroupCallParams are the arguments of ringRingGroupCall.
type RingRingGroupCallParams struct {
	GroupCallSignalOptions
}

// RingRingGroupCall ports zca-js call.ringRingGroupCall.
// GET {voice_call}/api/voicecall/group/ringring (cmd 12439)
//
// Like JS, a JSON string `params` in the response is spread into the top level.
func (a *API) RingRingGroupCall(ctx context.Context, p RingRingGroupCallParams) (Raw, error) {
	o := p.GroupCallSignalOptions
	raw, err := a.groupCallSignal(ctx, "ringRingGroupCall", "/api/voicecall/group/ringring", o,
		func(callType int, groupID any, session string) *callObj {
			return callNewObj(
				"callId", o.CallID,
				"callType", callType,
				"groupId", groupID,
				"session", session,
				"status", o.Status,
				"extraData", "",
			)
		})
	if err != nil {
		return nil, err
	}
	return callFlatten(raw, callFlattenOpts{fields: []string{"params"}, lenient: true}), nil
}

func callLeaveDefault(o GroupCallSignalOptions, duration int64) func(int, any, string) *callObj {
	return func(callType int, groupID any, session string) *callObj {
		return callNewObj(
			"callId", o.CallID,
			"callType", callType,
			"groupId", groupID,
			"duration", duration,
			"session", session,
			"status", o.Status,
			"extraData", "",
		)
	}
}

// CancelGroupCallParams are the arguments of cancelGroupCall.
type CancelGroupCallParams struct {
	GroupCallSignalOptions
	Duration int64 `json:"duration"`
}

// CancelGroupCall ports zca-js call.cancelGroupCall.
// GET {voice_call}/api/voicecall/group/cancel (cmd 12437)
func (a *API) CancelGroupCall(ctx context.Context, p CancelGroupCallParams) (Raw, error) {
	return a.groupCallSignal(ctx, "cancelGroupCall", "/api/voicecall/group/cancel",
		p.GroupCallSignalOptions, callLeaveDefault(p.GroupCallSignalOptions, p.Duration))
}

// EndGroupCallParams are the arguments of endGroupCall.
type EndGroupCallParams struct {
	GroupCallSignalOptions
	Duration int64 `json:"duration"`
}

// EndGroupCall ports zca-js call.endGroupCall.
// GET {voice_call}/api/voicecall/group/endcall (cmd 12438)
func (a *API) EndGroupCall(ctx context.Context, p EndGroupCallParams) (Raw, error) {
	return a.groupCallSignal(ctx, "endGroupCall", "/api/voicecall/group/endcall",
		p.GroupCallSignalOptions, callLeaveDefault(p.GroupCallSignalOptions, p.Duration))
}

// GroupCallStateOptions are the options shared by pingGroupCall and
// broadcastGroupCallState. Params is a JSON string or a JSON object.
type GroupCallStateOptions struct {
	CallID     int64           `json:"callId"`
	HostCall   VoipID          `json:"hostCall"`
	UserID     VoipID          `json:"userId"`     // default: HostCall
	CallState  *int            `json:"callState"`  // default 1
	AudioState int             `json:"audioState"` // 0 = mic on (default), 1 = muted
	VideoState *int            `json:"videoState"` // 0 = camera on, 1 = off (default)
	Params     json.RawMessage `json:"params"`
}

func (a *API) groupCallState(ctx context.Context, op, path string, o GroupCallStateOptions) (Raw, error) {
	if o.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: %s: missing callId", op)
	}
	if o.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing hostCall", op)
	}
	payload := map[string]any{
		"callId":     o.CallID,
		"hostCall":   toVoipInt(string(o.HostCall)),
		"userId":     toVoipInt(string(callFirstID(o.UserID, o.HostCall, VoipID(a.sess.UID)))),
		"callstate":  callIntOr(o.CallState, 1),
		"audiostate": o.AudioState,
		"videostate": callIntOr(o.VideoState, 1),
	}
	if s, ok := callStrOrJSON(o.Params); ok {
		payload["params"] = s
	}
	return a.voiceCall(ctx, op, path, payload)
}

// BroadcastGroupCallStateParams are the arguments of broadcastGroupCallState.
type BroadcastGroupCallStateParams struct {
	GroupCallStateOptions
}

// BroadcastGroupCallState ports zca-js call.broadcastGroupCallState.
// GET {voice_call}/api/voicecall/group/broadcast (cmd 12098)
func (a *API) BroadcastGroupCallState(ctx context.Context, p BroadcastGroupCallStateParams) (Raw, error) {
	return a.groupCallState(ctx, "broadcastGroupCallState", "/api/voicecall/group/broadcast", p.GroupCallStateOptions)
}

// PingGroupCallParams are the arguments of pingGroupCall.
type PingGroupCallParams struct {
	GroupCallStateOptions
}

// PingGroupCall ports zca-js call.pingGroupCall.
// GET {voice_call}/api/voicecall/group/ping (cmd 12097)
//
// Like JS, a JSON string `data` in the response is spread into the top level.
func (a *API) PingGroupCall(ctx context.Context, p PingGroupCallParams) (Raw, error) {
	raw, err := a.groupCallState(ctx, "pingGroupCall", "/api/voicecall/group/ping", p.GroupCallStateOptions)
	if err != nil {
		return nil, err
	}
	return callFlatten(raw, callFlattenOpts{fields: []string{"data"}, lenient: true}), nil
}

// FinishGroupCallParams are the arguments of finishGroupCall.
// Data is a JSON string or a JSON object.
type FinishGroupCallParams struct {
	CallID   int64           `json:"callId"`
	HostCall VoipID          `json:"hostCall"`
	CallType int             `json:"callType"`
	Duration int64           `json:"duration"`
	JoinTime int64           `json:"joinTime"`
	Status   int             `json:"status"`
	Partners []VoipID        `json:"partners"`
	Data     json.RawMessage `json:"data"`
}

// FinishGroupCall ports zca-js call.finishGroupCall.
// GET {voice_call}/api/voicecall/group/finish (cmd 12446)
func (a *API) FinishGroupCall(ctx context.Context, p FinishGroupCallParams) (Raw, error) {
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: finishGroupCall: missing callId")
	}
	if p.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: finishGroupCall: missing hostCall")
	}
	return a.voiceCall(ctx, "finishGroupCall", "/api/voicecall/group/finish", map[string]any{
		"callId":   p.CallID,
		"callType": normalizeGroupCallType(p.CallType),
		"data":     callStrOrJSONDefault(p.Data, "{}"),
		"duration": p.Duration,
		"hostCall": toVoipInt(string(p.HostCall)),
		"partners": callPartners(p.Partners),
		"status":   p.Status,
		"joinTime": p.JoinTime,
	})
}

// GetGroupCallStateParams are the arguments of getGroupCallState.
type GetGroupCallStateParams struct {
	CallID   int64  `json:"callId"`
	HostCall VoipID `json:"hostCall"`
	CallType int    `json:"callType"` // default group audio
}

// GetGroupCallState ports zca-js call.getGroupCallState.
// GET {voice_call}/api/voicecall/group/state (cmd 12445)
func (a *API) GetGroupCallState(ctx context.Context, p GetGroupCallStateParams) (Raw, error) {
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: getGroupCallState: missing callId")
	}
	if p.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: getGroupCallState: missing hostCall")
	}
	return a.voiceCall(ctx, "getGroupCallState", "/api/voicecall/group/state", map[string]any{
		"callId":   p.CallID,
		"hostCall": toVoipInt(string(p.HostCall)),
		"callType": normalizeGroupCallType(p.CallType),
	})
}

// JoinGroupCallParams are the arguments of joinGroupCall.
// Data is a JSON string or a JSON object.
type JoinGroupCallParams struct {
	CallID      int64           `json:"callId"`
	HostCall    VoipID          `json:"hostCall"`
	UserID      VoipID          `json:"userId"` // default: HostCall
	Status      int             `json:"status"`
	SrcJoinCall int             `json:"srcJoinCall"`
	AudioState  int             `json:"audioState"` // 0 = mic on (default), 1 = muted
	VideoState  *int            `json:"videoState"` // 0 = camera on, 1 = off (default)
	Data        json.RawMessage `json:"data"`
}

// JoinGroupCall ports zca-js call.joinGroupCall.
// GET {voice_call}/api/voicecall/group/join (cmd 12043)
//
// Like JS, a JSON string `params` (or else `data`) in the response is spread
// into the top level.
func (a *API) JoinGroupCall(ctx context.Context, p JoinGroupCallParams) (Raw, error) {
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: joinGroupCall: missing callId")
	}
	if p.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: joinGroupCall: missing hostCall")
	}
	raw, err := a.voiceCall(ctx, "joinGroupCall", "/api/voicecall/group/join", map[string]any{
		"userId":      toVoipInt(string(callFirstID(p.UserID, p.HostCall, VoipID(a.sess.UID)))),
		"callId":      p.CallID,
		"hostCall":    toVoipInt(string(p.HostCall)),
		"status":      p.Status,
		"srcJoinCall": p.SrcJoinCall,
		"audiostate":  p.AudioState,
		"videostate":  callIntOr(p.VideoState, 1),
		"data":        callStrOrJSONDefault(p.Data, "{}"),
	})
	if err != nil {
		return nil, err
	}
	return callFlatten(raw, callFlattenOpts{fields: []string{"params", "data"}, lenient: true}), nil
}

// NotifyGroupCallParams are the arguments of notifyGroupCall.
// Data is a JSON string or a JSON object.
type NotifyGroupCallParams struct {
	CallID   int64           `json:"callId"`
	HostCall VoipID          `json:"hostCall"`
	CallType int             `json:"callType"`
	Status   int             `json:"status"`
	Data     json.RawMessage `json:"data"`
}

// NotifyGroupCall ports zca-js call.notifyGroupCall.
// GET {voice_call}/api/voicecall/group/notify (cmd 12447)
func (a *API) NotifyGroupCall(ctx context.Context, p NotifyGroupCallParams) (Raw, error) {
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: notifyGroupCall: missing callId")
	}
	if p.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: notifyGroupCall: missing hostCall")
	}
	return a.voiceCall(ctx, "notifyGroupCall", "/api/voicecall/group/notify", map[string]any{
		"callId":   p.CallID,
		"hostCall": toVoipInt(string(p.HostCall)),
		"callType": normalizeGroupCallType(p.CallType),
		"status":   p.Status,
		"data":     callStrOrJSONDefault(p.Data, "{}"),
	})
}

// ShareScreenGroupCallParams are the arguments of shareScreenGroupCall.
// Data is a JSON string or a JSON object.
type ShareScreenGroupCallParams struct {
	CallID     int64           `json:"callId"`
	HostCall   VoipID          `json:"hostCall"`
	UserID     VoipID          `json:"userId"`     // default: HostCall
	Status     *int            `json:"status"`     // 1 = on (default), 0 = off
	AudioState int             `json:"audioState"` // 0 = mic on (default)
	VideoState int             `json:"videoState"` // 0 = camera / screen on (default)
	Data       json.RawMessage `json:"data"`
}

// ShareScreenGroupCall ports zca-js call.shareScreenGroupCall.
// GET {voice_call}/api/voicecall/group/sharescreen (cmd 12044)
func (a *API) ShareScreenGroupCall(ctx context.Context, p ShareScreenGroupCallParams) (Raw, error) {
	if p.CallID == 0 {
		return nil, fmt.Errorf("zalo_personal: shareScreenGroupCall: missing callId")
	}
	if p.HostCall == "" {
		return nil, fmt.Errorf("zalo_personal: shareScreenGroupCall: missing hostCall")
	}
	return a.voiceCall(ctx, "shareScreenGroupCall", "/api/voicecall/group/sharescreen", map[string]any{
		"userId":     toVoipInt(string(callFirstID(p.UserID, p.HostCall, VoipID(a.sess.UID)))),
		"callId":     p.CallID,
		"hostCall":   toVoipInt(string(p.HostCall)),
		"status":     callIntOr(p.Status, 1),
		"audiostate": p.AudioState,
		"videostate": p.VideoState,
		"data":       callStrOrJSONDefault(p.Data, "{}"),
	})
}
