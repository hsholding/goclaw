package callengine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// --- fakes

type apiCall struct {
	Name   string
	Params *JSONObject
}

// fakeAPI is an in-process SignalingAPI.
type fakeAPI struct {
	mu       sync.Mutex
	ctx      CallContext
	calls    []apiCall
	response string // raw JSON returned by every call
	err      error
	block    chan struct{} // when set, calls wait for it (or for ctx)
	source   *fakeEventSource
}

func (f *fakeAPI) Call(ctx context.Context, name string, params json.RawMessage) (protocol.Raw, error) {
	obj, err := ParseJSONObject(params)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, apiCall{Name: name, Params: obj})
	response, callErr, block := f.response, f.err, f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if callErr != nil {
		return nil, callErr
	}
	return protocol.Raw(response), nil
}

func (f *fakeAPI) GetContext() CallContext { return f.ctx }

func (f *fakeAPI) CallEvents() CallEventSource {
	if f.source == nil {
		return nil
	}
	return f.source
}

func (f *fakeAPI) snapshot() []apiCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]apiCall(nil), f.calls...)
}

// fakeEventSource is an in-process CallEventSource.
type fakeEventSource struct {
	mu        sync.Mutex
	listeners map[int]func(CallEvent)
	next      int
}

func (s *fakeEventSource) OnCallEvent(fn func(CallEvent)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listeners == nil {
		s.listeners = map[int]func(CallEvent){}
	}
	id := s.next
	s.next++
	s.listeners[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

func (s *fakeEventSource) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.listeners)
}

func (s *fakeEventSource) emit(ev CallEvent) {
	s.mu.Lock()
	fns := make([]func(CallEvent), 0, len(s.listeners))
	for _, fn := range s.listeners {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// fakeSession is an in-process RtcSession that records what the controller
// asks of it.
type fakeSession struct {
	mu      sync.Mutex
	id      int
	api     SignalingAPI
	options ZaloRtcSessionOptions
	events  ZaloRtcSessionEvents
	state   ZaloRtcSessionState
	callID  int64
	log     []string
	err     error

	outgoingOpts StartOutgoingCallOptions
	acceptOpts   AcceptIncomingCallOptions
	rejectOpts   RejectIncomingCallOptions
	groupOpts    StartGroupCallOptions
	groupID      string
	handoffToken *uint32
}

func (s *fakeSession) record(entry string) {
	s.mu.Lock()
	s.log = append(s.log, entry)
	s.mu.Unlock()
}

func (s *fakeSession) calls() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.log, ",")
}

func (s *fakeSession) set(state ZaloRtcSessionState, callID int64) {
	s.mu.Lock()
	s.state, s.callID = state, callID
	s.mu.Unlock()
}

func (s *fakeSession) params() *ZaloCallConnectionParams {
	return &ZaloCallConnectionParams{CallID: s.callID, SessID: "fake"}
}

func (s *fakeSession) SetEvents(events ZaloRtcSessionEvents) {
	s.mu.Lock()
	s.events = events
	s.mu.Unlock()
}

func (s *fakeSession) GetState() ZaloRtcSessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *fakeSession) GetMediaState() ZaloRtcMediaState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ZaloRtcMediaState{CallID: s.callID}
}

func (s *fakeSession) StartOutgoingCall(_ context.Context, calleeID string, options StartOutgoingCallOptions) (*ZaloCallConnectionParams, error) {
	s.record("start:" + calleeID)
	if s.err != nil {
		return nil, s.err
	}
	s.outgoingOpts = options
	s.set(ZaloRtcSessionStateRinging, 1000+int64(s.id))
	return s.params(), nil
}

func (s *fakeSession) RingIncomingCall(_ context.Context, callEvent *JSONObject) (*ParsedIncomingCallInfo, error) {
	s.record("ring")
	info := ParseIncomingCallEvent(callEvent, s.api.GetContext().UID)
	s.set(ZaloRtcSessionStateRinging, info.CallID)
	return info, s.err
}

func (s *fakeSession) AcceptIncomingCall(_ context.Context, callEvent *JSONObject, options AcceptIncomingCallOptions) (*ZaloCallConnectionParams, error) {
	s.record("accept")
	if s.err != nil {
		return nil, s.err
	}
	s.acceptOpts = options
	s.set(ZaloRtcSessionStateActive, ParseIncomingCallEvent(callEvent, "").CallID)
	return s.params(), nil
}

func (s *fakeSession) RejectIncomingCall(_ context.Context, _ *JSONObject, options RejectIncomingCallOptions) error {
	s.record("reject")
	s.rejectOpts = options
	return s.err
}

func (s *fakeSession) ReconnectUdp(_ context.Context, options ReconnectUdpOptions) (*ZaloCallConnectionParams, error) {
	if options.SkipUDPHandshake {
		s.record("reconnect:skip")
	} else {
		s.record("reconnect")
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.params(), nil
}

func (s *fakeSession) HandoffUdpToExternal(routingTokenOverride *uint32) (*ZaloMobileDirectHandoffBundle, error) {
	s.record("handoff")
	s.handoffToken = routingTokenOverride
	return &ZaloMobileDirectHandoffBundle{CallID: s.callID}, s.err
}

func (s *fakeSession) StartGroupCall(_ context.Context, groupID string, options StartGroupCallOptions) (*ZaloCallConnectionParams, error) {
	s.record("group:" + groupID)
	if s.err != nil {
		return nil, s.err
	}
	s.groupID, s.groupOpts = groupID, options
	s.set(ZaloRtcSessionStateRinging, 2000+int64(s.id))
	return s.params(), nil
}

func (s *fakeSession) EndCall(_ context.Context, reason string) error {
	s.record("end:" + reason)
	s.mu.Lock()
	s.state = ZaloRtcSessionStateEnded
	s.mu.Unlock()
	return s.err
}

// sessionFactory hands out fakeSessions and remembers them.
type sessionFactory struct {
	mu       sync.Mutex
	sessions []*fakeSession
}

func (f *sessionFactory) new(api SignalingAPI, options ZaloRtcSessionOptions) RtcSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &fakeSession{id: len(f.sessions) + 1, api: api, options: options, state: ZaloRtcSessionStateIdle}
	f.sessions = append(f.sessions, s)
	return s
}

func (f *sessionFactory) get(i int) *fakeSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i >= len(f.sessions) {
		return nil
	}
	return f.sessions[i]
}

func (f *sessionFactory) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

