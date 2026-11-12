package callengine

// Port of call-engine/ZRTPPacketCodec.js (@softtynet/zca-js 2.3.12).
//
// JS name -> Go name
//
//	ZRTPControlCommand (enum)                  -> ZRTPControlCommand + ZRTPControlCommand<Member> consts
//	ZRTPForwardSubCommand (enum)               -> ZRTPForwardSubCommand + ZRTPForwardSubCommand<Member>
//	ZRTPLegacyMediaType (enum)                 -> ZRTPLegacyMediaType + ZRTPLegacyMediaType<Member>
//	ZRTCMediaSubCommand (enum)                 -> ZRTCMediaSubCommand + ZRTCMediaSubCommand<Member>
//	ZRTCRole (enum)                            -> ZRTCRole, ZRTCRoleCaller, ZRTCRoleCallee
//	DEFAULT_ZALO_AUDIO_CODEC                   -> DefaultZaloAudioCodec
//	DEFAULT_ZALO_VIDEO_CODEC                   -> DefaultZaloVideoCodec
//	buildZrtcExtendData                        -> BuildZrtcExtendData
//	uidToUint32                                -> UidToUint32
//	buildInitCallRequest                       -> BuildInitCallRequest
//	buildInitZaviPingRequest                   -> BuildInitZaviPingRequest
//	buildInitCallResponse                      -> BuildInitCallResponse
//	buildPingRequest                           -> BuildPingRequest
//	buildPingResponse                          -> BuildPingResponse
//	buildRelayPingRequest                      -> BuildRelayPingRequest
//	buildRequestForwardPacket                  -> BuildRequestForwardPacket
//	buildGroupVideoQualityBitrateConfigPacket  -> BuildGroupVideoQualityBitrateConfigPacket
//	buildGroupVideoQualityRequestPacket        -> BuildGroupVideoQualityRequestPacket
//	buildAudioCodecMutePacket                  -> BuildAudioCodecMutePacket
//	buildEchoRequest                           -> BuildEchoRequest
//	buildEndCallRequest                        -> BuildEndCallRequest
//	wrapLegacyMediaPacket                      -> WrapLegacyMediaPacket
//	wrapZrtcMediaPacket                        -> WrapZrtcMediaPacket
//	parseZRTPPacket                            -> ParseZRTPPacket
//	(private) writeControlHeader               -> writeControlHeader
//
// Option types keep their JS names (ZRTPInitCallRequestOptions, ...). Parsed
// packet types: ParsedZRTPPacket (tagged union: Family + one non-nil variant),
// ZRTPControlPacket, ZRTPLegacyMediaPacket, ZRTCMultiplexedMediaPacket,
// ZRTCP2PPacket; a "raw" packet is ParsedZRTPPacket.Raw.
//
// Conventions: Node Buffer -> []byte; `number` header fields -> uint32 (the JS
// code applies `>>> 0` everywhere); optional fields whose JS default is not
// the zero value are pointers (nil = undefined, see Ptr). All multi-byte
// header fields are little-endian.

