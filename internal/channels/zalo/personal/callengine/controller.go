package callengine

// Port of call-engine/ZaloCallController.js (@softtynet/zca-js 2.3.12).
//
// JS name -> Go name
//
//	ZaloCallControllerOptions        -> ZaloCallControllerOptions
//	MakeDesktopCallOptions           -> MakeDesktopCallOptions
//	MakeDesktopGroupCallOptions      -> MakeDesktopGroupCallOptions (+ DesktopGroupCallMember)
//	ZaloCallSignalPayload            -> (dynamic: *JSONObject)
//	ZaloCallControllerEvents         -> ZaloCallControllerEvents (struct of callbacks)
//	class ZaloCallController         -> ZaloCallController, NewZaloCallController
//	  transport                      -> Transport
//	  isReady                        -> IsReady
//	  getActiveSession               -> GetActiveSession
//	  start                          -> Start
//	  makeCall                       -> MakeCall
//	  ringIncomingCall               -> RingIncomingCall
//	  acceptIncomingCall             -> AcceptIncomingCall
//	  reconnectUdp                   -> ReconnectUdp
//	  rejectIncomingCall             -> RejectIncomingCall
//	  handoffUdpToExternal           -> HandoffUdpToExternal
//	  makeGroupCall                  -> MakeGroupCall
//	  makeGroupCallRtc               -> MakeGroupCallRtc
//	  forwardCallEvent               -> ForwardCallEvent
//	  stop                           -> Stop (Close = Stop with a background context)
//	  (private) createAndBindSession -> createAndBindSession
//	  (private) sendBootstrapConfig  -> sendBootstrapConfig
//	  (private) handleIpcMessage     -> handleIpcMessage
//	  (private) handleSignalFromEngine -> handleSignalFromEngine / dispatchSignal
//	  (private) normalizeControlAct  -> normalizeControlAct
//	  (private) attach/detachCallEventListener -> attachCallEventListener / detachCallEventListener
//	createCallControllerFactory (index.js) -> NewZaloCallController
//
// Events are callbacks (ZaloCallControllerEvents), one optional function per
// JS event name; a nil function drops the event. They run on the goroutine
// that produced the event (IPC reader, signalling worker, session) and must
// not block for long. Stop / Close may be called from inside a callback. The
// JS "close" event is declared upstream but never emitted, so it has no Go
// counterpart.
//
// The controller owns Transport's callbacks (it installs them in
// NewZaloCallController); do not call Transport.SetEvents yourself, use the
// controller events instead (OnReady, OnIpcMessage, OnError).

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// ZaloCallControllerOptions configure a ZaloCallController. They include the
// transport options and the options of every RTC session it creates.
type ZaloCallControllerOptions struct {
	ZaloCallTransportOptions
	ZaloRtcSessionOptions

	// SpawnProcess is kept for parity (JS default false); upstream never
	// reads it, the pure RTC session is always used.
	SpawnProcess bool
	// AutoForwardCallEvents (default true) subscribes to the SignalingAPI's
	// call events on Start and forwards each one with ForwardCallEvent.
	AutoForwardCallEvents *bool
	// DisplayName is the current account's display name (default "Zalo User").
	DisplayName string
	// Avatar is the current account's avatar URL.
	Avatar string
	// Lang is the UI language ("vi" or "en"; default: the API context
	// language, then "vi").
	Lang string

	// SessionFactory creates RTC sessions (default DefaultRtcSessionFactory).
	SessionFactory RtcSessionFactory
	// Events are the controller's event callbacks (see also SetEvents).
	Events ZaloCallControllerEvents
}

// MakeDesktopCallOptions are the inputs of MakeCall.
type MakeDesktopCallOptions struct {
	CalleeID     string
	CalleeName   string
	CalleeAvatar string
	IsVideoCall  bool
	// EnableCamera false on a video call starts it with the camera off
	// (nil = camera on).
	EnableCamera *bool
}

// DesktopGroupCallMember is one invited member of a group call.
type DesktopGroupCallMember struct {
	ID     string
	Name   string
	Avatar string
}

// MakeDesktopGroupCallOptions are the inputs of MakeGroupCall and
// MakeGroupCallRtc.
type MakeDesktopGroupCallOptions struct {
	GroupID     string
	GroupName   string
	GroupAvatar string
	IsVideoCall bool
	// CallType, when set, decides audio / video instead of IsVideoCall
	// (CallTypeGroupVideo or CallTypeVideo = video).
	CallType     *int
	EnableCamera *bool
	// OffCameraAtStart defaults to "video call with EnableCamera == false".
	OffCameraAtStart *bool
	// Partners are member IDs; used when Members is empty.
	Partners []string
	Members  []DesktopGroupCallMember
}

// ZaloCallControllerEvents are the controller's event callbacks (JS event
// names: ready, ipc_message, signal_sent, signal_response, connection_params,
// incoming_call, active, state, audio_frame, video_frame, video_annexb_frame,
// media_state_change, group_partner_sync, pli_request, call_ended,
// call_stats, error).
type ZaloCallControllerEvents struct {
	OnReady func()
	// OnIpcMessage sees every message from the `ZaloCall` process.
	OnIpcMessage func(message *JSONObject)
	// OnSignalSent: the engine asked for signalling API `signalType`
	// (401..418, 501..514) with these params.
	OnSignalSent func(signalType int, seqID int64, params *JSONObject)
	// OnSignalResponse: the API answered; response is a dynamic JSON value.
	OnSignalResponse   func(signalType int, seqID int64, response any)
	OnConnectionParams func(params *ZaloCallConnectionParams)
	// OnIncomingCall: a forwarded call event was an incoming call request.
	OnIncomingCall     func(info *ParsedIncomingCallInfo)
	OnActive           func(params *ZaloCallConnectionParams)
	OnState            func(state ZaloRtcSessionState)
	OnAudioFrame       func(frame ZaloRtcAudioFrameEvent)
	OnVideoFrame       func(frame ZaloRtcVideoFrameEvent)
	OnVideoAnnexBFrame func(frame ZaloRtcVideoAnnexBFrameEvent)
	OnMediaStateChange func(event ZaloRtcMediaStateChangeEvent)
	OnGroupPartnerSync func(partners []GroupCallPartnerInfo)
	OnPliRequest       func(event PliRequestEvent)
	// OnCallEnded: data is a *JSONObject {reason} when the RTC session ended,
	// or the `data` of an "endCall" IPC message.
	OnCallEnded func(data any)
	// OnCallStats: the `data` of a "stats" IPC message.
	OnCallStats func(data any)
	OnError     func(err error)
}