// drainSent pops everything the controller queued on its (unstarted)
// transport and decrypts it: the Go equivalent of capturing transport.send.
func drainSent(t *testing.T, c *ZaloCallController) []any {
	t.Helper()
	tr := c.Transport
	tr.mu.Lock()
	frames := tr.outgoingQueue
	tr.outgoingQueue = nil
	tr.mu.Unlock()
	out := []any{}
	var hexText strings.Builder
	for _, frame := range frames {
		hexText.WriteString(frame)
		if !strings.HasSuffix(frame, "$") {
			continue
		}
		msg, err := tr.DecryptFrame(hexText.String())
		if err != nil {
			t.Fatalf("decrypt queued frame: %v", err)
		}
		hexText.Reset()
		out = append(out, msg)
	}
	return out
}

func goldenContext(g *JSONObject) CallContext {
	ctx := gObj(g, "context")
	return CallContext{UID: gStr(ctx, "uid"), APIVersion: gInt(ctx, "API_VERSION"), Language: gStr(ctx, "language")}
}

func newGoldenController(g *JSONObject, api *fakeAPI, options ZaloCallControllerOptions) *ZaloCallController {
	api.ctx = goldenContext(g)
	options.SocketID = "golden"
	return NewZaloCallController(api, options)
}

// --- golden tests: the IPC messages match what the JS controller sends.

// goAPINames maps the JS api.call method the JS controller invokes to the
// name passed to SignalingAPI.Call (identical: the protocol package registers
// its call APIs under their zca-js names).
func TestControllerSignalBridgeGolden(t *testing.T) {
	g := loadGolden(t, "controller_golden.json")
	cases := gArr(t, g, "signals")
	types := map[int]bool{}
	for i, c := range cases {
		msg := gObj(c, "msg")
		api := &fakeAPI{response: Stringify(jsGet(c, "response"))}
		if e, ok := jsGet(c, "error").(string); ok {
			api.err = errors.New(e)
		}
		ctrl := newGoldenController(g, api, ZaloCallControllerOptions{})
		var mu sync.Mutex
		var sentSignals, responses, errs int
		ctrl.SetEvents(ZaloCallControllerEvents{
			OnSignalSent:     func(int, int64, *JSONObject) { mu.Lock(); sentSignals++; mu.Unlock() },
			OnSignalResponse: func(int, int64, any) { mu.Lock(); responses++; mu.Unlock() },
			OnError:          func(error) { mu.Lock(); errs++; mu.Unlock() },
		})
		ctrl.handleIpcMessage(msg)
		waitDone(t, "signal workers", ctrl.wg.Wait)

		what := "signals[" + jsToString(i) + "] " + Stringify(jsGet(msg, "command"))
		assertSameJSON(t, what+" sent", drainSent(t, ctrl), jsGet(c, "sent"))

		wantCalls := gArr(t, c, "calls")
		gotCalls := api.snapshot()
		if len(gotCalls) != len(wantCalls) {
			t.Errorf("%s: %d API calls, JS made %d", what, len(gotCalls), len(wantCalls))
		} else {
			for j, call := range gotCalls {
				if want := gStr(wantCalls[j], "name"); call.Name != want {
					t.Errorf("%s: called %s, JS called %s", what, call.Name, want)
				}
			}
		}
		wantSent := len(gArr(t, c, "sent"))
		wantErr := 0
		if api.err != nil {
			wantErr = 1
		}
		mu.Lock()
		if sentSignals != wantSent || errs != wantErr || responses != wantSent-wantErr {
			t.Errorf("%s: events signal_sent=%d signal_response=%d error=%d", what, sentSignals, responses, errs)
		}
		mu.Unlock()
		types[jsToInt(jsToNumber(jsCoalesce(jsGet(msg, "command"), 0)))] = true
		ctrl.Close()
	}
	// All 28 signal types and their 5-digit aliases appear in the golden file.
	for _, typ := range []int{401, 402, 403, 404, 405, 406, 407, 408, 409, 411, 412, 413, 415, 416, 417, 418,
		501, 502, 503, 504, 505, 506, 507, 508, 509, 510, 511, 512, 513, 514} {
		if !types[typ] {
			t.Errorf("signal %d has no golden case", typ)
		}
	}
}

