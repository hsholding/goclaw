package callengine

// Contract between the controller and the RTC session.
//
// ZaloRtcSession.js itself is NOT ported in this file; only its public data
// types (from ZaloRtcSession.d.ts) and the Go interface the controller drives
// are declared here, so that ZaloCallController compiles and can be tested
// with a fake session. The real session must implement RtcSession and install
// itself as DefaultRtcSessionFactory.
//
// JS name -> Go name
//
//	ZaloRtcSessionState                 -> ZaloRtcSessionState + ZaloRtcSessionState<Member>
//	ZaloMobileDirectHandoffBundle       -> ZaloMobileDirectHandoffBundle
//	ZaloCallConnectionParams            -> ZaloCallConnectionParams
//	ZaloRtcSessionOptions               -> ZaloRtcSessionOptions
//	StartOutgoingCallOptions            -> StartOutgoingCallOptions
//	AcceptIncomingCallOptions           -> AcceptIncomingCallOptions
//	RejectIncomingCallOptions           -> RejectIncomingCallOptions
//	StartGroupCallOptions               -> StartGroupCallOptions
//	JoinGroupCallSessionOptions         -> JoinGroupCallSessionOptions
//	ZaloCallMediaStateEvent             -> ZaloCallMediaStateEvent (= ZaloRtcMediaStateChangeEvent)
//	IncomingRtpEvent                    -> IncomingRtpEvent
//	IncomingAudioFrameEvent             -> IncomingAudioFrameEvent (= ZaloRtcAudioFrameEvent)
//	IncomingVideoFrameEvent             -> IncomingVideoFrameEvent (= ZaloRtcVideoFrameEvent)
//	IncomingVideoAnnexBFrameEvent       -> IncomingVideoAnnexBFrameEvent (= ZaloRtcVideoAnnexBFrameEvent)
//	IncomingRtcpEvent                   -> IncomingRtcpEvent
//	ZaloRtcSessionEvents (emitter map)  -> ZaloRtcSessionEvents (struct of callbacks)
//	return type of getMediaState()      -> ZaloRtcMediaState
//	reconnectUdp options                -> ReconnectUdpOptions
//	class ZaloRtcSession (public part
//	used by the controller)             -> RtcSession (interface)
//	new ZaloRtcSession(api, options)    -> RtcSessionFactory / DefaultRtcSessionFactory
//	api (API)                           -> SignalingAPI
//	api.getContext()                    -> SignalingAPI.GetContext() CallContext
//	api.listener.on("call_event", fn)   -> SignalingAPI.CallEvents() CallEventSource

import (
	"context"
	"encoding/json"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// CallContext is the part of the zca-js context (api.getContext()) the call
// engine reads.
type CallContext struct {
	UID        string // logged-in user's Zalo UID
	APIVersion int    // zca-js API_VERSION (client_version); 0 = unknown
	Language   string // "vi" / "en"; "" = unknown
}

// CallEventSource delivers the `call_event` frames of the Zalo WebSocket
// (zca-js: api.listener.on("call_event", fn)).
//
// The protocol package's Listener does not surface call frames yet; whoever
// wires the engine must implement this on top of it: build each event with
// InitializeCallEvent(data, act, actType) and call every registered function.
type CallEventSource interface {
	// OnCallEvent registers fn and returns a function that unregisters it.
	// fn may be called from any goroutine.
	OnCallEvent(fn func(event CallEvent)) (remove func())
}

// SignalingAPI is everything the call engine needs from the Zalo API client.
//
// Call invokes a signalling API by its zca-js name ("requestVoiceCall",
// "answerVoiceCall", "endVoiceCall", "requestGroupCall", ...) with the JSON
// encoding of the matching protocol.<Name>Params struct; *protocol.API has
// exactly this method. Use NewSignalingAPI to adapt a *protocol.API, or a fake
// in tests.
type SignalingAPI interface {
	Call(ctx context.Context, name string, params json.RawMessage) (protocol.Raw, error)
	// GetContext returns the session identity (zca-js api.getContext()).
	GetContext() CallContext
	// CallEvents returns the source of incoming call events, or nil when none
	// is wired (events must then be pushed manually, e.g. with
	// ZaloCallController.ForwardCallEvent).
	CallEvents() CallEventSource
}

type protocolSignalingAPI struct {
	api    *protocol.API
	events CallEventSource
}

// NewSignalingAPI adapts a *protocol.API to SignalingAPI. events may be nil.
func NewSignalingAPI(api *protocol.API, events CallEventSource) SignalingAPI {
	return &protocolSignalingAPI{api: api, events: events}
}

func (p *protocolSignalingAPI) Call(ctx context.Context, name string, params json.RawMessage) (protocol.Raw, error) {
	return p.api.Call(ctx, name, params)
}

func (p *protocolSignalingAPI) GetContext() CallContext {
	sess := p.api.Session()
	if sess == nil {
		return CallContext{}
	}
	version := sess.APIVersion
	if version <= 0 {
		version = protocol.DefaultAPIVersion
	}
	return CallContext{UID: sess.UID, APIVersion: version, Language: sess.Language}
}

func (p *protocolSignalingAPI) CallEvents() CallEventSource { return p.events }

// invokeAPI calls a signalling API with a typed params struct (one of
// protocol.<Name>Params) and parses the response as a dynamic JSON value.
func invokeAPI(ctx context.Context, api SignalingAPI, name string, params any) (any, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	res, err := api.Call(ctx, name, raw)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, nil
	}
	return ParseJSON(res)
}