// ZaloCallController orchestrates calls: it owns the active RTC session
// (RtcSession, pure Go UDP + SRTP) and the local IPC channel
// (ZaloCallTransport) that a custom UI or an external `ZaloCall` engine can
// attach to, without depending on the Zalo PC application.
//
// Over IPC it answers the engine's requests (serverTime, getAliasName),
// bridges its `sendSignal` messages to the Zalo signalling APIs and returns
// the results as `recvSignal`, and forwards WebSocket call events to it as
// `control` messages.
type ZaloCallController struct {
	// Transport is the IPC transport (read-only).
	Transport *ZaloCallTransport

	api     SignalingAPI
	options ZaloCallControllerOptions

	mu                sync.Mutex
	events            ZaloCallControllerEvents
	activeSession     RtcSession
	isEngineReady     bool
	removeListener    func()
	ringNotifiedCalls map[int64]struct{}
	ctx               context.Context // cancelled by Stop; scopes signalling calls
	cancel            context.CancelFunc

	wg sync.WaitGroup
}

// NewZaloCallController creates a controller. Nothing is opened until Start.
func NewZaloCallController(api SignalingAPI, options ZaloCallControllerOptions) *ZaloCallController {
	c := &ZaloCallController{
		api:               api,
		options:           options,
		events:            options.Events,
		ringNotifiedCalls: map[int64]struct{}{},
		Transport:         NewZaloCallTransport(options.ZaloCallTransportOptions),
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.Transport.SetEvents(ZaloCallTransportEvents{
		OnClientConnected: func() {
			c.mu.Lock()
			c.isEngineReady = true
			c.mu.Unlock()
			c.sendBootstrapConfig()
			if fn := c.getEvents().OnReady; fn != nil {
				fn()
			}
		},
		OnMessage: c.handleIpcMessage,
		OnError:   c.emitError,
	})
	return c
}

// SetEvents installs the event callbacks, replacing the previous ones.
func (c *ZaloCallController) SetEvents(events ZaloCallControllerEvents) {
	c.mu.Lock()
	c.events = events
	c.mu.Unlock()
}

func (c *ZaloCallController) getEvents() ZaloCallControllerEvents {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.events
}

func (c *ZaloCallController) emitError(err error) {
	if err == nil {
		return
	}
	if fn := c.getEvents().OnError; fn != nil {
		fn(err)
	}
}

func (c *ZaloCallController) emitConnectionParams(params *ZaloCallConnectionParams) {
	if fn := c.getEvents().OnConnectionParams; fn != nil {
		fn(params)
	}
}

// send queues an IPC message; an encryption failure is reported as an error
// event.
func (c *ZaloCallController) send(message *JSONObject) {
	if err := c.Transport.Send(message); err != nil {
		c.emitError(err)
	}
}

// IsReady reports whether the controller is started (or the engine process
// is connected).
func (c *ZaloCallController) IsReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.isEngineReady
}

// GetActiveSession returns the current RTC session, or nil.
func (c *ZaloCallController) GetActiveSession() RtcSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeSession
}

// Start opens the local IPC channel, subscribes to call events (unless
// AutoForwardCallEvents is false) and fires OnReady.
func (c *ZaloCallController) Start() error {
	if err := c.Transport.Start(); err != nil {
		return err
	}
	c.mu.Lock()
	if c.ctx.Err() != nil { // restarted after Stop
		c.ctx, c.cancel = context.WithCancel(context.Background())
	}
	c.mu.Unlock()
	if c.options.AutoForwardCallEvents == nil || *c.options.AutoForwardCallEvents {
		c.attachCallEventListener()
	}
	c.mu.Lock()
	c.isEngineReady = true
	c.mu.Unlock()
	if fn := c.getEvents().OnReady; fn != nil {
		fn()
	}
	return nil
}

func (c *ZaloCallController) newSession() (RtcSession, error) {
	factory := c.options.SessionFactory
	if factory == nil {
		factory = DefaultRtcSessionFactory
	}
	if factory == nil {
		return nil, errors.New("zalo call: no RTC session factory configured (set ZaloCallControllerOptions.SessionFactory or DefaultRtcSessionFactory)")
	}
	session := factory(c.api, c.options.ZaloRtcSessionOptions)
	if session == nil {
		return nil, errors.New("zalo call: RTC session factory returned nil")
	}
	return session, nil
}