// The params handed to the signalling API carry the values the JS bridge
// passes to api.call.* (argument shapes differ, so these are spelled out).
func TestControllerSignalParams(t *testing.T) {
	run := func(signalType int, params string) *JSONObject {
		t.Helper()
		api := &fakeAPI{response: `{"ts":1}`, ctx: CallContext{UID: "me"}}
		ctrl := NewZaloCallController(api, ZaloCallControllerOptions{})
		defer ctrl.Close()
		p, err := ParseJSONObject([]byte(params))
		if err != nil {
			t.Fatal(err)
		}
		ctrl.handleIpcMessage(NewJSONObject("type", "sendSignal", "command", signalType, "data", NewJSONObject("seqId", 1, "params", p)))
		waitDone(t, "signal workers", ctrl.wg.Wait)
		calls := api.snapshot()
		if len(calls) != 1 {
			t.Fatalf("signal %d: %d calls", signalType, len(calls))
		}
		return NewJSONObject("name", calls[0].Name).Merge(calls[0].Params)
	}
	check := func(got *JSONObject, want map[string]string) {
		t.Helper()
		for key, wantJSON := range want {
			if gotJSON := Stringify(jsValueOrNil(jsGet(got, key))); gotJSON != wantJSON {
				t.Errorf("%s: %s = %s, want %s (all: %s)", got.GetString("name"), key, gotJSON, wantJSON, got)
			}
		}
	}

	check(run(401, `{"calleeId":"123","typeRequest":3,"codec":"[c]"}`), map[string]string{
		"name": `"requestVoiceCall"`, "calleeId": `"123"`, "callId": `0`, "callType": `3`, "codec": `"[c]"`,
	})
	check(run(401, `{"partnerId":"123","callId":9}`), map[string]string{
		"calleeId": `"123"`, "callId": `9`, "callType": `1`, "codec": `null`,
	})
	check(run(402, `{"callerId":"5","callId":9,"sessionId":"sid","rtpAddress":"1.1.1.1:1","codec":"[]","extendData":{"callType":1},"status":2}`), map[string]string{
		"name": `"answerVoiceCall"`, "callerId": `"5"`, "callId": `9`, "sessionId": `"sid"`, "rtpAddress": `"1.1.1.1:1"`,
		"rtcpAddress": `"1.1.1.1:1"`, "codec": `"[]"`, "extendData": `{"callType":1}`, "status": `2`,
	})
	check(run(403, `{"uid":"5"}`), map[string]string{"name": `"holdVoiceCall"`, "toId": `"5"`, "isResponse": `false`})
	check(run(404, `{"uid":"5"}`), map[string]string{"name": `"holdVoiceCall"`, "isResponse": `true`})
	check(run(412, `{"uid":"5"}`), map[string]string{"name": `"unholdVoiceCall"`, "toId": `"5"`, "isResponse": `true`})
	check(run(405, `{"calleeId":"5","callId":9}`), map[string]string{"name": `"cancelVoiceCall"`, "calleeId": `"5"`, "callId": `9`, "callType": `1`})
	check(run(406, `{"calleeId":"5","callId":9}`), map[string]string{"name": `"endVoiceCall"`, "calleeId": `"5"`, "callId": `9`, "status": `3`})
	check(run(406, `{"calleeId":"5","callId":9,"status":0}`), map[string]string{"status": `0`})
	check(run(407, `{"callerId":"5","callId":9}`), map[string]string{"name": `"ringRingVoiceCall"`, "callerId": `"5"`, "status": `0`})
	check(run(408, `{"calleeId":"5","callId":9,"duration":61,"status":2}`), map[string]string{
		"name": `"logEndVoiceCall"`, "partnerId": `"5"`, "duration": `61`, "status": `2`,
	})
	check(run(409, `{"calleeId":"5","callId":9}`), map[string]string{"name": `"answerAckVoiceCall"`, "calleeId": `"5"`, "callId": `9`})
	check(run(413, `{"calleeId":"5","callId":9,"isOnCam":1,"isOnMic":false}`), map[string]string{
		"name": `"updateCallMediaState"`, "isOnCam": `1`, "isOnMic": `false`,
	})
	check(run(415, `{"calleeId":"5","callId":9,"isOnCam":"yes","isOnMic":-1}`), map[string]string{"isOnCam": `null`, "isOnMic": `-1`})
	check(run(416, `{"calleeId":"5","callId":9,"session":"s","rtpAddress":"a:1","rtcpAddress":"b:2","extendData":"{\"x\":1}"}`), map[string]string{
		"name": `"sendRequestVoiceCall"`, "session": `"s"`, "rtpAddress": `"a:1"`, "rtcpAddress": `"b:2"`,
		"extendData": `"{\"x\":1}"`, "subCommand": `3`, "codec": `null`,
	})
	check(run(417, `{"uid":"5","callId":9}`), map[string]string{"name": `"requestAudioToVideoCall"`, "uidTo": `"5"`, "status": `0`})
	check(run(418, `{"uid":"5","callId":9}`), map[string]string{"name": `"requestShareScreenCall"`, "uidTo": `"5"`, "status": `1`})
	check(run(501, `{"groupId":3003,"callType":6,"partners":["1002",1003],"data":{"n":1}}`), map[string]string{
		"name": `"requestGroupCall"`, "groupId": `"3003"`, "callId": `0`, "typeRequest": `6`,
		"partners": `["1002","1003"]`, "data": `{"n":1}`,
	})
	check(run(12433, `{"groupId":"3003"}`), map[string]string{"name": `"requestGroupCall"`, "typeRequest": `5`, "partners": `[]`, "data": `null`})
	check(run(502, `{"callId":8,"hostCall":1001,"groupId":3003,"session":"gs","callType":1,"partners":[7],"rtpAddress":"a:1","codec":"[]","data":"raw"}`), map[string]string{
		"name": `"addUserGroupCall"`, "callId": `8`, "hostCall": `"1001"`, "groupId": `"3003"`, "session": `"gs"`,
		"callType": `1`, "partners": `["7"]`, "rtpAddress": `"a:1"`, "rtcpAddress": `"a:1"`, "codec": `"[]"`, "data": `"raw"`,
	})
	for signalType, name := range map[int]string{503: "answerGroupCall", 504: "cancelGroupCall", 505: "endGroupCall", 506: "ringRingGroupCall"} {
		check(run(signalType, `{"callId":8,"hostCall":1001,"groupId":3003,"session":"gs","callType":1,"status":2,"data":{"a":1}}`), map[string]string{
			"name": `"` + name + `"`, "callId": `8`, "hostCall": `"1001"`, "groupId": `"3003"`, "session": `"gs"`,
			"callType": `1`, "status": `2`, "data": `{"a":1}`,
		})
	}
	check(run(507, `{"callId":8,"hostCall":1001,"callType":1,"duration":120}`), map[string]string{
		"name": `"finishGroupCall"`, "hostCall": `"1001"`, "callType": `1`, "duration": `120`,
	})
	check(run(508, `{"callId":8,"hostCall":1001,"callType":1}`), map[string]string{"name": `"getGroupCallState"`, "hostCall": `"1001"`, "callType": `1`})
	check(run(509, `{"callId":8,"hostCall":1001,"userId":2002,"callstate":3,"audioState":1,"videostate":0,"params":{"p":1}}`), map[string]string{
		"name": `"pingGroupCall"`, "userId": `"2002"`, "callState": `3`, "audioState": `1`, "videoState": `0`, "params": `{"p":1}`,
	})
	check(run(510, `{"callId":8,"hostCall":1001,"callState":2}`), map[string]string{
		"name": `"broadcastGroupCallState"`, "userId": `""`, "callState": `2`, "videoState": `null`,
	})
	check(run(511, `{"callId":8,"hostCall":1001,"userId":"2002","params":{"j":1}}`), map[string]string{
		"name": `"joinGroupCall"`, "userId": `"2002"`, "data": `{"j":1}`,
	})
	check(run(512, `{"callId":8,"hostCall":1001}`), map[string]string{"name": `"shareScreenGroupCall"`, "hostCall": `"1001"`, "data": `null`})
	check(run(513, `{"groupId":3003,"callId":8,"hostCall":1001,"session":"gs","callType":1,"partners":["a"],"rtpAddress":"a:1","rtcpAddress":"b:2","codec":"[]","data":{"d":1}}`), map[string]string{
		"name": `"sendRequestGroupCall"`, "groupId": `"3003"`, "callId": `8`, "hostCall": `"1001"`, "session": `"gs"`,
		"partners": `["a"]`, "rtcpAddress": `"b:2"`, "data": `{"d":1}`,
	})
	check(run(514, `{"callId":8,"hostCall":1001,"callType":1,"data":{"d":1}}`), map[string]string{
		"name": `"notifyGroupCall"`, "hostCall": `"1001"`, "callType": `1`, "data": `{"d":1}`,
	})
}

