// Package callengine is the foundation of the Zalo voice / video call media
// engine. It is a Go port of the `call-engine` directory of
// @softtynet/zca-js 2.3.12 (dist/call-engine), standard library only.
//
// Pieces (each file starts with a "JS name -> Go name" table):
//
//   - packet_codec.go (ZRTPPacketCodec.js): framing of Zalo's ZRTP / ZRTC UDP
//     protocol. Builders for the control packets (InitCall, InitZaviPing,
//     Ping, RelayPing, RequestForward, mic / codec, EndCall), the 5-byte
//     legacy relay media frame and the 9-byte 0x7f multiplexed frame,
//     ParseZRTPPacket for anything received, the default codec strings and
//     BuildZrtcExtendData.
//   - srtp.go (ZaloSrtpSession.js): RTP build / parse, the group call video
//     header extension, and ZaloSrtpSession: SRTP / SRTCP per RFC 3711
//     (AES-CM key derivation, AES-128-CTR, HMAC-SHA1 80 / 32, and Zalo's
//     NULL_AUTH "zero seq" mode used by group calls).
//   - transport.go (ZaloCallTransport.js): ZaloCallTransport, the AES-128-CBC
//     encrypted IPC channel (hex + `$` framing, 4000-character chunks, ack
//     flow control) served on two Unix sockets for an external `ZaloCall`
//     engine or UI.
//   - controller.go (ZaloCallController.js): ZaloCallController, which owns
//     the active RTC session and the IPC transport, bridges the engine's
//     `sendSignal` requests to the Zalo signalling APIs and forwards
//     WebSocket call events to the engine.
//   - call_event.go: CallEvent (models/CallEvent.js) and ParseIncomingCallEvent
//     (from the top of ZaloRtcSession.js), which the controller needs.
//   - session_types.go: the public data types of ZaloRtcSession.d.ts and the
//     RtcSession interface the controller drives. The session itself
//     (ZaloRtcSession.js: UDP socket, handshake, ping loops, RTP / H.264
//     media) is not part of this package yet; its port must implement
//     RtcSession and assign DefaultRtcSessionFactory.
//   - jsvalue.go: JSONObject and the helpers that reproduce JavaScript's
//     dynamic value semantics (property order, ??, String(), Number()).
//
// Conventions of the port:
//
//   - Node Buffer is []byte; packet header integers are fixed-width unsigned
//     types; optional inputs whose JS default is not the zero value are
//     pointers (nil = undefined; see Ptr).
//   - EventEmitter events are callbacks: a struct with one optional function
//     per event (ZaloCallTransportEvents, ZaloCallControllerEvents,
//     ZaloRtcSessionEvents). Callbacks run on the goroutine that produced the
//     event and may call Close / Stop.
//   - Thrown errors are returned errors, prefixed with "zalo call:".
//   - Everything that owns a socket or goroutine has Close (and Wait to join
//     its goroutines).
//
// Wiring: the engine reaches Zalo through SignalingAPI. NewSignalingAPI
// adapts a *protocol.API (signalling calls go through its dynamic Call
// method, with protocol.<Name>Params as the payload) plus a CallEventSource
// that must deliver the WebSocket `call_event` frames; the protocol package
// does not surface those frames itself.
//
// The tests compare the codec, SRTP, IPC framing and incoming-call parser
// byte for byte with the original JavaScript; see testdata/gen.
package callengine