// createAndBindSession creates a session, makes it the active one and relays
// its events to the controller's callbacks.
func (c *ZaloCallController) createAndBindSession() (RtcSession, error) {
	session, err := c.newSession()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.activeSession = session
	c.mu.Unlock()
	session.SetEvents(ZaloRtcSessionEvents{
		OnEnded: func(reason string) {
			if fn := c.getEvents().OnCallEnded; fn != nil {
				fn(NewJSONObject("reason", reason))
			}
		},
		OnError: c.emitError,
		OnActive: func(params *ZaloCallConnectionParams) {
			if fn := c.getEvents().OnActive; fn != nil {
				fn(params)
			}
		},
		OnState: func(state ZaloRtcSessionState) {
			if fn := c.getEvents().OnState; fn != nil {
				fn(state)
			}
		},
		OnAudioFrame: func(frame IncomingAudioFrameEvent) {
			if fn := c.getEvents().OnAudioFrame; fn != nil {
				fn(frame)
			}
		},
		OnVideoFrame: func(frame IncomingVideoFrameEvent) {
			if fn := c.getEvents().OnVideoFrame; fn != nil {
				fn(frame)
			}
		},
		OnVideoAnnexBFrame: func(frame IncomingVideoAnnexBFrameEvent) {
			if fn := c.getEvents().OnVideoAnnexBFrame; fn != nil {
				fn(frame)
			}
		},
		OnMediaStateChange: func(ev ZaloCallMediaStateEvent) {
			if fn := c.getEvents().OnMediaStateChange; fn != nil {
				fn(ev)
			}
		},
		OnGroupPartnerSync: func(partners []GroupCallPartnerInfo) {
			if fn := c.getEvents().OnGroupPartnerSync; fn != nil {
				fn(partners)
			}
		},
		OnPliRequest: func(ev PliRequestEvent) {
			if fn := c.getEvents().OnPliRequest; fn != nil {
				fn(ev)
			}
		},
	})
	return session, nil
}

// MakeCall places a 1-1 voice or video call with a new RTC session. A
// session that is still active is ended first (reason "new_call").
func (c *ZaloCallController) MakeCall(ctx context.Context, options MakeDesktopCallOptions) (*ZaloCallConnectionParams, error) {
	isVideo := options.IsVideoCall
	if prev := c.GetActiveSession(); prev != nil {
		_ = prev.EndCall(ctx, "new_call")
	}
	session, err := c.createAndBindSession()
	if err != nil {
		return nil, err
	}
	callType := CallTypeAudio
	if isVideo {
		callType = CallTypeVideo
	}
	params, err := session.StartOutgoingCall(ctx, options.CalleeID, StartOutgoingCallOptions{
		CallType:         callType,
		OffCameraAtStart: isVideo && options.EnableCamera != nil && !*options.EnableCamera,
	})
	if err != nil {
		return nil, err
	}
	c.emitConnectionParams(params)
	return params, nil
}

// sessionForIncoming returns the session that should handle an incoming call
// event: the active one when it is idle / ended or already bound to that
// call ID, otherwise a fresh one (after ending the busy one with endReason).
func (c *ZaloCallController) sessionForIncoming(ctx context.Context, callEvent *JSONObject, endReason string) (RtcSession, error) {
	info := ParseIncomingCallEvent(callEvent, c.api.GetContext().UID)
	session := c.GetActiveSession()
	if session != nil {
		state := session.GetState()
		if state != ZaloRtcSessionStateIdle && state != ZaloRtcSessionStateEnded &&
			session.GetMediaState().CallID != info.CallID {
			_ = session.EndCall(ctx, endReason)
			c.mu.Lock()
			if c.activeSession == session {
				c.activeSession = nil
			}
			c.mu.Unlock()
			session = nil
		}
	}
	if session == nil || session.GetState() == ZaloRtcSessionStateEnded {
		return c.createAndBindSession()
	}
	return session, nil
}

// RingIncomingCall decodes an incoming call event and tells the caller this
// side is ringing (ringRingVoiceCall / ringRingGroupCall). callEvent is the
// whole event (CallEvent.Object()) or its data object.
func (c *ZaloCallController) RingIncomingCall(ctx context.Context, callEvent *JSONObject) (*ParsedIncomingCallInfo, error) {
	session, err := c.sessionForIncoming(ctx, callEvent, "new_incoming_call")
	if err != nil {
		return nil, err
	}
	return session.RingIncomingCall(ctx, callEvent)
}

// AcceptIncomingCall answers an incoming 1-1 or group call.
func (c *ZaloCallController) AcceptIncomingCall(ctx context.Context, callEvent *JSONObject, options AcceptIncomingCallOptions) (*ZaloCallConnectionParams, error) {
	session, err := c.sessionForIncoming(ctx, callEvent, "accept_new_incoming_call")
	if err != nil {
		return nil, err
	}
	params, err := session.AcceptIncomingCall(ctx, callEvent, options)
	if err != nil {
		return nil, err
	}
	c.emitConnectionParams(params)
	return params, nil
}

// ReconnectUdp re-activates the UDP connection of the active call (re-bind
// the socket, redo the InitCall handshake, restart the ping / media / RTCP
// loops). It returns nil, nil when there is no active session.
func (c *ZaloCallController) ReconnectUdp(ctx context.Context, options ReconnectUdpOptions) (*ZaloCallConnectionParams, error) {
	session := c.GetActiveSession()
	if session == nil {
		return nil, nil
	}
	params, err := session.ReconnectUdp(ctx, options)
	if err != nil {
		return nil, err
	}
	c.emitConnectionParams(params)
	return params, nil
}

// RejectIncomingCall declines an incoming 1-1 or group call, with the active
// session or, when there is none, a throw-away one.
func (c *ZaloCallController) RejectIncomingCall(ctx context.Context, callEvent *JSONObject, options RejectIncomingCallOptions) error {
	session := c.GetActiveSession()
	if session == nil {
		var err error
		if session, err = c.newSession(); err != nil {
			return err
		}
	}
	return session.RejectIncomingCall(ctx, callEvent, options)
}

// HandoffUdpToExternal stops the local UDP channel so that a mobile app can
// connect to the relay directly. It returns nil, nil when there is no active
// session.
func (c *ZaloCallController) HandoffUdpToExternal(routingTokenOverride *uint32) (*ZaloMobileDirectHandoffBundle, error) {
	session := c.GetActiveSession()
	if session == nil {
		return nil, nil
	}
	return session.HandoffUdpToExternal(routingTokenOverride)
}

func (o MakeDesktopGroupCallOptions) isVideo() bool {
	if o.CallType != nil {
		return *o.CallType == CallTypeGroupVideo || *o.CallType == CallTypeVideo
	}
	return o.IsVideoCall
}