// Every name the bridge uses is registered in the protocol package, and its
// params struct accepts the JSON the bridge produces.
func TestControllerSignalNamesExistInProtocol(t *testing.T) {
	registered := map[string]bool{}
	for _, name := range protocol.APINames() {
		registered[name] = true
	}
	g := loadGolden(t, "controller_golden.json")
	for _, c := range gArr(t, g, "signals") {
		for _, call := range gArr(t, c, "calls") {
			if name := gStr(call, "name"); !registered[name] {
				t.Errorf("signalling API %q is not registered in protocol", name)
			}
		}
	}
	// A real *protocol.API satisfies the adapter.
	bare := NewSignalingAPI(protocol.NewAPI(nil, nil), nil)
	if bare.CallEvents() != nil || bare.GetContext() != (CallContext{}) {
		t.Errorf("adapter without session: %+v", bare.GetContext())
	}
	sess := protocol.NewSession()
	sess.UID, sess.Language = "42", "en"
	source := &fakeEventSource{}
	api := NewSignalingAPI(protocol.NewAPI(sess, nil), source)
	if got := api.GetContext(); got.UID != "42" || got.Language != "en" || got.APIVersion != protocol.DefaultAPIVersion {
		t.Errorf("adapter context: %+v", got)
	}
	if api.CallEvents() != CallEventSource(source) {
		t.Error("adapter does not return its event source")
	}
	// The session is not logged in, so the request fails, but only after the
	// registry found the API and decoded the params the bridge produces.
	_, err := invokeAPI(context.Background(), api, "endVoiceCall", protocol.EndVoiceCallParams{CalleeID: "1", CallID: 2})
	if err == nil || strings.Contains(err.Error(), "invalid params") || strings.Contains(err.Error(), "unknown API") {
		t.Errorf("endVoiceCall through the adapter: %v", err)
	}
	if _, err := invokeAPI(context.Background(), api, "noSuchCallApi", struct{}{}); err == nil || !strings.Contains(err.Error(), "unknown API") {
		t.Errorf("unknown API through the adapter: %v", err)
	}
}

func TestControllerIpcMessagesGolden(t *testing.T) {
	g := loadGolden(t, "controller_golden.json")
	api := &fakeAPI{}
	ctrl := newGoldenController(g, api, ZaloCallControllerOptions{DisplayName: "Tester", Avatar: "https://a/me.jpg"})
	defer ctrl.Close()
	var events []any
	ctrl.SetEvents(ZaloCallControllerEvents{
		OnReady: func() { events = append(events, NewJSONObject("event", "ready")) },
		// JS hands the listener null or undefined; Go hands nil for both.
		OnCallEnded: func(d any) { events = append(events, withData(NewJSONObject("event", "call_ended"), d)) },
		OnCallStats: func(d any) { events = append(events, withData(NewJSONObject("event", "call_stats"), d)) },
		OnError:     func(err error) { events = append(events, NewJSONObject("event", "error", "message", err.Error())) },
	})
	appPath := filepath.Join(os.TempDir(), "zalo-call-golden")
	defer os.RemoveAll(appPath)
	sawInit := false
	for i, c := range gArr(t, g, "ipc") {
		events = []any{}
		ctrl.handleIpcMessage(gObj(c, "msg"))
		sent := drainSent(t, ctrl)
		want := gArr(t, c, "sent")
		// The bootstrap message carries host-specific values: check them here
		// and align them before comparing with the vector recorded on macOS.
		for j, m := range sent {
			data := gObj(m, "data")
			if gStr(m, "command") != "init" || j >= len(want) {
				continue
			}
			sawInit = true
			wantOS := "Windows"
			if runtime.GOOS == "darwin" {
				wantOS = "macOS"
			}
			if data.GetString("osInfo") != wantOS {
				t.Errorf("osInfo = %q, want %q", data.GetString("osInfo"), wantOS)
			}
			for _, key := range []string{"logPath", "zrtcLogPath", "dumpPath"} {
				if data.GetString(key) != appPath {
					t.Errorf("%s = %q, want %q", key, data.GetString(key), appPath)
				}
			}
			if fi, err := os.Stat(appPath); err != nil || !fi.IsDir() {
				t.Errorf("log directory not created: %v", err)
			}
			wantData := gObj(want[j], "data")
			for _, key := range []string{"osInfo", "logPath", "zrtcLogPath", "dumpPath"} {
				data.Set(key, jsValueOrNil(jsGet(wantData, key)))
			}
		}
		what := "ipc[" + jsToString(i) + "] " + Stringify(gObj(c, "msg"))
		assertSameJSON(t, what+" sent", sent, want)
		wantEvents := gArr(t, c, "events")
		for _, e := range wantEvents {
			if obj, ok := e.(*JSONObject); ok && obj.Has("data") && jsNullish(jsGet(obj, "data")) {
				obj.Delete("data")
			}
		}
		assertSameJSON(t, what+" events", events, wantEvents)
	}
	if !sawInit {
		t.Error("the bootstrap init message was never sent")
	}
	if !ctrl.IsReady() {
		t.Error("not ready after a ready message")
	}
}

func withData(o *JSONObject, data any) *JSONObject {
	if data != nil {
		o.Set("data", data)
	}
	return o
}

func TestControllerServerTime(t *testing.T) {
	ctrl := NewZaloCallController(&fakeAPI{}, ZaloCallControllerOptions{})
	defer ctrl.Close()
	for _, msg := range []*JSONObject{
		NewJSONObject("type", "request", "command", "serverTime"),
		NewJSONObject("type", "serverTime"),
	} {
		before := time.Now().UnixMilli()
		ctrl.handleIpcMessage(msg)
		sent := drainSent(t, ctrl)
		if len(sent) != 1 {
			t.Fatalf("%s: %d replies", msg, len(sent))
		}
		reply := sent[0].(*JSONObject)
		ts := jsToInt64(jsToNumber(jsGet(reply.GetObject("data"), "timestamp")))
		if reply.GetString("type") != "response" || reply.GetString("command") != "serverTime" || ts < before || ts > time.Now().UnixMilli() {
			t.Errorf("serverTime reply: %s", reply)
		}
	}
}

func TestControllerForwardCallEventGolden(t *testing.T) {
	g := loadGolden(t, "controller_golden.json")
	ctrl := newGoldenController(g, &fakeAPI{}, ZaloCallControllerOptions{})
	defer ctrl.Close()
	var events []any
	ctrl.SetEvents(ZaloCallControllerEvents{
		OnIncomingCall: func(info *ParsedIncomingCallInfo) {
			events = append(events, NewJSONObject("event", "incoming_call", "callId", info.CallID, "callerId", info.CallerID))
		},
	})
	injected := 0
	for i, c := range gArr(t, g, "forward") {
		events = []any{}
		ev := InitializeCallEvent(gObj(c, "data"), gStr(c, "act"), gStr(c, "actType"))
		if err := ctrl.ForwardCallEvent(ev); err != nil {
			t.Fatal(err)
		}
		sent := drainSent(t, ctrl)
		if len(sent) == 2 {
			injected++
		}
		what := "forward[" + jsToString(i) + "] " + gStr(c, "act")
		assertSameJSON(t, what+" sent", sent, jsGet(c, "sent"))
		assertSameJSON(t, what+" events", events, jsGet(c, "events"))
	}
	if injected == 0 {
		t.Error("no case exercised the synthetic ring_ring")
	}
}