import (
	"encoding/binary"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ZRTPControlCommand is the UDP control command of zrtc::ZRTPPacket
// (`_buildPacketInternal` @ 0x10015830c), stored as uint16 LE at offset 18.
type ZRTPControlCommand uint16

const (
	ZRTPControlCommandAudioCodec       ZRTPControlCommand = 1
	ZRTPControlCommandRelayPing        ZRTPControlCommand = 2
	ZRTPControlCommandEndCall          ZRTPControlCommand = 3
	ZRTPControlCommandPing             ZRTPControlCommand = 5
	ZRTPControlCommandInitCallCaller   ZRTPControlCommand = 11
	ZRTPControlCommandInitCallCallee   ZRTPControlCommand = 12
	ZRTPControlCommandRequestForward   ZRTPControlCommand = 32
	ZRTPControlCommandGroupCallMessage ZRTPControlCommand = 33
	ZRTPControlCommandZaviRoomUpdated  ZRTPControlCommand = 50
	ZRTPControlCommandInitZaviPing     ZRTPControlCommand = 51
)

// ZRTPForwardSubCommand is the sub-command (byte 20) of a RequestForward
// control packet (cmd = 32 / 0x0020). Matches
// GroupCallPeer::startStopVideoCapture, GroupCallController::vidSetLocalOffCamera
// (`0x00090708 >> (mode * 8)`: mode 1 = OnCamera -> 7, mode 0 = OffCamera -> 8),
// vidSendSignalOffCamera and _handleZRTPReqForward.
type ZRTPForwardSubCommand uint8

const (
	ZRTPForwardSubCommandOnMic                     ZRTPForwardSubCommand = 5
	ZRTPForwardSubCommandOffMic                    ZRTPForwardSubCommand = 6
	ZRTPForwardSubCommandOnCamera                  ZRTPForwardSubCommand = 7
	ZRTPForwardSubCommandOffCamera                 ZRTPForwardSubCommand = 8
	ZRTPForwardSubCommandOffCameraCallKit          ZRTPForwardSubCommand = 9
	ZRTPForwardSubCommandShareScreen               ZRTPForwardSubCommand = 9 // same value as OffCameraCallKit upstream
	ZRTPForwardSubCommandVideoControl              ZRTPForwardSubCommand = 10
	ZRTPForwardSubCommandPing                      ZRTPForwardSubCommand = 11
	ZRTPForwardSubCommandVideoQualityBitrateConfig ZRTPForwardSubCommand = 12
	ZRTPForwardSubCommandVideoQualityRequest       ZRTPForwardSubCommand = 13
	ZRTPForwardSubCommandPong                      ZRTPForwardSubCommand = 16
	ZRTPForwardSubCommandPartnerSuspendVideo       ZRTPForwardSubCommand = 17
)

// ZRTPLegacyMediaType is the first byte of a media packet relayed by the Zalo
// relay server:
//   - outgoing, 5-byte header `[type(1)] [routingToken(4 LE)] [RTP/RTCP]`: {3, 5, 7, 13, 15}
//   - incoming RTP from the relay, 1-byte header `[type(1)] [RTP]`: {4, 7, 14}
//   - incoming RTCP from the relay, 5-byte header: {5, 15}
type ZRTPLegacyMediaType uint8

const (
	ZRTPLegacyMediaTypeAudioRtp         ZRTPLegacyMediaType = 3
	ZRTPLegacyMediaTypeIncomingAudioRtp ZRTPLegacyMediaType = 4
	ZRTPLegacyMediaTypeAudioRtcp        ZRTPLegacyMediaType = 5
	ZRTPLegacyMediaTypeAudioFec         ZRTPLegacyMediaType = 7
	ZRTPLegacyMediaTypeVideoRtp         ZRTPLegacyMediaType = 13
	ZRTPLegacyMediaTypeIncomingVideoRtp ZRTPLegacyMediaType = 14
	ZRTPLegacyMediaTypeVideoRtcp        ZRTPLegacyMediaType = 15
)

// ZRTCMediaSubCommand is the sub-command (uint16 LE at offset 7) of a ZRTC
// multiplexed media packet (byte 0 == 0x7f, 9-byte header).
type ZRTCMediaSubCommand uint16

const (
	ZRTCMediaSubCommandP2PPingRequest  ZRTCMediaSubCommand = 1
	ZRTCMediaSubCommandP2PPingResponse ZRTCMediaSubCommand = 2
	ZRTCMediaSubCommandP2PInitCaller   ZRTCMediaSubCommand = 3
	ZRTCMediaSubCommandP2PInitCallee   ZRTCMediaSubCommand = 4
	ZRTCMediaSubCommandAudioRtp        ZRTCMediaSubCommand = 6
	ZRTCMediaSubCommandAudioRtcp       ZRTCMediaSubCommand = 7
	ZRTCMediaSubCommandVideoRtp        ZRTCMediaSubCommand = 8
	ZRTCMediaSubCommandVideoRtcp       ZRTCMediaSubCommand = 9
	ZRTCMediaSubCommandAudioFec        ZRTCMediaSubCommand = 10
)

// ZRTCRole is byte 2 of a ZRTC multiplexed packet.
type ZRTCRole uint8

const (
	ZRTCRoleCaller ZRTCRole = 0
	ZRTCRoleCallee ZRTCRole = 1
)

// DefaultZaloAudioCodec is the Opus codec string ZaloCall builds for
// sendSignal 416 (JS: JSON.stringify of the codec list).
const DefaultZaloAudioCodec = `[{"dynamicFptime":0,"frmPtime":20,"name":"opus/16000/1","payload":112}]`

// DefaultZaloVideoCodec is the codec string for video calls. Upstream it is
// identical to the audio one (the h264 codec travels in extendData.video).
const DefaultZaloVideoCodec = `[{"dynamicFptime":0,"frmPtime":20,"name":"opus/16000/1","payload":112}]`

// ZrtcExtendDataOptions are the inputs of BuildZrtcExtendData.
type ZrtcExtendDataOptions struct {
	RtpAddress  string
	RtcpAddress string // "" = RtpAddress
	IsVideo     bool
	SrtpMode    *int   // default 0
	SrtpKey     string // "" = omitted
	Platform    *int   // default 2
	PacketMode  *int   // default 2
}

func intOr(p *int, def int) int {
	if p != nil {
		return *p
	}
	return def
}

// BuildZrtcExtendData builds the `extendData` object exactly as ZaloCall does
// for sendSignal 416 / answer 402. Stringify(result) equals the JS
// JSON.stringify output byte for byte.
//
// Like CallController::getExtendData (0x10016871c) the video codec list is
// always attached, so a voice call can be upgraded to video or toggle the
// camera mid-call.
func BuildZrtcExtendData(options ZrtcExtendDataOptions) *JSONObject {
	rtp := options.RtpAddress
	rtcp := options.RtcpAddress
	if rtcp == "" {
		rtcp = rtp
	}
	callType := 0
	if options.IsVideo {
		callType = 1
	}
	extend := NewJSONObject(
		"callType", callType,
		"fecTP", 0,
		"gccAudio", 0,
		"gccEarlyCall", 0,
		"gccMode", 0,
		"gccSVLR", 0,
		"maxFT", 120,
		"newZrtc", 1,
		"packetMode", intOr(options.PacketMode, 2),
		"platform", intOr(options.Platform, 2),
		"sP2P", 0,
		"serverAddr", []any{NewJSONObject(
			"rtcp", rtcp,
			"rtcpIPv6", "::FFFF:"+rtcp,
			"rtp", rtp,
			"rtpIPv6", "::FFFF:"+rtp,
			"tpType", 0,
		)},
		"spTcp", 0,
		"srtcp", 0,
		"srtpMode", intOr(options.SrtpMode, 0),
		"supportCallBusy", 0,
		"supportHevcDecode", 0,
		"tpType", 0,
	)
	if options.SrtpKey != "" {
		extend.Set("srtpKey", options.SrtpKey)
	}
	extend.Set("video", NewJSONObject(
		"codec", []any{NewJSONObject("name", "h264", "payload", 97)},
	))
	return extend
}

var (
	uidDecimalRe = regexp.MustCompile(`^[+-]?[0-9]+$`)
	uidMask32    = big.NewInt(0xffffffff)
)

// UidToUint32 reduces a 64-bit Zalo UID given as a string to the uint32 used
// in the ZRTPPacket header (`Number(BigInt(uid) & 0xffffffffn)`).
//
// "" is 0. A string BigInt() rejects falls back to `parseInt(uid, 10) || 0`
// truncated to 32 bits. For a JS `number` argument (`uid >>> 0`) convert with
// uint32() yourself.
func UidToUint32(uid string) uint32 {
	if uid == "" {
		return 0
	}
	s := jsTrim(uid)
	if s == "" { // BigInt("  ") === 0n
		return 0
	}
	var n *big.Int
	switch {
	case uidDecimalRe.MatchString(s):
		n, _ = new(big.Int).SetString(s, 10)
	case len(s) > 2 && s[0] == '0' && strings.ContainsRune("xXoObB", rune(s[1])) && !strings.ContainsAny(s[2:], "+-_"):
		base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[s[1]]
		n, _ = new(big.Int).SetString(s[2:], base)
	}
	if n != nil {
		// big.Int And on a negative value uses two's complement, like BigInt.
		return uint32(new(big.Int).And(n, uidMask32).Uint64())
	}
	return jsToUint32(jsParseInt10(uid)) // NaN -> 0
}

// writeControlHeader fills the 21-byte control header:
//
//	[0]      packetType (1 = request, 2 = response)
//	[1]      subType (0x7e handshake / 0x01 control)
//	[2..5]   seqNum       uint32 LE
//	[6..9]   headerCallId uint32 LE
//	[10..13] fromUid      uint32 LE
//	[14..17] toUid        uint32 LE (or the routing token)
//	[18..19] cmd          uint16 LE
//	[20]     flags / sub-command
func writeControlHeader(buf []byte, packetType, subType byte, seqNum, headerCallID, fromUID, toUID uint32, cmd ZRTPControlCommand, flags byte) {
	buf[0] = packetType
	buf[1] = subType
	binary.LittleEndian.PutUint32(buf[2:], seqNum)
	binary.LittleEndian.PutUint32(buf[6:], headerCallID)
	binary.LittleEndian.PutUint32(buf[10:], fromUID)
	binary.LittleEndian.PutUint32(buf[14:], toUID)
	binary.LittleEndian.PutUint16(buf[18:], uint16(cmd))
	buf[20] = flags
}

// ZRTPInitCallRequestOptions are the inputs of BuildInitCallRequest.
type ZRTPInitCallRequestOptions struct {
	IsCaller     *bool   // default true
	SeqNum       uint32  // default 0
	HeaderCallID *uint32 // default CallID
	CallID       uint32
	FromUID      uint32
	ToUID        uint32
	Flags        *uint8  // default 1; 6 selects the alternate body layout
	SubFlags     *uint32 // default ToUID
	SessID       string
	// ZrtcConfig is appended after SessID (length-prefixed) when ExtraData is
	// nil and ZrtcConfig is not empty.
	ZrtcConfig string
	// ExtraData is the binary blob appended after SessID. nil = undefined; a
	// non-nil empty slice still writes a zero uint16 length (JS: `extraData: ""`).
	// Group calls on `zavi` use []byte{debugLoopback(0), 0x05, isVideo ? 1 : 0, 0x01}.
	ExtraData     []byte
	DebugLoopback uint8 // only used when Flags == 6
}

// BuildInitCallRequest builds the UDP `InitCall` packet (0x01 0x7e, cmd = 11
// for the caller or 12 for the callee) sent to Zalo's `rtpaddr` server
// (zrtc::ZRTPPacket::_buildPacketInternal @ 0x10015830c).
//
// Body after the 21-byte header, default layout:
//
//	[21..24] callId uint32 LE, [25..28] subFlags uint32 LE,
//	[29..30] len(sessId) uint16 LE, sessId, then optionally uint16 LE length + extra data
//
// Layout when flags == 6:
//
//	[21..24] callId, [25] isCaller, [26] 0x05, [27] debugLoopback,
//	[28..29] len(sessId), sessId, then optionally uint16 LE length + extra data
func BuildInitCallRequest(options ZRTPInitCallRequestOptions) []byte {
	isCaller := options.IsCaller == nil || *options.IsCaller
	cmd := ZRTPControlCommandInitCallCallee
	if isCaller {
		cmd = ZRTPControlCommandInitCallCaller
	}
	headerCallID := options.CallID
	if options.HeaderCallID != nil {
		headerCallID = *options.HeaderCallID
	}
	flags := uint8(1)
	if options.Flags != nil {
		flags = *options.Flags
	}
	subFlags := options.ToUID
	if options.SubFlags != nil {
		subFlags = *options.SubFlags
	}
	sessBytes := []byte(options.SessID)
	var cfgBytes []byte
	hasCfg := false
	if options.ExtraData != nil {
		cfgBytes, hasCfg = options.ExtraData, true
	} else if options.ZrtcConfig != "" {
		cfgBytes, hasCfg = []byte(options.ZrtcConfig), true
	}
	cfgLen := 0
	if hasCfg {
		cfgLen = 2 + len(cfgBytes)
	}

	if flags == 6 {
		buf := make([]byte, 21+4+3+2+len(sessBytes)+cfgLen)
		writeControlHeader(buf, 1, 0x7e, options.SeqNum, headerCallID, options.FromUID, options.ToUID, cmd, flags)
		binary.LittleEndian.PutUint32(buf[21:], options.CallID)
		if isCaller {
			buf[25] = 1
		}
		buf[26] = 5
		buf[27] = options.DebugLoopback
		binary.LittleEndian.PutUint16(buf[28:], uint16(len(sessBytes)))
		copy(buf[30:], sessBytes)
		if hasCfg {
			offset := 30 + len(sessBytes)
			binary.LittleEndian.PutUint16(buf[offset:], uint16(len(cfgBytes)))
			copy(buf[offset+2:], cfgBytes)
		}
		return buf
	}

	buf := make([]byte, 21+4+4+2+len(sessBytes)+cfgLen)
	writeControlHeader(buf, 1, 0x7e, options.SeqNum, headerCallID, options.FromUID, options.ToUID, cmd, flags)
	binary.LittleEndian.PutUint32(buf[21:], options.CallID)
	binary.LittleEndian.PutUint32(buf[25:], subFlags)
	binary.LittleEndian.PutUint16(buf[29:], uint16(len(sessBytes)))
	copy(buf[31:], sessBytes)
	if hasCfg {
		offset := 31 + len(sessBytes)
		binary.LittleEndian.PutUint16(buf[offset:], uint16(len(cfgBytes)))
		copy(buf[offset+2:], cfgBytes)
	}
	return buf
}

// ZRTPInitZaviPingOptions are the inputs of BuildInitZaviPingRequest.
type ZRTPInitZaviPingOptions struct {
	SeqNum        uint32
	HeaderCallID  uint32
	CallID        uint32
	FromUID       uint32
	RoutingToken  uint32
	SessID        string
	SubCmd        *uint8 // default 1
	SubFlags      uint32
	IsVideo       bool
	DebugLoopback uint8
	// ExtraData defaults (nil) to []byte{DebugLoopback, 0x05, IsVideo ? 1 : 0}.
	ExtraData []byte
}

// BuildInitZaviPingRequest builds the UDP `InitZaviPing` packet (0x01 0x7e,
// cmd = 51 / 0x0033, subCmd = 1) sent periodically to the `zavi` SFU in a
// group call (GroupCallController::_sendRequestZRTPPing @ 0x100201dd0,
// ZRTPPacket::initZRTPPacketRequestInitZaviPing @ 0x100157ad4).
func BuildInitZaviPingRequest(options ZRTPInitZaviPingOptions) []byte {
	subCmd := uint8(1)
	if options.SubCmd != nil {
		subCmd = *options.SubCmd
	}
	sessBytes := []byte(options.SessID)
	extraBytes := options.ExtraData
	if extraBytes == nil {
		video := byte(0)
		if options.IsVideo {
			video = 1
		}
		extraBytes = []byte{options.DebugLoopback, 0x05, video}
	}
	buf := make([]byte, 21+4+4+2+len(sessBytes)+2+len(extraBytes))
	writeControlHeader(buf, 1, 0x7e, options.SeqNum, options.HeaderCallID, options.FromUID, options.RoutingToken, ZRTPControlCommandInitZaviPing, subCmd)
	binary.LittleEndian.PutUint32(buf[21:], options.CallID)
	binary.LittleEndian.PutUint32(buf[25:], options.SubFlags)
	binary.LittleEndian.PutUint16(buf[29:], uint16(len(sessBytes)))
	copy(buf[31:], sessBytes)
	extraOffset := 31 + len(sessBytes)
	binary.LittleEndian.PutUint16(buf[extraOffset:], uint16(len(extraBytes)))
	copy(buf[extraOffset+2:], extraBytes)
	return buf
}

// ZRTPInitCallResponseOptions are the inputs of BuildInitCallResponse.
type ZRTPInitCallResponseOptions struct {
	IsCaller     *bool // default true
	SeqNum       uint32
	HeaderCallID uint32
	CallID       uint32
	FromUID      uint32
	ToUID        uint32
	Flags        *uint8 // default 1
	ErrorCode    int32
	RoutingToken uint32 // 0 is written as 1
	SessID       string
}

// BuildInitCallResponse builds the UDP `InitCall` response (0x02 0x7e,
// cmd = 11 | 12), matching zrtc::ZRTPPacket::_parsePacketInternal
// (0x100158db8) and zrtc::CallController (0x100177920):
//
//	[21..24] errorCode, [25..28] callId, [29..32] routingToken,
//	[33..34] len(sessId), sessId
func BuildInitCallResponse(options ZRTPInitCallResponseOptions) []byte {
	isCaller := options.IsCaller == nil || *options.IsCaller
	cmd := ZRTPControlCommandInitCallCallee
	if isCaller {
		cmd = ZRTPControlCommandInitCallCaller
	}
	flags := uint8(1)
	if options.Flags != nil {
		flags = *options.Flags
	}
	routingToken := options.RoutingToken
	if routingToken == 0 {
		routingToken = 1
	}
	sessBytes := []byte(options.SessID)
	buf := make([]byte, 35+len(sessBytes))
	writeControlHeader(buf, 2, 0x7e, options.SeqNum, options.HeaderCallID, options.FromUID, options.ToUID, cmd, flags)
	binary.LittleEndian.PutUint32(buf[21:], uint32(options.ErrorCode))
	binary.LittleEndian.PutUint32(buf[25:], options.CallID)
	binary.LittleEndian.PutUint32(buf[29:], routingToken)
	binary.LittleEndian.PutUint16(buf[33:], uint16(len(sessBytes)))
	copy(buf[35:], sessBytes)
	return buf
}

// ZRTPPingRequestOptions are the inputs of BuildPingRequest and
// BuildPingResponse.
type ZRTPPingRequestOptions struct {
	SeqNum  uint32
	CallID  uint32
	FromUID uint32
	ToUID   uint32
	// ElapsedMs is the decimal text written into the packet (JS:
	// String(elapsedMs), a number or a string such as an echoed pingString).
	ElapsedMs string
	// MinByteLength pads a ping request with zeros (default 40). Ignored by
	// BuildPingResponse.
	MinByteLength *int
	// ErrorCode is only used by BuildPingResponse.
	ErrorCode uint32
}

// BuildPingRequest builds the UDP `Ping` packet (0x01 0x01, cmd = 5) sent
// periodically to the relay: `[21..22] len uint16 LE`, the elapsed text, zero
// padding up to MinByteLength.
func BuildPingRequest(options ZRTPPingRequestOptions) []byte {
	elapsedBytes := []byte(options.ElapsedMs)
	minLen := intOr(options.MinByteLength, 40)
	rawLen := 21 + 2 + len(elapsedBytes)
	buf := make([]byte, max(rawLen, minLen))
	writeControlHeader(buf, 1, 0x01, options.SeqNum, options.CallID, options.FromUID, options.ToUID, ZRTPControlCommandPing, 0x01)
	binary.LittleEndian.PutUint16(buf[21:], uint16(len(elapsedBytes)))
	copy(buf[23:], elapsedBytes)
	return buf
}

// BuildPingResponse builds the UDP `Ping` response (0x02 0x01, cmd = 5):
// `[21..24] errorCode, [25..26] len, text`.
func BuildPingResponse(options ZRTPPingRequestOptions) []byte {
	elapsedBytes := []byte(options.ElapsedMs)
	buf := make([]byte, 21+4+2+len(elapsedBytes))
	writeControlHeader(buf, 2, 0x01, options.SeqNum, options.CallID, options.FromUID, options.ToUID, ZRTPControlCommandPing, 0x01)
	binary.LittleEndian.PutUint32(buf[21:], options.ErrorCode)
	binary.LittleEndian.PutUint16(buf[25:], uint16(len(elapsedBytes)))
	copy(buf[27:], elapsedBytes)
	return buf
}

// ZRTPRelayPingRequestOptions are the inputs of BuildRelayPingRequest.
type ZRTPRelayPingRequestOptions struct {
	SeqNum       uint32
	CallID       uint32
	FromUID      uint32
	RoutingToken uint32
	SessID       string
}

// BuildRelayPingRequest builds the UDP `RequestPing` packet (0x01 0x01,
// cmd = 2) sent to the Zalo relay
// (zrtc::ZRTPPacket::initZRTPPacketRequestPing @ 0x100157b88).
func BuildRelayPingRequest(options ZRTPRelayPingRequestOptions) []byte {
	sessBytes := []byte(options.SessID)
	buf := make([]byte, 21+2+len(sessBytes))
	writeControlHeader(buf, 1, 0x01, options.SeqNum, options.CallID, options.FromUID, options.RoutingToken, ZRTPControlCommandRelayPing, 0x01)
	binary.LittleEndian.PutUint16(buf[21:], uint16(len(sessBytes)))
	copy(buf[23:], sessBytes)
	return buf
}

// ZRTPRequestForwardOptions are the inputs of BuildRequestForwardPacket.
type ZRTPRequestForwardOptions struct {
	SeqNum       uint32
	SeqID        uint32 // written in the headerCallId slot
	FromUID      uint32
	RoutingToken uint32
	SubCmd       ZRTPForwardSubCommand
	Payload      []byte // JS accepts a string too: pass []byte(s)
}

// BuildRequestForwardPacket builds the UDP `RequestForward` packet (0x01 0x01,
// cmd = 32 / 0x0020) used for Ping (subCmd 11) / Pong (16), camera control
// (7, 8, 9) and group video quality config / request (12, 13)
// (zrtc::ZRTPPacket::_buildPacketInternal @ 0x1001586a4 & 0x1001587c0).
//
// subCmd 12 (VideoQualityBitrateConfig) and 13 (VideoQualityRequest) carry a
// 2-byte uint16 LE payload length at offset 21; every other subCmd
// (7, 8, 9, 10, 11, 16, 17) a 4-byte uint32 LE length.
func BuildRequestForwardPacket(options ZRTPRequestForwardOptions) []byte {
	payload := options.Payload
	subCmd := options.SubCmd
	useUint16Length := subCmd == ZRTPForwardSubCommandVideoQualityBitrateConfig ||
		subCmd == ZRTPForwardSubCommandVideoQualityRequest
	lenFieldBytes := 4
	if useUint16Length {
		lenFieldBytes = 2
	}
	buf := make([]byte, 21+lenFieldBytes+len(payload))
	writeControlHeader(buf, 1, 0x01, options.SeqNum, options.SeqID, options.FromUID, options.RoutingToken, ZRTPControlCommandRequestForward, byte(subCmd))
	if useUint16Length {
		binary.LittleEndian.PutUint16(buf[21:], uint16(len(payload)))
	} else {
		binary.LittleEndian.PutUint32(buf[21:], uint32(len(payload)))
	}
	copy(buf[21+lenFieldBytes:], payload)
	return buf
}

// ZRTPVideoQualityConfigEntry is one quality level of a group video sender.
type ZRTPVideoQualityConfigEntry struct {
	QualityID uint8
	// Bitrate is in kbps on the wire. When building, a value above 10000 is
	// taken as bps and divided by 1000 (rounded), anything else is used as
	// kbps (minimum 1).
	Bitrate uint32
	Width   uint16
	Height  uint16
}

// ZRTPGroupVideoQualityBitrateConfigOptions are the inputs of
// BuildGroupVideoQualityBitrateConfigPacket.
type ZRTPGroupVideoQualityBitrateConfigOptions struct {
	SeqNum       uint32
	SeqID        uint32
	FromUID      uint32
	RoutingToken uint32
	// Entries defaults (empty) to {qualityId 0, 300 kbps, 320x240}.
	Entries []ZRTPVideoQualityConfigEntry
}

// BuildGroupVideoQualityBitrateConfigPacket builds the RequestForward packet
// that advertises the sender's video quality levels in a group call (cmd = 32,
// subCmd = 12 — GroupCallController::sendVideoQualityBitrateConfig @
// 0x1001f9298). Payload: `[count(1)]` then per entry
// `[qualityId(1)] [bitrateKbps(4 LE)] [width(2 LE)] [height(2 LE)]`.
func BuildGroupVideoQualityBitrateConfigPacket(options ZRTPGroupVideoQualityBitrateConfigOptions) []byte {
	entries := options.Entries
	if len(entries) == 0 {
		entries = []ZRTPVideoQualityConfigEntry{{QualityID: 0, Bitrate: 300, Width: 320, Height: 240}}
	}
	payload := make([]byte, 1+len(entries)*9)
	payload[0] = byte(len(entries))
	for i, entry := range entries {
		offset := 1 + i*9
		// GroupCallConfig::BuildQualityBitrateConfigs (0x100449f94) divides
		// maxBitrateBps by 1000 (kbps).
		bitrateKbps := entry.Bitrate
		if entry.Bitrate > 10000 {
			bitrateKbps = (entry.Bitrate + 500) / 1000 // Math.round
		}
		if bitrateKbps < 1 {
			bitrateKbps = 1
		}
		payload[offset] = entry.QualityID
		binary.LittleEndian.PutUint32(payload[offset+1:], bitrateKbps)
		binary.LittleEndian.PutUint16(payload[offset+5:], entry.Width)
		binary.LittleEndian.PutUint16(payload[offset+7:], entry.Height)
	}
	return BuildRequestForwardPacket(ZRTPRequestForwardOptions{
		SeqNum:       options.SeqNum,
		SeqID:        options.SeqID,
		FromUID:      options.FromUID,
		RoutingToken: options.RoutingToken,
		SubCmd:       ZRTPForwardSubCommandVideoQualityBitrateConfig,
		Payload:      payload,
	})
}

// ZRTPVideoQualityRequestEntry asks the SFU for one partner's video stream.
type ZRTPVideoQualityRequestEntry struct {
	PartnerUID uint32
	// QualityID: 1 = standard/high (default when nil), 0 = low, 0xff (-1) =
	// pause/stop. Always set in parsed packets.
	QualityID *uint8
}

// ZRTPGroupVideoQualityRequestOptions are the inputs of
// BuildGroupVideoQualityRequestPacket.
type ZRTPGroupVideoQualityRequestOptions struct {
	SeqNum       uint32
	SeqID        uint32
	FromUID      uint32
	RoutingToken uint32
	Partners     []ZRTPVideoQualityRequestEntry
}

// BuildGroupVideoQualityRequestPacket builds the RequestForward packet that
// subscribes to the video streams of group call members on the `zavi` SFU
// (cmd = 32, subCmd = 13 — GroupCallController::sendVideoQualityRequest @
// 0x100204fd8). Without it the SFU does NOT forward that member's 0x0e
// (IncomingVideoRtp) packets. Payload: `[count(1)]` then per partner
// `[partnerUid(4 LE)] [qualityId(1)]`.
func BuildGroupVideoQualityRequestPacket(options ZRTPGroupVideoQualityRequestOptions) []byte {
	partners := options.Partners
	payload := make([]byte, 1+len(partners)*5)
	payload[0] = byte(len(partners))
	for i, partner := range partners {
		offset := 1 + i*5
		binary.LittleEndian.PutUint32(payload[offset:], partner.PartnerUID)
		qID := uint8(1)
		if partner.QualityID != nil {
			qID = *partner.QualityID
		}
		payload[offset+4] = qID
	}
	return BuildRequestForwardPacket(ZRTPRequestForwardOptions{
		SeqNum:       options.SeqNum,
		SeqID:        options.SeqID,
		FromUID:      options.FromUID,
		RoutingToken: options.RoutingToken,
		SubCmd:       ZRTPForwardSubCommandVideoQualityRequest,
		Payload:      payload,
	})
}

// ZRTPAudioCodecMuteOptions are the inputs of BuildAudioCodecMutePacket.
type ZRTPAudioCodecMuteOptions struct {
	SeqNum       uint32
	CallID       uint32
	FromUID      uint32
	RoutingToken uint32
	Muted        bool
	CodecType    *uint8 // overrides Muted when set
}

// BuildAudioCodecMutePacket builds the mic / audio codec state control packet
// (0x01 0x01, cmd = 1, byte 21 = codecType: 9 = mute, 3 = Opus unmute)
// (GroupCallController::audSetLocalMuteState / _handleAudioCodecChanged @
// 0x100206bc0).
func BuildAudioCodecMutePacket(options ZRTPAudioCodecMuteOptions) []byte {
	buf := make([]byte, 22)
	codecType := uint8(3)
	if options.CodecType != nil {
		codecType = *options.CodecType
	} else if options.Muted {
		codecType = 9
	}
	writeControlHeader(buf, 1, 0x01, options.SeqNum, options.CallID, options.FromUID, options.RoutingToken, ZRTPControlCommandAudioCodec, 0x01)
	buf[21] = codecType
	return buf
}

// ZRTPEchoRequestOptions are the inputs of BuildEchoRequest.
type ZRTPEchoRequestOptions struct {
	SeqNum  uint32
	CallID  uint32
	FromUID uint32
	ToUID   uint32
	Token   uint32
}

// BuildEchoRequest builds the UDP `Echo` packet (0x01 0x01, cmd = 3,
// `[21..24] token`).
func BuildEchoRequest(options ZRTPEchoRequestOptions) []byte {
	buf := make([]byte, 25)
	writeControlHeader(buf, 1, 0x01, options.SeqNum, options.CallID, options.FromUID, options.ToUID, ZRTPControlCommandEndCall, 0x01)
	binary.LittleEndian.PutUint32(buf[21:], options.Token)
	return buf
}

// ZRTPEndCallRequestOptions are the inputs of BuildEndCallRequest.
type ZRTPEndCallRequestOptions struct {
	SeqNum       uint32
	CallID       uint32
	FromUID      uint32
	ToUID        uint32  // used when RoutingToken is nil
	RoutingToken *uint32 // written in the toUid slot
	Flags        uint8
}

// BuildEndCallRequest builds the UDP `RequestEndCall` packet (0x01 0x7e,
// cmd = 3, 25 bytes), matching
// zrtc::ZRTPPacket::initZRTPPacketRequestEndCall (0x100157b44) and
// _buildPacketInternal (0x10015830c). The headerCallId slot is 0 and the call
// ID is at offset 21.
func BuildEndCallRequest(options ZRTPEndCallRequestOptions) []byte {
	buf := make([]byte, 25)
	routingOrTo := options.ToUID
	if options.RoutingToken != nil {
		routingOrTo = *options.RoutingToken
	}
	writeControlHeader(buf, 1, 0x7e, options.SeqNum, 0, options.FromUID, routingOrTo, ZRTPControlCommandEndCall, options.Flags)
	binary.LittleEndian.PutUint32(buf[21:], options.CallID)
	return buf
}

// WrapLegacyMediaPacket wraps a WebRTC RTP/RTCP/SRTP packet in Zalo's 5-byte
// legacy media frame (byte 0 in {3, 5, 7, 13, 15} + routingId uint32 LE).
func WrapLegacyMediaPacket(mediaType ZRTPLegacyMediaType, routingID uint32, rtpOrRtcpPayload []byte) []byte {
	out := make([]byte, 5+len(rtpOrRtcpPayload))
	out[0] = byte(mediaType)
	binary.LittleEndian.PutUint32(out[1:], routingID)
	copy(out[5:], rtpOrRtcpPayload)
	return out
}

// WrapZrtcMediaPacket wraps a WebRTC RTP/RTCP/SRTP packet in the 9-byte ZRTC
// multiplexed media frame:
// `[0x7f, 0x00, role, routingToken(4 LE), subCmd(2 LE)] + [RTP/RTCP]`.
// The JS default role is ZRTCRoleCaller.
func WrapZrtcMediaPacket(subCmd ZRTCMediaSubCommand, routingToken uint32, rtpOrRtcpPayload []byte, role ZRTCRole) []byte {
	out := make([]byte, 9+len(rtpOrRtcpPayload))
	out[0] = 0x7f
	out[1] = 0x00
	out[2] = byte(role)
	binary.LittleEndian.PutUint32(out[3:], routingToken)
	binary.LittleEndian.PutUint16(out[7:], uint16(subCmd))
	copy(out[9:], rtpOrRtcpPayload)
	return out
}

// ZRTPPacketFamily tags the variant held by a ParsedZRTPPacket (JS `family`).
type ZRTPPacketFamily string

const (
	ZRTPPacketFamilyControl     ZRTPPacketFamily = "control"
	ZRTPPacketFamilyLegacyMedia ZRTPPacketFamily = "legacy_media"
	ZRTPPacketFamilyZrtcMedia   ZRTPPacketFamily = "zrtc_media"
	ZRTPPacketFamilyZrtcP2P     ZRTPPacketFamily = "zrtc_p2p"
	ZRTPPacketFamilyRaw         ZRTPPacketFamily = "raw"
)

// ParsedZRTPPacket is the result of ParseZRTPPacket: Family says which one of
// the variant fields is set.
type ParsedZRTPPacket struct {
	Family      ZRTPPacketFamily
	Control     *ZRTPControlPacket          // Family == "control"
	LegacyMedia *ZRTPLegacyMediaPacket      // Family == "legacy_media"
	ZrtcMedia   *ZRTCMultiplexedMediaPacket // Family == "zrtc_media"
	ZrtcP2P     *ZRTCP2PPacket              // Family == "zrtc_p2p"
	Raw         []byte                      // Family == "raw": the whole input
}

// ZRTPVideoQualityRequest is a parsed entry of a VideoQualityRequest payload.
type ZRTPVideoQualityRequest struct {
	PartnerUID uint32
	QualityID  uint8
}

// ZRTPControlPacket is a parsed control / handshake packet (byte 0 = 0x01
// request or 0x02 response). Optional fields are nil when the JS parser
// leaves them undefined.
type ZRTPControlPacket struct {
	IsResponse   bool
	PacketType   uint8 // 1 | 2
	SubType      uint8
	SeqNum       uint32
	HeaderCallID uint32
	FromUID      uint32
	ToUID        uint32
	Cmd          ZRTPControlCommand
	Flags        uint8

	CallID   *uint32
	SubFlags *uint32
	// ErrorCode is read as int32 LE, except for a Ping response where the JS
	// parser reads it unsigned; int64 holds both.
	ErrorCode            *int64
	RoutingToken         *uint32
	SessID               *string
	ZrtcConfig           *string // ExtraData decoded as UTF-8 (InitCall requests)
	ExtraData            []byte
	RoomPartnerUIDs      []uint32 // non-nil (possibly empty) when parsed
	AudioCodecType       *uint8
	VideoQualityConfigs  []ZRTPVideoQualityConfigEntry // non-nil when parsed
	VideoQualityRequests []ZRTPVideoQualityRequest     // non-nil when parsed
	PingString           *string
	ForwardPayload       []byte // non-nil (possibly empty) when parsed
	EchoToken            *uint32
	RawBody              []byte // everything after the 21-byte header
}

// ZRTPLegacyMediaPacket is a parsed relay media packet.
type ZRTPLegacyMediaPacket struct {
	MediaType  ZRTPLegacyMediaType
	IsVideo    bool
	IsRtcp     bool
	IsFec      bool
	RoutingID  uint32 // 0 for the 1-byte-header incoming form
	RtpPayload []byte
}

// ZRTCMultiplexedMediaPacket is a parsed 0x7f media packet.
type ZRTCMultiplexedMediaPacket struct {
	Version      uint8
	Role         ZRTCRole
	RoutingToken uint32
	SubCmd       ZRTCMediaSubCommand
	IsVideo      bool
	IsRtcp       bool
	IsFec        bool
	RtpPayload   []byte
}

// ZRTCP2PPacket is a parsed 0x7f P2P (non-media) packet.
type ZRTCP2PPacket struct {
	Version      uint8
	Role         ZRTCRole
	RoutingToken uint32
	SubCmd       uint16
	SeqNum       uint32
	CallID       uint32
	Payload      []byte
}

// decodeUTF8 is Buffer.toString("utf-8"): the WHATWG UTF-8 decoder, where
// every maximal invalid subsequence becomes one U+FFFD.
func decodeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	var codePoint rune
	bytesNeeded, bytesSeen := 0, 0
	lower, upper := byte(0x80), byte(0xbf)
	for i := 0; i < len(b); i++ {
		c := b[i]
		if bytesNeeded == 0 {
			switch {
			case c <= 0x7f:
				sb.WriteByte(c)
			case c >= 0xc2 && c <= 0xdf:
				bytesNeeded, codePoint = 1, rune(c&0x1f)
			case c >= 0xe0 && c <= 0xef:
				if c == 0xe0 {
					lower = 0xa0
				}
				if c == 0xed {
					upper = 0x9f
				}
				bytesNeeded, codePoint = 2, rune(c&0x0f)
			case c >= 0xf0 && c <= 0xf4:
				if c == 0xf0 {
					lower = 0x90
				}
				if c == 0xf4 {
					upper = 0x8f
				}
				bytesNeeded, codePoint = 3, rune(c&0x07)
			default:
				sb.WriteRune(utf8.RuneError)
			}
			continue
		}
		if c < lower || c > upper {
			codePoint, bytesNeeded, bytesSeen = 0, 0, 0
			lower, upper = 0x80, 0xbf
			sb.WriteRune(utf8.RuneError)
			i-- // reprocess this byte as the start of a new sequence
			continue
		}
		lower, upper = 0x80, 0xbf
		codePoint = codePoint<<6 | rune(c&0x3f)
		bytesSeen++
		if bytesSeen == bytesNeeded {
			sb.WriteRune(codePoint)
			codePoint, bytesNeeded, bytesSeen = 0, 0, 0
		}
	}
	if bytesNeeded != 0 {
		sb.WriteRune(utf8.RuneError)
	}
	return sb.String()
}