func (o MakeDesktopGroupCallOptions) memberList() []DesktopGroupCallMember {
	if len(o.Members) > 0 {
		return append([]DesktopGroupCallMember(nil), o.Members...)
	}
	out := make([]DesktopGroupCallMember, 0, len(o.Partners))
	for _, id := range o.Partners {
		out = append(out, DesktopGroupCallMember{ID: id})
	}
	return out
}

// MakeGroupCall asks the external engine, over IPC, to start a group audio /
// video call (`{type: "request", command: "makeCall"}`).
func (c *ZaloCallController) MakeGroupCall(options MakeDesktopGroupCallOptions) error {
	callType := CallTypeGroupAudio
	if options.isVideo() {
		callType = CallTypeGroupVideo
	}
	partner := []any{}
	for _, m := range options.memberList() {
		partner = append(partner, NewJSONObject("id", m.ID, "name", m.Name, "avatar", m.Avatar))
	}
	groupName := options.GroupName
	if groupName == "" {
		groupName = options.GroupID
	}
	return c.Transport.Send(NewJSONObject(
		"type", "request",
		"command", "makeCall",
		"data", NewJSONObject(
			"partner", partner,
			"type", callType,
			"groupInfo", NewJSONObject(
				"id", options.GroupID,
				"name", groupName,
				"avatar", options.GroupAvatar,
			),
		),
	))
}

// MakeGroupCallRtc places a group voice or video call directly with a new
// RTC session. A session that is still active is ended first (reason
// "new_group_call").
func (c *ZaloCallController) MakeGroupCallRtc(ctx context.Context, options MakeDesktopGroupCallOptions) (*ZaloCallConnectionParams, error) {
	isVideo := options.isVideo()
	if prev := c.GetActiveSession(); prev != nil {
		_ = prev.EndCall(ctx, "new_group_call")
	}
	session, err := c.createAndBindSession()
	if err != nil {
		return nil, err
	}
	members := options.memberList()
	partners := make([]string, 0, len(members))
	partnerInfo := make([]GroupCallPartnerInfo, 0, len(members))
	for _, m := range members {
		partners = append(partners, m.ID)
		partnerInfo = append(partnerInfo, GroupCallPartnerInfo{ID: m.ID, Name: m.Name, Avatar: m.Avatar})
	}
	callType := CallTypeGroupAudio
	if isVideo {
		callType = CallTypeGroupVideo
	}
	offCamera := isVideo && options.EnableCamera != nil && !*options.EnableCamera
	if options.OffCameraAtStart != nil {
		offCamera = *options.OffCameraAtStart
	}
	params, err := session.StartGroupCall(ctx, options.GroupID, StartGroupCallOptions{
		CallType:         callType,
		GroupName:        options.GroupName,
		GroupAvatar:      options.GroupAvatar,
		OffCameraAtStart: offCamera,
		Partners:         partners,
		PartnerInfo:      partnerInfo,
	})
	if err != nil {
		return nil, err
	}
	c.emitConnectionParams(params)
	return params, nil
}

// ForwardCallEvent forwards a WebSocket `call_event` to the engine as a
// `{type: "control"}` IPC message, and fires OnIncomingCall for call
// requests.
//
// ZCallInfo::receiveAnswer (0x1000cbf28) requires the call to have gone
// through ring_ring (state 8) first, so an "answer" for a call that never
// saw a ring_ring is preceded by a synthetic ring_ring message.
func (c *ZaloCallController) ForwardCallEvent(event CallEvent) error {
	data := event.Data
	if data == nil {
		data = NewJSONObject()
	}
	normalizedAct := normalizeControlAct(event.Act)
	parsedInfo := ParseIncomingCallEvent(event.Object(), c.api.GetContext().UID)
	callID := parsedInfo.CallID
	if callID == 0 {
		callID = jsToInt64(jsToNumber(jsCoalesce(jsGet(data, "callId"), jsGet(data, "call_id"), jsGet(data, "id"), 0)))
	}
	if event.Type == CallEventTypeRequest || event.Type == CallEventTypeGroupRequest ||
		normalizedAct == "request" || normalizedAct == "group_request" {
		if fn := c.getEvents().OnIncomingCall; fn != nil {
			fn(parsedInfo)
		}
	}
	needRing := false
	c.mu.Lock()
	if normalizedAct == "ring_ring" && callID > 0 {
		c.ringNotifiedCalls[callID] = struct{}{}
	}
	if normalizedAct == "answer" && callID > 0 {
		if _, seen := c.ringNotifiedCalls[callID]; !seen {
			c.ringNotifiedCalls[callID] = struct{}{}
			needRing = true
		}
	}
	c.mu.Unlock()

	var firstErr error
	if needRing {
		codec := "[]"
		if s, ok := jsIsString(jsGet(data, "codec")); ok {
			codec = s
		}
		var params string
		if s, ok := jsIsString(jsGet(data, "params")); ok {
			params = s
		} else {
			params = Stringify(jsCoalesce(jsGet(data, "params"), NewJSONObject()))
		}
		firstErr = c.Transport.Send(NewJSONObject(
			"type", "control",
			"data", NewJSONObject(
				"act", "ring_ring",
				"act_type", "voip",
				"inCallStatus", "zalo",
				"data", NewJSONObject("callId", callID, "codec", codec, "params", params),
			),
		))
	}
	controlData := data.Clone()
	if callID > 0 {
		controlData.Set("callId", callID)
		controlData.Set("id", callID)
	}
	if p := jsGet(controlData, "params"); normalizedAct == "answer" && jsTruthy(p) {
		if _, isString := p.(string); !isString {
			controlData.Set("params", Stringify(p))
		}
	}
	actType := event.ActType
	if actType == "" {
		actType = "voip"
	}
	err := c.Transport.Send(NewJSONObject(
		"type", "control",
		"data", NewJSONObject(
			"act", normalizedAct,
			"act_type", actType,
			"inCallStatus", "zalo",
			"data", controlData,
		),
	))
	if firstErr != nil {
		return firstErr
	}
	return err
}