func TestControllerMakeGroupCallGolden(t *testing.T) {
	g := loadGolden(t, "controller_golden.json")
	ctrl := newGoldenController(g, &fakeAPI{}, ZaloCallControllerOptions{})
	defer ctrl.Close()
	for i, c := range gArr(t, g, "groupCalls") {
		o := gObj(c, "options")
		opts := MakeDesktopGroupCallOptions{
			GroupID:     jsToString(jsGet(o, "groupId")),
			GroupName:   gStr(o, "groupName"),
			GroupAvatar: gStr(o, "groupAvatar"),
			IsVideoCall: gBool(o, "isVideoCall"),
			CallType:    gIntPtr(o, "callType"),
		}
		if gHas(o, "partners") {
			for _, p := range gArr(t, o, "partners") {
				opts.Partners = append(opts.Partners, jsToString(p))
			}
		}
		if gHas(o, "members") {
			for _, m := range gArr(t, o, "members") {
				opts.Members = append(opts.Members, DesktopGroupCallMember{ID: jsToString(jsGet(m, "id")), Name: gStr(m, "name"), Avatar: gStr(m, "avatar")})
			}
		}
		if err := ctrl.MakeGroupCall(opts); err != nil {
			t.Fatal(err)
		}
		assertSameJSON(t, "groupCalls["+jsToString(i)+"]", drainSent(t, ctrl), jsGet(c, "sent"))
	}
}

// --- behaviour tests with fakes

func newFakeController(t *testing.T, options ZaloCallControllerOptions) (*ZaloCallController, *fakeAPI, *sessionFactory) {
	t.Helper()
	api := &fakeAPI{ctx: CallContext{UID: "5550001112223334445", APIVersion: 671, Language: "vi"}, response: `{}`, source: &fakeEventSource{}}
	factory := &sessionFactory{}
	options.SessionFactory = factory.new
	dir := shortSocketDir(t)
	options.ReceiveSocketPath = filepath.Join(dir, "r")
	options.SendSocketPath = filepath.Join(dir, "s")
	ctrl := NewZaloCallController(api, options)
	t.Cleanup(func() {
		ctrl.Close()
		waitDone(t, "controller goroutines", ctrl.Wait)
	})
	return ctrl, api, factory
}

func incomingEvent(callID int) *JSONObject {
	return InitializeCallEvent(NewJSONObject("callId", callID, "uidN", "6660001112223334445", "rtpIP", "1.1.1.1:1"), "request", "voip").Object()
}

func TestControllerMakeCall(t *testing.T) {
	var params []*ZaloCallConnectionParams
	ctrl, _, factory := newFakeController(t, ZaloCallControllerOptions{
		ZaloRtcSessionOptions: ZaloRtcSessionOptions{PacketMode: 2, SignalingOnly: true},
		Events: ZaloCallControllerEvents{
			OnConnectionParams: func(p *ZaloCallConnectionParams) { params = append(params, p) },
		},
	})
	ctx := context.Background()
	if ctrl.GetActiveSession() != nil {
		t.Fatal("active session before any call")
	}

	// Voice call.
	got, err := ctrl.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "123"})
	if err != nil {
		t.Fatal(err)
	}
	s1 := factory.get(0)
	if s1.calls() != "start:123" || s1.outgoingOpts.CallType != CallTypeAudio || s1.outgoingOpts.OffCameraAtStart {
		t.Errorf("voice call: %s %+v", s1.calls(), s1.outgoingOpts)
	}
	if s1.options.PacketMode != 2 || !s1.options.SignalingOnly || s1.api == nil {
		t.Errorf("session options not passed through: %+v", s1.options)
	}
	if len(params) != 1 || params[0] != got || ctrl.GetActiveSession() != RtcSession(s1) {
		t.Errorf("connection_params / active session after MakeCall")
	}

	// Video call with the camera off: ends the previous call first.
	if _, err := ctrl.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "456", IsVideoCall: true, EnableCamera: Ptr(false)}); err != nil {
		t.Fatal(err)
	}
	s2 := factory.get(1)
	if s1.calls() != "start:123,end:new_call" {
		t.Errorf("previous session: %s", s1.calls())
	}
	if s2.outgoingOpts.CallType != CallTypeVideo || !s2.outgoingOpts.OffCameraAtStart || ctrl.GetActiveSession() != RtcSession(s2) {
		t.Errorf("video call options: %+v", s2.outgoingOpts)
	}
	// Video call with the camera on (EnableCamera nil or true).
	ctrl.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "789", IsVideoCall: true, EnableCamera: Ptr(true)})
	if s3 := factory.get(2); s3.outgoingOpts.OffCameraAtStart {
		t.Error("camera off although EnableCamera is true")
	}
	// A voice call never starts "camera off".
	ctrl.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "789", EnableCamera: Ptr(false)})
	if s4 := factory.get(3); s4.outgoingOpts.OffCameraAtStart {
		t.Error("OffCameraAtStart on a voice call")
	}

	// A failing session: the error comes back and no connection_params fires.
	before := len(params)
	factoryErr := errors.New("zalo call: boom")
	ctrl.options.SessionFactory = func(api SignalingAPI, o ZaloRtcSessionOptions) RtcSession {
		s := factory.new(api, o).(*fakeSession)
		s.err = factoryErr
		return s
	}
	if _, err := ctrl.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "000"}); !errors.Is(err, factoryErr) {
		t.Errorf("failing call: %v", err)
	}
	if len(params) != before {
		t.Error("connection_params fired for a failed call")
	}
}