// ZaloRtcSessionState is the lifecycle state of an RTC session.
type ZaloRtcSessionState string

const (
	ZaloRtcSessionStateIdle           ZaloRtcSessionState = "idle"
	ZaloRtcSessionStateAllocating     ZaloRtcSessionState = "allocating"
	ZaloRtcSessionStateHandshakingUDP ZaloRtcSessionState = "handshaking_udp"
	ZaloRtcSessionStateRinging        ZaloRtcSessionState = "ringing"
	ZaloRtcSessionStateActive         ZaloRtcSessionState = "active"
	ZaloRtcSessionStateEnded          ZaloRtcSessionState = "ended"
	ZaloRtcSessionStateError          ZaloRtcSessionState = "error"
)

// ZaloMobileDirectHandoffBundle is everything a mobile app needs to open its
// own UDP socket straight to the Zalo relay (rtpHost:rtpPort), with the
// control packets pre-encoded as hex.
type ZaloMobileDirectHandoffBundle struct {
	CallID              int64  `json:"callId"`
	SessID              string `json:"sessId"`
	IsCaller            bool   `json:"isCaller"`
	PartnerID           string `json:"partnerId"`
	FromUid32           uint32 `json:"fromUid32"`
	ToUid32             uint32 `json:"toUid32"`
	CallType            int    `json:"callType"`
	RtpHost             string `json:"rtpHost"`
	RtpPort             int    `json:"rtpPort"`
	RtcpHost            string `json:"rtcpHost"`
	RtcpPort            int    `json:"rtcpPort"`
	PacketMode          int    `json:"packetMode"` // 1 | 2
	RoutingToken        uint32 `json:"routingToken"`
	Codec               string `json:"codec"`
	SrtpMasterKeyBase64 string `json:"srtpMasterKeyBase64,omitempty"`
	ZrtpKey             string `json:"zrtpKey,omitempty"`
	// InitCallPacketHex is the UDP InitCall packet (0x01 0x7e, cmd 11 for the
	// caller or 12 for the callee). The mobile sends it first to
	// rtpHost:rtpPort to register its NAT mapping with the relay and gets the
	// 0x02 0x7e response carrying the routing token.
	InitCallPacketHex string `json:"initCallPacketHex"`
	// RelayPingPacketHex is the RelayPing packet (cmd 2) with the sessId, sent
	// every 1000 ms.
	RelayPingPacketHex string `json:"relayPingPacketHex"`
	// PingPacketHex is the NAT keep-alive Ping packet (cmd 5), sent every 1000 ms.
	PingPacketHex string `json:"pingPacketHex"`
	// ManualControlPacketHex is the RequestForward ManualControl packet
	// (cmd 32, subCmd 10, 20-byte payload) reporting FPS / packet rate every
	// 1000 ms.
	ManualControlPacketHex string `json:"manualControlPacketHex"`
	// CameraOnPacketHex / CameraOffPacketHex are RequestForward OnCamera
	// (subCmd 7) / OffCamera (subCmd 8).
	CameraOnPacketHex  string `json:"cameraOnPacketHex"`
	CameraOffPacketHex string `json:"cameraOffPacketHex"`
	// EndCallPacketHex is the RequestEndCall packet (cmd 3, 25 bytes), sent 3
	// times when hanging up.
	EndCallPacketHex string `json:"endCallPacketHex"`
	// The *PrefixHex fields are the 5-byte (relay mode 1:
	// [type(1)][routingToken(4 LE)]) or 9-byte (P2P mode 2) prefixes the
	// mobile puts in front of every RTP / RTCP packet.
	AudioRtpPrefixHex  string `json:"audioRtpPrefixHex"`
	AudioRtcpPrefixHex string `json:"audioRtcpPrefixHex"`
	VideoRtpPrefixHex  string `json:"videoRtpPrefixHex"`
	VideoRtcpPrefixHex string `json:"videoRtcpPrefixHex"`
}