// Stop ends the current call (reason "controller_stop"), unsubscribes from
// call events, cancels in-flight signalling requests and releases the IPC
// channel. It does not wait for the controller's goroutines (so it can be
// called from a callback); see Wait. The controller can be started again.
func (c *ZaloCallController) Stop(ctx context.Context) error {
	c.detachCallEventListener()
	c.mu.Lock()
	c.isEngineReady = false
	session := c.activeSession
	c.activeSession = nil
	cancel := c.cancel
	c.mu.Unlock()
	if session != nil {
		_ = session.EndCall(ctx, "controller_stop")
	}
	cancel()
	return c.Transport.Close()
}

// Close is Stop with a background context.
func (c *ZaloCallController) Close() error { return c.Stop(context.Background()) }

// Wait blocks until every goroutine started by the controller and its
// transport has exited. Call it after Stop (not from a callback).
func (c *ZaloCallController) Wait() {
	c.Transport.Wait() // no IPC reader left to start a signalling worker
	c.wg.Wait()
}

// sendBootstrapConfig sends the `init` update the engine expects right after
// it connects (local user, OS, log directories, client version, defaults).
func (c *ZaloCallController) sendBootstrapConfig() {
	ctx := c.api.GetContext()
	appPath := filepath.Join(os.TempDir(), "zalo-call-"+c.Transport.SocketID)
	_ = os.MkdirAll(appPath, 0o755)
	uid := ctx.UID
	if uid == "" {
		uid = "0"
	}
	displayName := c.options.DisplayName
	if displayName == "" {
		displayName = "Zalo User"
	}
	// Upstream reports every non-macOS platform (Linux included) as Windows.
	osInfo := "Windows"
	if runtime.GOOS == "darwin" {
		osInfo = "macOS"
	}
	clientVersion := ctx.APIVersion
	if clientVersion == 0 {
		clientVersion = 689
	}
	language := c.options.Lang
	if language == "" {
		language = ctx.Language
	}
	if language == "" {
		language = "vi"
	}
	c.send(NewJSONObject(
		"type", "update",
		"command", "init",
		"data", NewJSONObject(
			"local", NewJSONObject(
				"id", uid,
				"name", displayName,
				"avatar", c.options.Avatar,
			),
			"osInfo", osInfo,
			"mainWindowId", 1,
			"logPath", appPath,
			"zrtcLogPath", appPath,
			"dumpPath", appPath,
			"clientVersion", clientVersion,
			"language", language,
			"timeoutMakeCall2ZRtp", 30000,
			"enablePreviewDeviceOutgoing", false,
			"enablePreviewDeviceIncall", true,
			"enableUnstableConnecting", true,
			"autoAudioInput", true,
			"autoAudioOutput", true,
			"defaultAudInputDevice", "",
			"defaultAudOutputDevice", "",
			"defaultVidDevice", "",
		),
	))
}

// handleIpcMessage handles one message from the engine. It runs on the IPC
// reader goroutine; only the signalling API call of a `sendSignal` runs on
// its own goroutine (JS: an un-awaited async function).
func (c *ZaloCallController) handleIpcMessage(msg *JSONObject) {
	ev := c.getEvents()
	if ev.OnIpcMessage != nil {
		ev.OnIpcMessage(msg)
	}
	msgType, _ := jsIsString(jsGet(msg, "type"))
	command := jsGet(msg, "command")
	commandIs := func(name string) bool {
		s, ok := command.(string)
		return ok && s == name
	}
	if msgType == "ready" {
		c.mu.Lock()
		already := c.isEngineReady
		c.isEngineReady = true
		c.mu.Unlock()
		if !already {
			c.sendBootstrapConfig()
			if ev.OnReady != nil {
				ev.OnReady()
			}
		}
		return
	}
	if (msgType == "request" && commandIs("serverTime")) || msgType == "serverTime" {
		c.send(NewJSONObject(
			"type", "response",
			"command", "serverTime",
			"data", NewJSONObject("timestamp", time.Now().UnixMilli()),
		))
		return
	}
	if (msgType == "request" && commandIs("getAliasName")) || msgType == "getAliasName" {
		reqData := jsCoalesce(jsGet(msg, "data"), NewJSONObject())
		c.send(NewJSONObject(
			"type", "response",
			"command", "getAliasName",
			"data", NewJSONObject(
				"uid", jsGet(reqData, "uid"),
				"aliasName", jsCoalesce(jsGet(reqData, "name"), ""),
			),
		))
		return
	}
	if msgType == "sendSignal" {
		inner := jsCoalesce(jsGet(msg, "data"), NewJSONObject())
		signalType := jsToNumber(jsCoalesce(command, jsGet(inner, "type"), 0))
		seqID := jsToNumber(jsCoalesce(jsGet(inner, "seqId"), 0))
		rawParams := jsGet(inner, "params")
		if jsIsUndefined(rawParams) {
			rawParams = inner
		}
		if signalType > 0 {
			c.handleSignalFromEngine(signalType, seqID, rawParams)
		}
		return
	}
	if msgType == "endCall" || commandIs("endCall") {
		if ev.OnCallEnded != nil {
			ev.OnCallEnded(jsValueOrNil(jsGet(msg, "data")))
		}
	} else if msgType == "stats" || commandIs("stats") {
		if ev.OnCallStats != nil {
			ev.OnCallStats(jsValueOrNil(jsGet(msg, "data")))
		}
	}
}

// jsValueOrNil turns `undefined` into nil for values handed to callbacks.
func jsValueOrNil(v any) any {
	if jsIsUndefined(v) {
		return nil
	}
	return v
}

// signalParams wraps the params object of a sendSignal with the coercions
// the JS bridge applies.
type signalParams struct{ obj any }

func (p signalParams) get(key string) any  { return jsGet(p.obj, key) }
func (p signalParams) has(key string) bool { return !jsIsUndefined(p.get(key)) }