func TestControllerIncomingCallSessions(t *testing.T) {
	ctrl, _, factory := newFakeController(t, ZaloCallControllerOptions{})
	ctx := context.Background()

	// Ring: creates a session; accepting the same call reuses it.
	info, err := ctrl.RingIncomingCall(ctx, incomingEvent(11))
	if err != nil || info.CallID != 11 || info.CallerID != "6660001112223334445" {
		t.Fatalf("ring: %+v %v", info, err)
	}
	if _, err := ctrl.AcceptIncomingCall(ctx, incomingEvent(11), AcceptIncomingCallOptions{SkipRingRing: true}); err != nil {
		t.Fatal(err)
	}
	s1 := factory.get(0)
	if factory.count() != 1 || s1.calls() != "ring,accept" || !s1.acceptOpts.SkipRingRing {
		t.Fatalf("same call: %d sessions, %s", factory.count(), s1.calls())
	}

	// A different call while busy: the busy session is ended and replaced.
	if _, err := ctrl.RingIncomingCall(ctx, incomingEvent(22)); err != nil {
		t.Fatal(err)
	}
	s2 := factory.get(1)
	if s1.calls() != "ring,accept,end:new_incoming_call" || s2 == nil || s2.calls() != "ring" || ctrl.GetActiveSession() != RtcSession(s2) {
		t.Fatalf("new incoming while busy: s1=%s", s1.calls())
	}
	if _, err := ctrl.AcceptIncomingCall(ctx, incomingEvent(33), AcceptIncomingCallOptions{}); err != nil {
		t.Fatal(err)
	}
	s3 := factory.get(2)
	if s2.calls() != "ring,end:accept_new_incoming_call" || s3.calls() != "accept" {
		t.Fatalf("accept another call while ringing: s2=%s s3=%s", s2.calls(), s3.calls())
	}

	// An ended session is not reused.
	s3.set(ZaloRtcSessionStateEnded, 33)
	if _, err := ctrl.RingIncomingCall(ctx, incomingEvent(33)); err != nil {
		t.Fatal(err)
	}
	if factory.count() != 4 || s3.calls() != "accept" {
		t.Fatalf("ended session reused: %d sessions, s3=%s", factory.count(), s3.calls())
	}
	// An idle session is reused whatever its call ID.
	s4 := factory.get(3)
	s4.set(ZaloRtcSessionStateIdle, 0)
	if _, err := ctrl.AcceptIncomingCall(ctx, incomingEvent(44), AcceptIncomingCallOptions{}); err != nil {
		t.Fatal(err)
	}
	if factory.count() != 4 || s4.calls() != "ring,accept" {
		t.Fatalf("idle session not reused: %d sessions, s4=%s", factory.count(), s4.calls())
	}

	// Reject uses the active session ...
	if err := ctrl.RejectIncomingCall(ctx, incomingEvent(55), RejectIncomingCallOptions{Status: Ptr(7)}); err != nil {
		t.Fatal(err)
	}
	if s4.calls() != "ring,accept,reject" || *s4.rejectOpts.Status != 7 {
		t.Fatalf("reject with active session: %s", s4.calls())
	}
	// ... reconnect and handoff too.
	if p, err := ctrl.ReconnectUdp(ctx, ReconnectUdpOptions{SkipUDPHandshake: true}); err != nil || p == nil {
		t.Fatal(err)
	}
	if b, err := ctrl.HandoffUdpToExternal(Ptr(uint32(99))); err != nil || b == nil || *s4.handoffToken != 99 {
		t.Fatal(err)
	}
	if s4.calls() != "ring,accept,reject,reconnect:skip,handoff" {
		t.Fatalf("session calls: %s", s4.calls())
	}
}

func TestControllerWithoutActiveSession(t *testing.T) {
	ctrl, _, factory := newFakeController(t, ZaloCallControllerOptions{})
	ctx := context.Background()
	if p, err := ctrl.ReconnectUdp(ctx, ReconnectUdpOptions{}); p != nil || err != nil {
		t.Errorf("ReconnectUdp without a session: %v %v", p, err)
	}
	if b, err := ctrl.HandoffUdpToExternal(nil); b != nil || err != nil {
		t.Errorf("HandoffUdpToExternal without a session: %v %v", b, err)
	}
	// Reject uses a throw-away session that does not become active.
	if err := ctrl.RejectIncomingCall(ctx, incomingEvent(1), RejectIncomingCallOptions{}); err != nil {
		t.Fatal(err)
	}
	if factory.count() != 1 || factory.get(0).calls() != "reject" || ctrl.GetActiveSession() != nil {
		t.Errorf("throw-away reject session: %d sessions", factory.count())
	}

	// No factory at all: a clear error instead of a nil dereference.
	bare := NewZaloCallController(&fakeAPI{}, ZaloCallControllerOptions{})
	defer bare.Close()
	prev := DefaultRtcSessionFactory
	DefaultRtcSessionFactory = nil
	defer func() { DefaultRtcSessionFactory = prev }()
	if _, err := bare.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "1"}); err == nil || !strings.HasPrefix(err.Error(), "zalo call:") {
		t.Errorf("MakeCall without a factory: %v", err)
	}
	if err := bare.RejectIncomingCall(ctx, incomingEvent(1), RejectIncomingCallOptions{}); err == nil {
		t.Error("RejectIncomingCall without a factory succeeded")
	}
	// The package default is used when the options carry none.
	DefaultRtcSessionFactory = factory.new
	if _, err := bare.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "1"}); err != nil {
		t.Errorf("MakeCall with DefaultRtcSessionFactory: %v", err)
	}
}