func le16(b []byte, off int) int      { return int(binary.LittleEndian.Uint16(b[off:])) }
func le32(b []byte, off int) uint32   { return binary.LittleEndian.Uint32(b[off:]) }
func le32s(b []byte, off int) *int64  { v := int64(int32(le32(b, off))); return &v }
func le32p(b []byte, off int) *uint32 { v := le32(b, off); return &v }
func strPtr(b []byte) *string         { s := decodeUTF8(b); return &s }
func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// lenPrefixed reads `uint16 LE length + bytes` at off, clamped to the buffer.
func lenPrefixed(buf []byte, off int) (data []byte, end int) {
	n := le16(buf, off)
	end = min(off+2+n, len(buf))
	return buf[off+2 : end], end
}

// ParseZRTPPacket decodes any UDP ZRTPPacket received from the Zalo relay or
// a peer (zrtc::ZRTPPacket::_parsePacketInternal @ 0x1001589e8). It never
// fails: anything unrecognised comes back as Family "raw". Returned slices
// alias buf.
func ParseZRTPPacket(buf []byte) ParsedZRTPPacket {
	if len(buf) < 5 {
		return ParsedZRTPPacket{Family: ZRTPPacketFamilyRaw, Raw: nonNil(buf)}
	}
	firstByte := buf[0]

	// 1. Control / handshake packets (0x01 = request, 0x02 = response).
	if (firstByte == 1 || firstByte == 2) && len(buf) >= 21 {
		isResponse := firstByte == 2
		cmd := ZRTPControlCommand(binary.LittleEndian.Uint16(buf[18:]))
		flags := buf[20]
		packet := &ZRTPControlPacket{
			IsResponse:   isResponse,
			PacketType:   firstByte,
			SubType:      buf[1],
			SeqNum:       le32(buf, 2),
			HeaderCallID: le32(buf, 6),
			FromUID:      le32(buf, 10),
			ToUID:        le32(buf, 14),
			Cmd:          cmd,
			Flags:        flags,
			RawBody:      buf[21:],
		}
		n := len(buf)
		switch cmd {
		case ZRTPControlCommandInitCallCaller, ZRTPControlCommandInitCallCallee:
			sessOff := -1
			switch {
			case !isResponse && flags == 6 && n >= 30:
				packet.CallID = le32p(buf, 21)
				sessOff = 28
			case !isResponse && flags != 6 && n >= 31:
				packet.CallID = le32p(buf, 21)
				packet.SubFlags = le32p(buf, 25)
				sessOff = 29
			case isResponse && n >= 25:
				packet.ErrorCode = le32s(buf, 21)
				if n >= 33 {
					packet.CallID = le32p(buf, 25)
					packet.RoutingToken = le32p(buf, 29)
				}
				if n >= 35 {
					sess, _ := lenPrefixed(buf, 33)
					packet.SessID = strPtr(sess)
				}
			}
			if sessOff >= 0 {
				sess, sessEnd := lenPrefixed(buf, sessOff)
				packet.SessID = strPtr(sess)
				if n >= sessEnd+2 {
					if rawExtra, _ := lenPrefixed(buf, sessEnd); le16(buf, sessEnd) > 0 {
						packet.ExtraData = rawExtra
						packet.ZrtcConfig = strPtr(rawExtra)
					}
				}
			}
		case ZRTPControlCommandInitZaviPing:
			if !isResponse && n >= 31 {
				packet.CallID = le32p(buf, 21)
				packet.SubFlags = le32p(buf, 25)
				sess, sessEnd := lenPrefixed(buf, 29)
				packet.SessID = strPtr(sess)
				if n >= sessEnd+2 {
					if extra, _ := lenPrefixed(buf, sessEnd); le16(buf, sessEnd) > 0 {
						packet.ExtraData = extra
					}
				}
			} else if isResponse && n >= 25 {
				packet.ErrorCode = le32s(buf, 21)
				if n >= 27 {
					sess, _ := lenPrefixed(buf, 25)
					packet.SessID = strPtr(sess)
				}
			}
		case ZRTPControlCommandZaviRoomUpdated:
			if n >= 25 {
				packet.ErrorCode = le32s(buf, 21)
				count := (n - 25) >> 2
				uids := []uint32{}
				for i := 0; i < count; i++ {
					if uid := le32(buf, 25+i*4); uid != 0 {
						uids = append(uids, uid)
					}
				}
				packet.RoomPartnerUIDs = uids
			}
		case ZRTPControlCommandAudioCodec:
			if n >= 22 {
				v := buf[21]
				packet.AudioCodecType = &v
			}
		case ZRTPControlCommandRelayPing:
			if !isResponse && n >= 23 {
				sess, _ := lenPrefixed(buf, 21)
				packet.SessID = strPtr(sess)
			} else if isResponse && n >= 25 {
				packet.ErrorCode = le32s(buf, 21)
				if n >= 27 {
					sess, _ := lenPrefixed(buf, 25)
					packet.SessID = strPtr(sess)
				}
			}
		case ZRTPControlCommandPing:
			if !isResponse && n >= 23 {
				str, _ := lenPrefixed(buf, 21)
				packet.PingString = strPtr(str)
			} else if isResponse && n >= 25 {
				ec := int64(le32(buf, 21)) // unsigned here, as in JS
				packet.ErrorCode = &ec
				if n >= 27 {
					str, _ := lenPrefixed(buf, 25)
					packet.PingString = strPtr(str)
				}
			}
		case ZRTPControlCommandRequestForward:
			sub := ZRTPForwardSubCommand(flags)
			useUint16Length := sub == ZRTPForwardSubCommandVideoQualityBitrateConfig ||
				sub == ZRTPForwardSubCommandVideoQualityRequest
			switch {
			case !isResponse && useUint16Length && n >= 23:
				fp, _ := lenPrefixed(buf, 21)
				packet.ForwardPayload = fp
				if sub == ZRTPForwardSubCommandVideoQualityBitrateConfig && len(fp) >= 1 {
					count := int(fp[0])
					entries := []ZRTPVideoQualityConfigEntry{}
					for i := 0; i < count && 1+(i+1)*9 <= len(fp); i++ {
						off := 1 + i*9
						entries = append(entries, ZRTPVideoQualityConfigEntry{
							QualityID: fp[off],
							Bitrate:   le32(fp, off+1),
							Width:     binary.LittleEndian.Uint16(fp[off+5:]),
							Height:    binary.LittleEndian.Uint16(fp[off+7:]),
						})
					}
					packet.VideoQualityConfigs = entries
				} else if sub == ZRTPForwardSubCommandVideoQualityRequest && len(fp) >= 1 {
					count := int(fp[0])
					reqs := []ZRTPVideoQualityRequest{}
					for i := 0; i < count && 1+(i+1)*5 <= len(fp); i++ {
						off := 1 + i*5
						reqs = append(reqs, ZRTPVideoQualityRequest{
							PartnerUID: le32(fp, off),
							QualityID:  fp[off+4],
						})
					}
					packet.VideoQualityRequests = reqs
				}
			case !isResponse && n >= 25:
				payloadLen := int(le32(buf, 21))
				payloadEnd := n
				if payloadLen < n-25 {
					payloadEnd = 25 + payloadLen
				}
				packet.ForwardPayload = buf[25:payloadEnd]
			case !isResponse:
				packet.ForwardPayload = buf[21:]
			case isResponse && n >= 25:
				packet.ErrorCode = le32s(buf, 21)
			}
		case ZRTPControlCommandEndCall:
			if !isResponse && n >= 25 {
				// The same uint32 is the call ID of a RequestEndCall and the
				// token of an Echo request.
				packet.CallID = le32p(buf, 21)
				packet.EchoToken = le32p(buf, 21)
			} else if isResponse && n >= 25 {
				packet.ErrorCode = le32s(buf, 21)
				if n >= 29 {
					packet.EchoToken = le32p(buf, 25)
				}
			}
		}
		return ParsedZRTPPacket{Family: ZRTPPacketFamilyControl, Control: packet}
	}

	mediaType := ZRTPLegacyMediaType(firstByte)

	// 2a. Relay media received from the Zalo server (1-byte header: type in
	// {4, 7, 14}) (_parsePacketInternal @ 0x100158a1c, mask 0x4090). Type 7
	// (FEC) is ambiguous with the 5-byte form: it is the 1-byte form when byte
	// 1 looks like an RTP version byte and bytes 5.. do not.
	if (mediaType == ZRTPLegacyMediaTypeIncomingAudioRtp ||
		mediaType == ZRTPLegacyMediaTypeIncomingVideoRtp ||
		(mediaType == ZRTPLegacyMediaTypeAudioFec &&
			buf[1]&0xc0 == 0x80 &&
			(len(buf) < 17 || buf[5]&0xc0 != 0x80 || le32(buf, 1) > 0x00ffffff))) &&
		len(buf) >= 13 {
		return ParsedZRTPPacket{Family: ZRTPPacketFamilyLegacyMedia, LegacyMedia: &ZRTPLegacyMediaPacket{
			MediaType:  mediaType,
			IsVideo:    mediaType == ZRTPLegacyMediaTypeIncomingVideoRtp,
			IsRtcp:     false,
			IsFec:      mediaType == ZRTPLegacyMediaTypeAudioFec,
			RoutingID:  0,
			RtpPayload: buf[1:],
		}}
	}

	// 2b. Relay media with the 5-byte header (type in {3, 5, 7, 13, 15} +
	// routingToken uint32 LE).
	switch mediaType {
	case ZRTPLegacyMediaTypeAudioRtp, ZRTPLegacyMediaTypeAudioRtcp, ZRTPLegacyMediaTypeAudioFec,
		ZRTPLegacyMediaTypeVideoRtp, ZRTPLegacyMediaTypeVideoRtcp:
		return ParsedZRTPPacket{Family: ZRTPPacketFamilyLegacyMedia, LegacyMedia: &ZRTPLegacyMediaPacket{
			MediaType:  mediaType,
			IsVideo:    mediaType == ZRTPLegacyMediaTypeVideoRtp || mediaType == ZRTPLegacyMediaTypeVideoRtcp,
			IsRtcp:     mediaType == ZRTPLegacyMediaTypeAudioRtcp || mediaType == ZRTPLegacyMediaTypeVideoRtcp,
			IsFec:      mediaType == ZRTPLegacyMediaTypeAudioFec,
			RoutingID:  le32(buf, 1),
			RtpPayload: buf[5:],
		}}
	}

	// 3. ZRTC multiplexed media / P2P (0x7f, >= 9 bytes).
	if firstByte == 0x7f && len(buf) >= 9 {
		version := buf[1]
		role := ZRTCRoleCaller
		if buf[2] == 1 {
			role = ZRTCRoleCallee
		}
		routingToken := le32(buf, 3)
		subCmd := ZRTCMediaSubCommand(binary.LittleEndian.Uint16(buf[7:]))
		switch subCmd {
		case ZRTCMediaSubCommandAudioRtp, ZRTCMediaSubCommandAudioRtcp, ZRTCMediaSubCommandVideoRtp,
			ZRTCMediaSubCommandVideoRtcp, ZRTCMediaSubCommandAudioFec:
			return ParsedZRTPPacket{Family: ZRTPPacketFamilyZrtcMedia, ZrtcMedia: &ZRTCMultiplexedMediaPacket{
				Version:      version,
				Role:         role,
				RoutingToken: routingToken,
				SubCmd:       subCmd,
				IsVideo:      subCmd == ZRTCMediaSubCommandVideoRtp || subCmd == ZRTCMediaSubCommandVideoRtcp,
				IsRtcp:       subCmd == ZRTCMediaSubCommandAudioRtcp || subCmd == ZRTCMediaSubCommandVideoRtcp,
				IsFec:        subCmd == ZRTCMediaSubCommandAudioFec,
				RtpPayload:   buf[9:],
			}}
		}
		if len(buf) >= 17 {
			return ParsedZRTPPacket{Family: ZRTPPacketFamilyZrtcP2P, ZrtcP2P: &ZRTCP2PPacket{
				Version:      version,
				Role:         role,
				RoutingToken: routingToken,
				SubCmd:       uint16(subCmd),
				SeqNum:       le32(buf, 9),
				CallID:       le32(buf, 13),
				Payload:      buf[17:],
			}}
		}
	}
	return ParsedZRTPPacket{Family: ZRTPPacketFamilyRaw, Raw: buf}
}