// str is String(p.k1 ?? p.k2 ?? ... ?? "").
func (p signalParams) str(keys ...string) string {
	vals := make([]any, 0, len(keys)+1)
	for _, k := range keys {
		vals = append(vals, p.get(k))
	}
	vals = append(vals, "")
	return jsToString(jsCoalesce(vals...))
}

// num is Number(p.key ?? def) as an int (NaN = 0).
func (p signalParams) num(key string, def int) int {
	return jsToInt(jsToNumber(jsCoalesce(p.get(key), def)))
}

// optNum is `p.key !== undefined ? Number(p.key) : undefined`, with 0 for
// undefined (the Go params structs have no "undefined").
func (p signalParams) optNum(key string) int {
	if !p.has(key) {
		return 0
	}
	return jsToInt(jsToNumber(p.get(key)))
}

// optNumPtr is like optNum but keeps "undefined" as nil.
func (p signalParams) optNumPtr(keys ...string) *int {
	for _, k := range keys {
		if p.has(k) {
			return Ptr(jsToInt(jsToNumber(p.get(k))))
		}
	}
	return nil
}

// truthyStr is `p.key ? String(p.key) : undefined` ("" for undefined).
func (p signalParams) truthyStr(key string) string {
	if v := p.get(key); jsTruthy(v) {
		return jsToString(v)
	}
	return ""
}

// raw is the JSON of p.key, nil when it is undefined.
func (p signalParams) raw(key string) []byte {
	v := p.get(key)
	if jsIsUndefined(v) {
		return nil
	}
	return []byte(Stringify(v))
}

// partners is `p.partners ?? []` as VoIP IDs.
func (p signalParams) partners() []protocol.VoipID {
	out := []protocol.VoipID{}
	if arr, ok := jsIsArray(p.get("partners")); ok {
		for _, el := range arr {
			out = append(out, protocol.VoipID(jsToString(el)))
		}
	}
	return out
}

// onOff is the isOnCam / isOnMic filter: -1, 0, 1 or a boolean pass through,
// anything else is dropped.
func (p signalParams) onOff(key string) any {
	v := p.get(key)
	if b, ok := v.(bool); ok {
		return b
	}
	if jsIsNumber(v) {
		if f := jsToNumber(v); f == -1 || f == 0 || f == 1 {
			return int(f)
		}
	}
	return nil
}

// handleSignalFromEngine bridges one `sendSignal` (types 401..418 and
// 501..514, or their 5-digit command aliases) from the engine to the
// signalling API and returns the result to the engine as `recvSignal`:
// `{...result, type, seqId, errorCode: 0, errorMessage: "Successful."}` or
// `{type, seqId, errorCode: -1, errorMessage}` on failure.
func (c *ZaloCallController) handleSignalFromEngine(signalType, seqID float64, rawParams any) {
	var paramsObj any = rawParams
	if s, ok := rawParams.(string); ok {
		// JS: JSON.parse (or the first property access on a null result)
		// throws outside the try block, so the engine gets no reply.
		parsed, err := ParseJSON([]byte(s))
		if err != nil {
			c.emitError(fmt.Errorf("zalo call: sendSignal %s: invalid params: %w", jsNumberString(signalType), err))
			return
		}
		if parsed == nil {
			c.emitError(fmt.Errorf("zalo call: sendSignal %s: params is null", jsNumberString(signalType)))
			return
		}
		paramsObj = parsed
	} else if jsNullish(rawParams) {
		paramsObj = NewJSONObject()
	}
	typeInt, seqInt := jsToInt(signalType), jsToInt64(seqID)
	if fn := c.getEvents().OnSignalSent; fn != nil {
		obj, _ := paramsObj.(*JSONObject)
		fn(typeInt, seqInt, obj)
	}

	c.mu.Lock()
	ctx := c.ctx
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		isInt := signalType == math.Trunc(signalType)
		var result any = NewJSONObject()
		var err error
		if isInt {
			result, err = c.dispatchSignal(ctx, typeInt, signalParams{obj: paramsObj})
		}
		if ctx.Err() != nil {
			return // stopped meanwhile: the IPC channel is gone
		}
		reply := NewJSONObject()
		if err != nil {
			c.emitError(err)
			reply.Set("type", jsNum(signalType)).Set("seqId", jsNum(seqID)).
				Set("errorCode", -1).Set("errorMessage", err.Error())
		} else {
			if fn := c.getEvents().OnSignalResponse; fn != nil {
				fn(typeInt, seqInt, result)
			}
			if obj, ok := result.(*JSONObject); ok {
				reply.Merge(obj)
			}
			reply.Set("type", jsNum(signalType)).Set("seqId", jsNum(seqID)).
				Set("errorCode", 0).Set("errorMessage", "Successful.")
		}
		c.send(NewJSONObject("type", "recvSignal", "command", jsNum(signalType), "data", reply))
	}()
}