func TestControllerMakeGroupCallRtc(t *testing.T) {
	ctrl, _, factory := newFakeController(t, ZaloCallControllerOptions{})
	ctx := context.Background()
	ctrl.MakeCall(ctx, MakeDesktopCallOptions{CalleeID: "1"})

	_, err := ctrl.MakeGroupCallRtc(ctx, MakeDesktopGroupCallOptions{
		GroupID: "3003", GroupName: "Team", GroupAvatar: "g.jpg", IsVideoCall: true, EnableCamera: Ptr(false),
		Members:  []DesktopGroupCallMember{{ID: "1002", Name: "Bob", Avatar: "b.jpg"}, {ID: "1003"}},
		Partners: []string{"ignored"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := factory.get(0).calls(); got != "start:1,end:new_group_call" {
		t.Errorf("previous session: %s", got)
	}
	s := factory.get(1)
	o := s.groupOpts
	if s.groupID != "3003" || o.CallType != CallTypeGroupVideo || o.GroupName != "Team" || o.GroupAvatar != "g.jpg" || !o.OffCameraAtStart ||
		strings.Join(o.Partners, ",") != "1002,1003" || len(o.PartnerInfo) != 2 || o.PartnerInfo[0].Name != "Bob" || o.PartnerInfo[0].Avatar != "b.jpg" {
		t.Errorf("group call options: %q %+v", s.groupID, o)
	}

	// Partners are used when there are no members; CallType wins over
	// IsVideoCall; OffCameraAtStart wins over EnableCamera.
	ctrl.MakeGroupCallRtc(ctx, MakeDesktopGroupCallOptions{
		GroupID: "3003", IsVideoCall: true, CallType: Ptr(CallTypeGroupAudio), Partners: []string{"7", "8"},
		EnableCamera: Ptr(false), OffCameraAtStart: Ptr(true),
	})
	o = factory.get(2).groupOpts
	if o.CallType != CallTypeGroupAudio || strings.Join(o.Partners, ",") != "7,8" || !o.OffCameraAtStart {
		t.Errorf("group call options 2: %+v", o)
	}
	ctrl.MakeGroupCallRtc(ctx, MakeDesktopGroupCallOptions{GroupID: "3003", CallType: Ptr(CallTypeVideo), OffCameraAtStart: Ptr(false), EnableCamera: Ptr(false)})
	if o = factory.get(3).groupOpts; o.CallType != CallTypeGroupVideo || o.OffCameraAtStart {
		t.Errorf("group call options 3: %+v", o)
	}
}

func TestControllerRelaysSessionEvents(t *testing.T) {
	var got []string
	ctrl, _, factory := newFakeController(t, ZaloCallControllerOptions{})
	ctrl.SetEvents(ZaloCallControllerEvents{
		OnCallEnded:        func(d any) { got = append(got, "call_ended:"+Stringify(d)) },
		OnError:            func(err error) { got = append(got, "error:"+err.Error()) },
		OnActive:           func(p *ZaloCallConnectionParams) { got = append(got, "active:"+p.SessID) },
		OnState:            func(s ZaloRtcSessionState) { got = append(got, "state:"+string(s)) },
		OnAudioFrame:       func(f ZaloRtcAudioFrameEvent) { got = append(got, "audio:"+string(f.Payload)) },
		OnVideoFrame:       func(f ZaloRtcVideoFrameEvent) { got = append(got, "video:"+string(f.Payload)) },
		OnVideoAnnexBFrame: func(f ZaloRtcVideoAnnexBFrameEvent) { got = append(got, "annexb:"+string(f.AnnexB)) },
		OnMediaStateChange: func(e ZaloRtcMediaStateChangeEvent) { got = append(got, "media:"+e.RawAct) },
		OnGroupPartnerSync: func(p []GroupCallPartnerInfo) { got = append(got, "partners:"+p[0].ID) },
		OnPliRequest:       func(e PliRequestEvent) { got = append(got, "pli") },
	})
	ctrl.MakeCall(context.Background(), MakeDesktopCallOptions{CalleeID: "1"})
	ev := factory.get(0).events
	ev.OnState(ZaloRtcSessionStateRinging)
	ev.OnActive(&ZaloCallConnectionParams{SessID: "s1"})
	ev.OnAudioFrame(IncomingAudioFrameEvent{Payload: []byte("a")})
	ev.OnVideoFrame(IncomingVideoFrameEvent{Payload: []byte("v")})
	ev.OnVideoAnnexBFrame(IncomingVideoAnnexBFrameEvent{AnnexB: []byte("b")})
	ev.OnMediaStateChange(ZaloCallMediaStateEvent{RawAct: "mute_audio"})
	ev.OnGroupPartnerSync([]GroupCallPartnerInfo{{ID: "p1"}})
	ev.OnPliRequest(PliRequestEvent{Timestamp: 1})
	ev.OnError(errors.New("zalo call: udp"))
	ev.OnEnded("remote_end")
	want := `state:ringing|active:s1|audio:a|video:v|annexb:b|media:mute_audio|partners:p1|pli|error:zalo call: udp|call_ended:{"reason":"remote_end"}`
	if strings.Join(got, "|") != want {
		t.Errorf("relayed events:\n got %s\nwant %s", strings.Join(got, "|"), want)
	}
	// Events with no callback installed are dropped, not a nil call.
	ctrl.SetEvents(ZaloCallControllerEvents{})
	ev.OnState(ZaloRtcSessionStateActive)
	ev.OnEnded("x")
	ev.OnError(errors.New("x"))
}

// TestControllerLifecycle runs the controller against a fake engine process
// on real sockets: start, bootstrap, signalling round trip, call event
// forwarding, stop.
func TestControllerLifecycle(t *testing.T) {
	var mu sync.Mutex
	ready := 0
	var errs []error
	ctrl, api, factory := newFakeController(t, ZaloCallControllerOptions{DisplayName: "Me"})
	ctrl.SetEvents(ZaloCallControllerEvents{
		OnReady: func() { mu.Lock(); ready++; mu.Unlock() },
		OnError: func(err error) { mu.Lock(); errs = append(errs, err); mu.Unlock() },
	})
	readyCount := func() int { mu.Lock(); defer mu.Unlock(); return ready }

	if ctrl.IsReady() {
		t.Fatal("ready before Start")
	}
	if err := ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	if !ctrl.IsReady() || readyCount() != 1 || api.source.count() != 1 {
		t.Fatalf("after Start: ready=%v events=%d listeners=%d", ctrl.IsReady(), readyCount(), api.source.count())
	}
	if err := ctrl.Start(); err == nil {
		t.Error("second Start succeeded")
	}
	if api.source.count() != 1 {
		t.Errorf("%d call event listeners after a failed second Start", api.source.count())
	}

	// The engine connects: it gets the bootstrap config and ready fires again.
	peer := dialPeer(t, ctrl.Transport)
	init := peer.readMessage()
	local := init.GetObject("data").GetObject("local")
	if init.GetString("type") != "update" || init.GetString("command") != "init" ||
		local.GetString("id") != "5550001112223334445" || local.GetString("name") != "Me" ||
		gInt(init.GetObject("data"), "clientVersion") != 671 || init.GetObject("data").GetString("language") != "vi" {
		t.Errorf("bootstrap: %s", init)
	}
	defer os.RemoveAll(init.GetObject("data").GetString("logPath"))
	eventually(t, "second ready", func() bool { return readyCount() == 2 })

	// The engine asks for a signalling call and gets the result back.
	api.mu.Lock()
	api.response = `{"ended":true}`
	api.mu.Unlock()
	peer.writeMessage(NewJSONObject("type", "sendSignal", "command", 406, "data",
		NewJSONObject("seqId", 5, "params", `{"calleeId":"123","callId":77}`)))
	reply := peer.readMessage()
	if got := reply.String(); got != `{"type":"recvSignal","command":406,"data":{"ended":true,"type":406,"seqId":5,"errorCode":0,"errorMessage":"Successful."}}` {
		t.Errorf("recvSignal: %s", got)
	}
	if calls := api.snapshot(); len(calls) != 1 || calls[0].Name != "endVoiceCall" || calls[0].Params.GetString("calleeId") != "123" {
		t.Errorf("API calls: %+v", calls)
	}

	// A failing signalling call is reported to the engine and as an error event.
	api.mu.Lock()
	api.err = errors.New("zalo_personal: endVoiceCall: missing callId")
	api.mu.Unlock()
	peer.writeMessage(NewJSONObject("type", "sendSignal", "command", 406, "data", NewJSONObject("seqId", 6, "params", NewJSONObject("calleeId", "123"))))
	reply = peer.readMessage()
	if got := reply.String(); got != `{"type":"recvSignal","command":406,"data":{"type":406,"seqId":6,"errorCode":-1,"errorMessage":"zalo_personal: endVoiceCall: missing callId"}}` {
		t.Errorf("failed recvSignal: %s", got)
	}
	mu.Lock()
	if len(errs) != 1 {
		t.Errorf("error events: %v", errs)
	}
	errs = nil
	mu.Unlock()

	// Invalid params JSON: an error event and no reply (as in JS).
	peer.writeMessage(NewJSONObject("type", "sendSignal", "command", 406, "data", NewJSONObject("seqId", 7, "params", "{not json")))
	eventually(t, "params error", func() bool { mu.Lock(); defer mu.Unlock(); return len(errs) == 1 })

	// serverTime request.
	peer.writeMessage(NewJSONObject("type", "request", "command", "serverTime"))
	if reply = peer.readMessage(); reply.GetString("command") != "serverTime" {
		t.Errorf("serverTime reply: %s (a reply to the invalid sendSignal?)", reply)
	}

	// A WebSocket call event is forwarded to the engine as a control message.
	api.source.emit(InitializeCallEvent(NewJSONObject("callId", 9), "ringring", "voip"))
	control := peer.readMessage()
	if got := control.String(); got != `{"type":"control","data":{"act":"ring_ring","act_type":"voip","inCallStatus":"zalo","data":{"callId":9,"id":9}}}` {
		t.Errorf("control: %s", got)
	}

	// Stop: ends the call, unsubscribes, closes the IPC channel.
	ctrl.MakeCall(context.Background(), MakeDesktopCallOptions{CalleeID: "1"})
	if err := ctrl.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, "controller goroutines", ctrl.Wait)
	if ctrl.IsReady() || ctrl.GetActiveSession() != nil || api.source.count() != 0 || ctrl.Transport.IsConnected() {
		t.Errorf("after Stop: ready=%v listeners=%d", ctrl.IsReady(), api.source.count())
	}
	if got := factory.get(0).calls(); got != "start:1,end:controller_stop" {
		t.Errorf("session after Stop: %s", got)
	}
	if _, err := os.Stat(ctrl.Transport.SendSocketPath); !os.IsNotExist(err) {
		t.Errorf("socket file after Stop: %v", err)
	}
	// Call events no longer reach the controller.
	api.source.emit(InitializeCallEvent(NewJSONObject("callId", 9), "end", "voip"))
	if sent := drainSent(t, ctrl); len(sent) != 0 {
		t.Errorf("event forwarded after Stop: %v", sent)
	}

	// The controller can be started again.
	if err := ctrl.Start(); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if !ctrl.IsReady() || api.source.count() != 1 {
		t.Error("not ready after restart")
	}
	api.mu.Lock()
	api.err = nil
	api.mu.Unlock()
	peer2 := dialPeer(t, ctrl.Transport)
	if m := peer2.readMessage(); m.GetString("command") != "init" {
		t.Errorf("bootstrap after restart: %s", m)
	}
	peer2.writeMessage(NewJSONObject("type", "sendSignal", "command", 409, "data", NewJSONObject("seqId", 8, "params", NewJSONObject("calleeId", "1", "callId", 2))))
	if m := peer2.readMessage(); m.GetString("type") != "recvSignal" || gInt(m.GetObject("data"), "errorCode") != 0 {
		t.Errorf("signalling after restart: %s", m)
	}
}

func TestControllerAutoForwardDisabled(t *testing.T) {
	ctrl, api, _ := newFakeController(t, ZaloCallControllerOptions{AutoForwardCallEvents: Ptr(false)})
	if err := ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	if api.source.count() != 0 {
		t.Error("listener attached although AutoForwardCallEvents is false")
	}
	// No event source at all is fine too.
	api2 := &fakeAPI{}
	dir := shortSocketDir(t)
	ctrl2 := NewZaloCallController(api2, ZaloCallControllerOptions{ZaloCallTransportOptions: ZaloCallTransportOptions{
		ReceiveSocketPath: filepath.Join(dir, "r"), SendSocketPath: filepath.Join(dir, "s"),
	}})
	if err := ctrl2.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ctrl2.Close(); err != nil {
		t.Fatal(err)
	}
	waitDone(t, "controller goroutines", ctrl2.Wait)
}

// Stop cancels a signalling request that is still in flight: its goroutine
// exits and no reply is queued.
func TestControllerStopCancelsInFlightSignal(t *testing.T) {
	base := runtime.NumGoroutine()
	ctrl, api, _ := newFakeController(t, ZaloCallControllerOptions{})
	api.block = make(chan struct{}) // never closed: only ctx can release the call
	if err := ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		ctrl.handleIpcMessage(NewJSONObject("type", "sendSignal", "command", 406, "data", NewJSONObject("seqId", i, "params", NewJSONObject("calleeId", "1", "callId", 2))))
	}
	eventually(t, "calls in flight", func() bool { return len(api.snapshot()) == 3 })
	if err := ctrl.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, "controller goroutines", ctrl.Wait)
	if sent := drainSent(t, ctrl); len(sent) != 0 {
		t.Errorf("replies queued after Stop: %v", sent)
	}
	eventually(t, "goroutines to exit", func() bool { return runtime.NumGoroutine() <= base })
}