// ZaloCallConnectionParams is the negotiated state of a call, returned by the
// session once signalling (and the UDP handshake) is done.
type ZaloCallConnectionParams struct {
	CallID               int64
	SessID               string
	IsCaller             bool
	PartnerID            string
	FromID               uint32
	ToID                 uint32
	CallType             int
	RtpAddress           string
	RtpHost              string
	RtpPort              int
	RtcpAddress          string
	RtcpHost             string
	RtcpPort             int
	RoutingToken         uint32
	UDPHandshakeVerified bool
	LocalUDPPort         int
	PacketMode           int // 1 | 2
	Codec                string
	ExtendData           *JSONObject
	ZrtpKey              string // "" = none
	SrtpMasterKeyBase64  string // "" = none
	AudioZrtcHeaderHex   string
	VideoZrtcHeaderHex   string
	GroupID              string
	HostCall             string
	GroupPartners        []string
	GroupPartnerInfo     []GroupCallPartnerInfo
	ServerInfo           *JSONObject // raw requestVoiceCall / requestGroupCall answer
	MobileDirectHandoff  ZaloMobileDirectHandoffBundle
}

// ZaloRtcSessionOptions configure an RTC session. Zero values mean "use the
// default" (the JS defaults are given per field).
type ZaloRtcSessionOptions struct {
	// PacketMode is the UDP media framing:
	//   1 (default, relay server): 5-byte relay header (0x03 audio RTP, 0x05
	//     audio RTCP, 0x0d video RTP, 0x0f video RTCP)
	//   2 (direct P2P only): ZRTC multiplexed 9-byte header (0x7f 0x00 ...)
	PacketMode int
	// AutoKeepaliveMedia (default true) sends 20 ms Opus silence when there is
	// no external audio plus periodic RTCP SR/RR, which keeps the RTP/RTCP
	// flow alive (avoids the "unstable connection" warning after 3-4 s).
	AutoKeepaliveMedia *bool
	// SignalingOnly (default false) keeps the worker out of the media path: no
	// UDP socket, no ping / media; the mobile app connects to the relay itself
	// using MobileDirectHandoff.
	SignalingOnly bool
	// EnableSrtp (default false) turns on SRTP (RFC 3711) for RTP/RTCP.
	EnableSrtp          bool
	SrtpSuite           SrtpCryptoSuite // default AES_CM_128_HMAC_SHA1_80
	SrtpMasterKeyBase64 string
	// UDPHandshakeTimeoutMs is the wait for the 0x02 0x7e UDP response
	// (default 1500). On timeout the session carries on with a fallback
	// routing token derived from the call ID.
	UDPHandshakeTimeoutMs int
	// PingIntervalMs is the period of the UDP keep-alive pings (cmd 2, 5, 32)
	// (default 1000).
	PingIntervalMs int
	// AutoAttachListener (default true) subscribes the session to the
	// SignalingAPI's CallEvents source.
	AutoAttachListener *bool
	// LocalUDPPort is the local UDP port to bind (default 0 = OS-assigned).
	LocalUDPPort int
	// RingingTimeoutMs is how long an outgoing call may ring before it is
	// cancelled automatically (default 60000; a pointer to 0 disables it).
	RingingTimeoutMs *int
}

// StartOutgoingCallOptions configure RtcSession.StartOutgoingCall.
type StartOutgoingCallOptions struct {
	CallType         int    // default CallTypeAudio
	CallID           int64  // 0 = let the API generate one
	Codec            string // "" = default codec
	SkipUDPHandshake bool
	// SignalingOnly does only the HTTP / WebSocket signalling on the worker and
	// returns MobileDirectHandoff for the mobile app.
	SignalingOnly bool
	// OffCameraAtStart starts with the camera off while still setting up the
	// video RTP/RTCP channel, so the camera can be turned on instantly.
	OffCameraAtStart bool
	// AllowVideoUpgrade (default true) sets up the video path
	// (extendData.callType = 1 + initial OffCamera) even for a voice call, so
	// it can be upgraded to video mid-call (zrtc::Peer::initialize @ 0x100199de0).
	AllowVideoUpgrade *bool
}