// dispatchSignal maps a signal type to its signalling API.
func (c *ZaloCallController) dispatchSignal(ctx context.Context, signalType int, p signalParams) (any, error) {
	partnerID := p.str("calleeId", "callerId", "partnerId", "uid")
	callID := jsToInt64(jsToNumber(jsCoalesce(p.get("callId"), 0)))
	session := p.str("session", "sessionId", "sessId")
	rtpAddress := p.str("rtpAddress")
	rtcpAddress := jsToString(jsCoalesce(p.get("rtcpAddress"), rtpAddress))
	var codec *string
	if s, ok := jsIsString(p.get("codec")); ok {
		codec = &s
	}
	codecStr := ""
	if codec != nil {
		codecStr = *codec
	}
	extendData := p.raw("extendData")
	hostCall := protocol.VoipID(p.str("hostCall"))
	groupSignal := func() protocol.GroupCallSignalOptions {
		return protocol.GroupCallSignalOptions{
			CallID:   callID,
			HostCall: hostCall,
			GroupID:  protocol.VoipID(p.truthyStr("groupId")),
			Session:  session,
			CallType: p.optNum("callType"),
			Status:   p.optNum("status"),
			Data:     p.raw("data"),
		}
	}
	groupState := func() protocol.GroupCallStateOptions {
		audioState := 0
		if v := p.optNumPtr("audiostate", "audioState"); v != nil {
			audioState = *v
		}
		return protocol.GroupCallStateOptions{
			CallID:     callID,
			HostCall:   hostCall,
			UserID:     protocol.VoipID(p.truthyStr("userId")),
			CallState:  p.optNumPtr("callstate", "callState"),
			AudioState: audioState,
			VideoState: p.optNumPtr("videostate", "videoState"),
			Params:     p.raw("params"),
		}
	}

	switch signalType {
	case 401:
		callType := p.num("typeRequest", 0)
		if callType == 0 {
			callType = CallTypeAudio
		}
		res, err := invokeAPI(ctx, c.api, "requestVoiceCall", protocol.RequestVoiceCallParams{
			CalleeID: partnerID,
			CallID:   callID, // 0 = generate
			CallType: &callType,
			Codec:    codec,
		})
		if err != nil {
			return nil, err
		}
		srv, ok := res.(*JSONObject)
		if !ok || srv == nil {
			return nil, errors.New("zalo call: requestVoiceCall returned no server info")
		}
		firstServer := jsIndex(jsGet(srv, "servers"), 0)
		rtpAddr := jsCoalesce(jsGet(srv, "rtpServer"), jsGet(srv, "rtpIP"), jsGet(firstServer, "rtpaddr"), "")
		rtcpAddr := jsCoalesce(jsGet(srv, "rtcpServer"), jsGet(srv, "rtcpIP"), jsGet(firstServer, "rtcpaddr"), rtpAddr)
		var srvCallID any = callID
		if v := jsGet(srv, "callId"); jsTruthy(v) {
			srvCallID = v
		}
		result := srv.Clone()
		result.Set("id", srvCallID)
		result.Set("callId", srvCallID)
		result.Set("fromId", jsCoalesce(jsGet(srv, "fromId"), c.api.GetContext().UID))
		result.Set("toId", jsCoalesce(jsGet(srv, "toId"), partnerID))
		result.Set("ts", jsCoalesce(jsGet(srv, "ts"), time.Now().UnixMilli()))
		result.Set("protocol", jsCoalesce(jsGet(srv, "protocol"), 3))
		result.Set("status", 0)
		result.Set("sessId", jsCoalesce(jsGet(srv, "sessId"), partnerID+"_"+jsToString(srvCallID)+"_401"))
		result.Set("msg", "")
		result.Set("showDebugInfo", 0)
		result.Set("showShareScreenBtn", 1)
		result.Set("zrtc_config", jsCoalesce(jsGet(srv, "zrtc_config"), NewJSONObject()))
		result.Set("servers", jsCoalesce(jsGet(srv, "servers"), []any{
			NewJSONObject("rtpaddr", rtpAddr, "rtcpaddr", rtcpAddr, "spTcp", 1, "bonus", 0),
		}))
		return result, nil
	case 402:
		return invokeAPI(ctx, c.api, "answerVoiceCall", protocol.AnswerVoiceCallParams{
			CallerID:    partnerID,
			CallID:      callID,
			SessionID:   session,
			RtpAddress:  rtpAddress,
			RtcpAddress: rtcpAddress,
			Codec:       codecStr,
			ExtendData:  extendData,
			Status:      p.num("status", 0),
		})
	case 403, 404:
		return invokeAPI(ctx, c.api, "holdVoiceCall", protocol.HoldVoiceCallParams{
			ToID: partnerID, IsResponse: signalType == 404,
		})
	case 405:
		callType := p.num("callType", 0)
		if callType == 0 {
			callType = CallTypeAudio
		}
		return invokeAPI(ctx, c.api, "cancelVoiceCall", protocol.CancelVoiceCallParams{
			CalleeID: partnerID, CallID: callID, CallType: callType,
		})
	case 406:
		return invokeAPI(ctx, c.api, "endVoiceCall", protocol.EndVoiceCallParams{
			CalleeID: partnerID, CallID: callID, Status: Ptr(p.num("status", 3)),
		})
	case 407:
		return invokeAPI(ctx, c.api, "ringRingVoiceCall", protocol.RingRingVoiceCallParams{
			CallerID: partnerID, CallID: callID, Status: p.num("status", 0),
		})
	case 408:
		return invokeAPI(ctx, c.api, "logEndVoiceCall", protocol.LogEndVoiceCallParams{
			PartnerID: partnerID, CallID: callID,
			Duration: int64(p.num("duration", 0)), Status: p.num("status", 0),
		})
	case 409:
		return invokeAPI(ctx, c.api, "answerAckVoiceCall", protocol.AnswerAckVoiceCallParams{
			CalleeID: partnerID, CallID: callID,
		})
	case 411, 412:
		return invokeAPI(ctx, c.api, "unholdVoiceCall", protocol.UnholdVoiceCallParams{
			ToID: partnerID, IsResponse: signalType == 412,
		})
	case 413, 415:
		return invokeAPI(ctx, c.api, "updateCallMediaState", protocol.UpdateCallMediaStateParams{
			CalleeID: partnerID, CallID: callID,
			IsOnCam: p.onOff("isOnCam"), IsOnMic: p.onOff("isOnMic"),
		})
	case 416:
		res, err := invokeAPI(ctx, c.api, "sendRequestVoiceCall", protocol.SendRequestVoiceCallParams{
			CalleeID:    partnerID,
			CallID:      callID,
			Session:     session,
			RtpAddress:  rtpAddress,
			RtcpAddress: rtcpAddress,
			Codec:       codec,
			ExtendData:  extendData,
			SubCommand:  Ptr(p.num("subCommand", 3)),
		})
		if err != nil {
			return nil, err
		}
		result := NewJSONObject()
		if obj, ok := res.(*JSONObject); ok {
			result.Merge(obj)
		}
		result.Set("status", 0)
		result.Set("id", callID)
		return result, nil
	case 417:
		return invokeAPI(ctx, c.api, "requestAudioToVideoCall", protocol.RequestAudioToVideoCallParams{
			UIDTo: partnerID, CallID: callID, Status: Ptr(p.num("status", 0)),
		})
	case 418:
		return invokeAPI(ctx, c.api, "requestShareScreenCall", protocol.RequestShareScreenCallParams{
			UIDTo: partnerID, CallID: callID, Status: Ptr(p.num("status", 1)),
		})
	case 501, 12433:
		typeRequest := CallTypeGroupAudio
		if v := p.optNumPtr("typeRequest", "callType"); v != nil {
			typeRequest = *v
		}
		return invokeAPI(ctx, c.api, "requestGroupCall", protocol.RequestGroupCallParams{
			GroupID:     p.str("groupId"),
			CallID:      callID, // 0 = generate
			TypeRequest: typeRequest,
			Data:        p.raw("data"),
			Partners:    p.partners(),
		})
	case 502, 12435:
		return invokeAPI(ctx, c.api, "addUserGroupCall", protocol.AddUserGroupCallParams{
			CallID:      callID,
			HostCall:    hostCall,
			GroupID:     protocol.VoipID(p.truthyStr("groupId")),
			Session:     session,
			CallType:    p.optNum("callType"),
			Partners:    p.partners(),
			RtpAddress:  rtpAddress,
			RtcpAddress: rtcpAddress,
			Codec:       codecStr,
			Data:        p.raw("data"),
		})
	case 503, 12436:
		return invokeAPI(ctx, c.api, "answerGroupCall", protocol.AnswerGroupCallParams{GroupCallSignalOptions: groupSignal()})
	case 504, 12437:
		return invokeAPI(ctx, c.api, "cancelGroupCall", protocol.CancelGroupCallParams{GroupCallSignalOptions: groupSignal()})
	case 505, 12438:
		return invokeAPI(ctx, c.api, "endGroupCall", protocol.EndGroupCallParams{GroupCallSignalOptions: groupSignal()})
	case 506, 12439:
		return invokeAPI(ctx, c.api, "ringRingGroupCall", protocol.RingRingGroupCallParams{GroupCallSignalOptions: groupSignal()})
	case 507, 12440:
		return invokeAPI(ctx, c.api, "finishGroupCall", protocol.FinishGroupCallParams{
			CallID:   callID,
			HostCall: hostCall,
			CallType: p.optNum("callType"),
			Duration: int64(p.num("duration", 0)),
			Data:     p.raw("data"),
		})
	case 508, 12446:
		return invokeAPI(ctx, c.api, "getGroupCallState", protocol.GetGroupCallStateParams{
			CallID: callID, HostCall: hostCall, CallType: p.optNum("callType"),
		})
	case 509, 12097:
		return invokeAPI(ctx, c.api, "pingGroupCall", protocol.PingGroupCallParams{GroupCallStateOptions: groupState()})
	case 510, 12098:
		return invokeAPI(ctx, c.api, "broadcastGroupCallState", protocol.BroadcastGroupCallStateParams{GroupCallStateOptions: groupState()})
	case 511, 12043:
		return invokeAPI(ctx, c.api, "joinGroupCall", protocol.JoinGroupCallParams{
			CallID:   callID,
			HostCall: hostCall,
			UserID:   protocol.VoipID(p.truthyStr("userId")),
			Data:     p.raw("params"),
		})
	case 512, 12044:
		return invokeAPI(ctx, c.api, "shareScreenGroupCall", protocol.ShareScreenGroupCallParams{
			CallID:   callID,
			HostCall: hostCall,
			UserID:   protocol.VoipID(p.truthyStr("userId")),
			Data:     p.raw("params"),
		})
	case 513, 12434:
		return invokeAPI(ctx, c.api, "sendRequestGroupCall", protocol.SendRequestGroupCallParams{
			GroupID:     p.str("groupId"),
			CallID:      callID,
			HostCall:    protocol.VoipID(p.truthyStr("hostCall")),
			Session:     session,
			CallType:    p.optNum("callType"),
			Partners:    p.partners(),
			RtpAddress:  rtpAddress,
			RtcpAddress: rtcpAddress,
			Codec:       codecStr,
			Data:        p.raw("data"),
		})
	case 514, 12447:
		return invokeAPI(ctx, c.api, "notifyGroupCall", protocol.NotifyGroupCallParams{
			CallID:   callID,
			HostCall: hostCall,
			CallType: p.optNum("callType"),
			Data:     p.raw("data"),
		})
	}
	return NewJSONObject(), nil
}