func TestControllerStopFromCallback(t *testing.T) {
	ctrl, _, _ := newFakeController(t, ZaloCallControllerOptions{})
	stopped := make(chan struct{})
	var once sync.Once
	ctrl.SetEvents(ZaloCallControllerEvents{
		OnIpcMessage: func(*JSONObject) {
			once.Do(func() {
				ctrl.Stop(context.Background()) // on the IPC reader goroutine
				close(stopped)
			})
		},
	})
	if err := ctrl.Start(); err != nil {
		t.Fatal(err)
	}
	peer := dialPeer(t, ctrl.Transport)
	peer.readMessage() // bootstrap
	peer.writeMessage(NewJSONObject("type", "endCall"))
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop from a callback deadlocked")
	}
	waitDone(t, "controller goroutines", ctrl.Wait)
}

func TestNormalizeControlAct(t *testing.T) {
	for in, want := range map[string]string{
		"ringring": "ring_ring", "end": "end_call", "endcall": "end_call", "answerack": "answer_ack",
		"group_ringring": "group_ring_ring", "group_end": "group_end_call", "group_endcall": "group_end_call",
		"request": "request", "ring_ring": "ring_ring", "": "",
	} {
		if got := normalizeControlAct(in); got != want {
			t.Errorf("normalizeControlAct(%q) = %q, want %q", in, got, want)
		}
	}
}