// AcceptIncomingCallOptions configure RtcSession.AcceptIncomingCall.
type AcceptIncomingCallOptions struct {
	Codec             string
	SkipUDPHandshake  bool
	SignalingOnly     bool
	AllowVideoUpgrade *bool
	OffCameraAtStart  bool
	// SkipRingRing skips the ringRingVoiceCall signal (already sent by
	// RingIncomingCall).
	SkipRingRing bool
	// SkipAnswerSignal skips the answerVoiceCall / answerGroupCall HTTP signal.
	SkipAnswerSignal bool
}

// RejectIncomingCallOptions configure RtcSession.RejectIncomingCall.
type RejectIncomingCallOptions struct {
	Status *int // nil = session default
}

// StartGroupCallOptions configure RtcSession.StartGroupCall.
type StartGroupCallOptions struct {
	Partners         []string
	PartnerInfo      []GroupCallPartnerInfo
	CallType         int // default CallTypeGroupAudio
	CallID           int64
	Codec            string
	GroupName        string
	GroupAvatar      string
	MaxUsers         int
	SkipUDPHandshake bool
	SignalingOnly    bool
	OffCameraAtStart bool
}

// JoinGroupCallSessionOptions configure joining a running group call.
type JoinGroupCallSessionOptions struct {
	HostCall         string
	GroupID          string
	Partners         []string
	CallType         int
	RtpAddress       string
	RtcpAddress      string
	Session          string
	SkipUDPHandshake bool
	SignalingOnly    bool
}

// ReconnectUdpOptions configure RtcSession.ReconnectUdp.
type ReconnectUdpOptions struct {
	SkipUDPHandshake bool
}

// ZaloCallMediaStateEvent reports a mic / camera / hold / screen-share change
// of the local user or a partner. Pointer fields are nil when the event does
// not carry that piece of state.
type ZaloCallMediaStateEvent struct {
	IsLocal         bool
	PartnerID       string
	VoipUID         string
	IsCameraOn      *bool
	IsMicMuted      *bool
	IsHold          *bool
	IsScreenSharing *bool
	CallType        *int
	RawAct          string
	Reason          *int
}

// ZaloRtcMediaStateChangeEvent is the JS alias of ZaloCallMediaStateEvent.
type ZaloRtcMediaStateChangeEvent = ZaloCallMediaStateEvent

// IncomingRtpEvent is a received (decrypted) RTP packet.
type IncomingRtpEvent struct {
	IsVideo    bool
	IsFec      bool
	RtpPacket  []byte
	ParsedRtp  *ParsedRtpPacket
	ZrtpPacket ParsedZRTPPacket
}

// IncomingAudioFrameEvent is a received Opus frame.
type IncomingAudioFrameEvent struct {
	Payload        []byte
	SequenceNumber uint16
	Timestamp      uint32
	SSRC           uint32
	PartnerID      string
	PayloadType    uint8
	Marker         bool
}

// IncomingVideoFrameEvent is a received H.264 RTP payload.
type IncomingVideoFrameEvent struct {
	Payload        []byte
	SequenceNumber uint16
	Timestamp      uint32
	SSRC           uint32
	PartnerID      string
	PayloadType    uint8
	Marker         bool
}

// IncomingVideoAnnexBFrameEvent is a reassembled H.264 access unit in Annex-B
// form.
type IncomingVideoAnnexBFrameEvent struct {
	AnnexB     []byte
	IsKeyframe bool
	Timestamp  uint32
	SSRC       uint32
	PartnerID  string
	SPS        []byte
	PPS        []byte
	NalTypes   []int
}

// JS aliases.
type (
	ZaloRtcAudioFrameEvent       = IncomingAudioFrameEvent
	ZaloRtcVideoFrameEvent       = IncomingVideoFrameEvent
	ZaloRtcVideoAnnexBFrameEvent = IncomingVideoAnnexBFrameEvent
)

// IncomingRtcpEvent is a received RTCP packet.
type IncomingRtcpEvent struct {
	IsVideo    bool
	RtcpPacket []byte
	ZrtpPacket ParsedZRTPPacket
}

// PliRequestEvent asks the application's encoder for a new keyframe.
type PliRequestEvent struct {
	Timestamp int64 // Unix milliseconds
}