// normalizeControlAct maps the WebSocket `act` spellings to the ones the
// engine expects.
func normalizeControlAct(act string) string {
	switch act {
	case "ringring":
		return "ring_ring"
	case "end", "endcall":
		return "end_call"
	case "answerack":
		return "answer_ack"
	case "group_ringring":
		return "group_ring_ring"
	case "group_end", "group_endcall":
		return "group_end_call"
	}
	return act
}

func (c *ZaloCallController) attachCallEventListener() {
	c.mu.Lock()
	attached := c.removeListener != nil
	c.mu.Unlock()
	if attached {
		return
	}
	source := c.api.CallEvents()
	if source == nil {
		return // no listener wired (JS ignores a missing listener too)
	}
	remove := source.OnCallEvent(func(event CallEvent) {
		if err := c.ForwardCallEvent(event); err != nil {
			c.emitError(err)
		}
	})
	c.mu.Lock()
	if c.removeListener != nil {
		c.mu.Unlock()
		if remove != nil {
			remove()
		}
		return
	}
	if remove == nil {
		remove = func() {}
	}
	c.removeListener = remove
	c.mu.Unlock()
}

func (c *ZaloCallController) detachCallEventListener() {
	c.mu.Lock()
	remove := c.removeListener
	c.removeListener = nil
	c.mu.Unlock()
	if remove != nil {
		remove()
	}
}