// ZaloRtcMediaState is the snapshot returned by RtcSession.GetMediaState.
type ZaloRtcMediaState struct {
	CallID           int64
	CallType         int
	IsCameraOn       bool
	IsMicMuted       bool
	IsHold           bool
	IsScreenSharing  bool
	DurationSeconds  int
	GroupID          string
	HostCall         string
	GroupPartners    []string
	GroupPartnerInfo []GroupCallPartnerInfo
}

// ZaloRtcSessionEvents is the callback form of the JS session's EventEmitter:
// one optional function per event name (OnState = "state", OnEnded = "ended",
// ...). A nil function drops the event. Callbacks may run on any goroutine
// and must not block for long.
type ZaloRtcSessionEvents struct {
	OnState            func(state ZaloRtcSessionState)
	OnConnectionParams func(params *ZaloCallConnectionParams)
	OnActive           func(params *ZaloCallConnectionParams)
	OnIncomingCall     func(info *ParsedIncomingCallInfo)
	OnMediaStateChange func(event ZaloCallMediaStateEvent)
	OnGroupPartnerSync func(partners []GroupCallPartnerInfo)
	OnPliRequest       func(event PliRequestEvent)
	OnZrtpControl      func(packet *ZRTPControlPacket)
	OnZrtpPacket       func(packet ParsedZRTPPacket)
	OnRtpPacket        func(event IncomingRtpEvent)
	OnAudioFrame       func(frame IncomingAudioFrameEvent)
	OnVideoFrame       func(frame IncomingVideoFrameEvent)
	OnVideoAnnexBFrame func(frame IncomingVideoAnnexBFrameEvent)
	OnRtcpPacket       func(event IncomingRtcpEvent)
	OnCallEvent        func(event CallEvent)
	OnEnded            func(reason string)
	OnError            func(err error)
}

// RtcSession is the part of the JS ZaloRtcSession class that
// ZaloCallController drives. The ZaloRtcSession port must implement it.
//
// Methods that are `async` in JS take a context and return an error.
type RtcSession interface {
	// SetEvents installs the session's event callbacks (JS session.on(...)).
	// The controller calls it once, right after creating the session.
	SetEvents(events ZaloRtcSessionEvents)
	GetState() ZaloRtcSessionState
	GetMediaState() ZaloRtcMediaState
	// StartOutgoingCall places a 1-1 call (JS startOutgoingCall).
	StartOutgoingCall(ctx context.Context, calleeID string, options StartOutgoingCallOptions) (*ZaloCallConnectionParams, error)
	// RingIncomingCall decodes an incoming call event and signals "ringing".
	RingIncomingCall(ctx context.Context, callEvent *JSONObject) (*ParsedIncomingCallInfo, error)
	// AcceptIncomingCall answers an incoming 1-1 or group call.
	AcceptIncomingCall(ctx context.Context, callEvent *JSONObject, options AcceptIncomingCallOptions) (*ZaloCallConnectionParams, error)
	// RejectIncomingCall declines an incoming 1-1 or group call.
	RejectIncomingCall(ctx context.Context, callEvent *JSONObject, options RejectIncomingCallOptions) error
	// ReconnectUdp re-binds the UDP socket and redoes the InitCall handshake.
	ReconnectUdp(ctx context.Context, options ReconnectUdpOptions) (*ZaloCallConnectionParams, error)
	// HandoffUdpToExternal stops the local UDP loops and returns the bundle
	// for a mobile app. routingTokenOverride may be nil.
	HandoffUdpToExternal(routingTokenOverride *uint32) (*ZaloMobileDirectHandoffBundle, error)
	// StartGroupCall places a group call (JS startGroupCall).
	StartGroupCall(ctx context.Context, groupID string, options StartGroupCallOptions) (*ZaloCallConnectionParams, error)
	// EndCall hangs up and releases every resource (socket, timers,
	// goroutines). It must be safe to call more than once.
	EndCall(ctx context.Context, reason string) error
}

// RtcSessionFactory creates a session (JS `new ZaloRtcSession(api, options)`).
type RtcSessionFactory func(api SignalingAPI, options ZaloRtcSessionOptions) RtcSession

// DefaultRtcSessionFactory is used by controllers whose options carry no
// SessionFactory. It is nil until the ZaloRtcSession port assigns it (from an
// init function); until then such controllers return an error from every
// method that needs a session.
var DefaultRtcSessionFactory RtcSessionFactory
