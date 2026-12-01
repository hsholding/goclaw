package callengine

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestCodecConstantsGolden(t *testing.T) {
	g := loadGolden(t, "codec_golden.json")
	consts := gObj(g, "constants")
	if got, want := DefaultZaloAudioCodec, gStr(consts, "DEFAULT_ZALO_AUDIO_CODEC"); got != want {
		t.Errorf("DefaultZaloAudioCodec = %q, want %q", got, want)
	}
	if got, want := DefaultZaloVideoCodec, gStr(consts, "DEFAULT_ZALO_VIDEO_CODEC"); got != want {
		t.Errorf("DefaultZaloVideoCodec = %q, want %q", got, want)
	}

	enums := map[string]map[string]int{
		"ZRTPControlCommand": {
			"AudioCodec": int(ZRTPControlCommandAudioCodec), "RelayPing": int(ZRTPControlCommandRelayPing),
			"EndCall": int(ZRTPControlCommandEndCall), "Ping": int(ZRTPControlCommandPing),
			"InitCallCaller": int(ZRTPControlCommandInitCallCaller), "InitCallCallee": int(ZRTPControlCommandInitCallCallee),
			"RequestForward": int(ZRTPControlCommandRequestForward), "GroupCallMessage": int(ZRTPControlCommandGroupCallMessage),
			"ZaviRoomUpdated": int(ZRTPControlCommandZaviRoomUpdated), "InitZaviPing": int(ZRTPControlCommandInitZaviPing),
		},
		"ZRTPForwardSubCommand": {
			"OnMic": int(ZRTPForwardSubCommandOnMic), "OffMic": int(ZRTPForwardSubCommandOffMic),
			"OnCamera": int(ZRTPForwardSubCommandOnCamera), "OffCamera": int(ZRTPForwardSubCommandOffCamera),
			"OffCameraCallKit": int(ZRTPForwardSubCommandOffCameraCallKit), "ShareScreen": int(ZRTPForwardSubCommandShareScreen),
			"VideoControl": int(ZRTPForwardSubCommandVideoControl), "Ping": int(ZRTPForwardSubCommandPing),
			"VideoQualityBitrateConfig": int(ZRTPForwardSubCommandVideoQualityBitrateConfig),
			"VideoQualityRequest":       int(ZRTPForwardSubCommandVideoQualityRequest),
			"Pong":                      int(ZRTPForwardSubCommandPong), "PartnerSuspendVideo": int(ZRTPForwardSubCommandPartnerSuspendVideo),
		},
		"ZRTPLegacyMediaType": {
			"AudioRtp": int(ZRTPLegacyMediaTypeAudioRtp), "IncomingAudioRtp": int(ZRTPLegacyMediaTypeIncomingAudioRtp),
			"AudioRtcp": int(ZRTPLegacyMediaTypeAudioRtcp), "AudioFec": int(ZRTPLegacyMediaTypeAudioFec),
			"VideoRtp": int(ZRTPLegacyMediaTypeVideoRtp), "IncomingVideoRtp": int(ZRTPLegacyMediaTypeIncomingVideoRtp),
			"VideoRtcp": int(ZRTPLegacyMediaTypeVideoRtcp),
		},
		"ZRTCMediaSubCommand": {
			"P2PPingRequest": int(ZRTCMediaSubCommandP2PPingRequest), "P2PPingResponse": int(ZRTCMediaSubCommandP2PPingResponse),
			"P2PInitCaller": int(ZRTCMediaSubCommandP2PInitCaller), "P2PInitCallee": int(ZRTCMediaSubCommandP2PInitCallee),
			"AudioRtp": int(ZRTCMediaSubCommandAudioRtp), "AudioRtcp": int(ZRTCMediaSubCommandAudioRtcp),
			"VideoRtp": int(ZRTCMediaSubCommandVideoRtp), "VideoRtcp": int(ZRTCMediaSubCommandVideoRtcp),
			"AudioFec": int(ZRTCMediaSubCommandAudioFec),
		},
		"ZRTCRole": {"Caller": int(ZRTCRoleCaller), "Callee": int(ZRTCRoleCallee)},
	}
	for name, members := range enums {
		want := gObj(gObj(g, "enums"), name)
		if want.Len() != len(members) {
			t.Errorf("enum %s: %d members in Go, %d in JS (%v)", name, len(members), want.Len(), want.Keys())
		}
		for member, value := range members {
			if !want.Has(member) || gInt(want, member) != value {
				t.Errorf("enum %s.%s = %d, JS has %s", name, member, value, Stringify(jsGet(want, member)))
			}
		}
	}
}

// buildFromGolden runs the Go builder named fn with the JS options o.
func buildFromGolden(t *testing.T, fn string, o *JSONObject) []byte {
	t.Helper()
	switch fn {
	case "buildInitCallRequest":
		opts := ZRTPInitCallRequestOptions{
			IsCaller:      gBoolPtr(o, "isCaller"),
			SeqNum:        gU32(o, "seqNum"),
			HeaderCallID:  gU32Ptr(o, "headerCallId"),
			CallID:        gU32(o, "callId"),
			FromUID:       gU32(o, "fromUid"),
			ToUID:         gU32(o, "toUid"),
			Flags:         gU8Ptr(o, "flags"),
			SubFlags:      gU32Ptr(o, "subFlags"),
			SessID:        gStr(o, "sessId"),
			ZrtcConfig:    gStr(o, "zrtcConfig"),
			DebugLoopback: uint8(gU32(o, "debugLoopback")),
		}
		if b, ok := gBytes(t, o, "extraData"); ok {
			opts.ExtraData = b
		}
		return BuildInitCallRequest(opts)
	case "buildInitZaviPingRequest":
		opts := ZRTPInitZaviPingOptions{
			SeqNum:        gU32(o, "seqNum"),
			HeaderCallID:  gU32(o, "headerCallId"),
			CallID:        gU32(o, "callId"),
			FromUID:       gU32(o, "fromUid"),
			RoutingToken:  gU32(o, "routingToken"),
			SessID:        gStr(o, "sessId"),
			SubCmd:        gU8Ptr(o, "subCmd"),
			SubFlags:      gU32(o, "subFlags"),
			IsVideo:       gBool(o, "isVideo"),
			DebugLoopback: uint8(gU32(o, "debugLoopback")),
		}
		if b, ok := gBytes(t, o, "extraData"); ok {
			opts.ExtraData = b
		}
		return BuildInitZaviPingRequest(opts)
	case "buildInitCallResponse":
		return BuildInitCallResponse(ZRTPInitCallResponseOptions{
			IsCaller:     gBoolPtr(o, "isCaller"),
			SeqNum:       gU32(o, "seqNum"),
			HeaderCallID: gU32(o, "headerCallId"),
			CallID:       gU32(o, "callId"),
			FromUID:      gU32(o, "fromUid"),
			ToUID:        gU32(o, "toUid"),
			Flags:        gU8Ptr(o, "flags"),
			ErrorCode:    int32(gInt(o, "errorCode")),
			RoutingToken: gU32(o, "routingToken"),
			SessID:       gStr(o, "sessId"),
		})
	case "buildPingRequest", "buildPingResponse":
		opts := ZRTPPingRequestOptions{
			SeqNum:        gU32(o, "seqNum"),
			CallID:        gU32(o, "callId"),
			FromUID:       gU32(o, "fromUid"),
			ToUID:         gU32(o, "toUid"),
			ElapsedMs:     jsToString(jsGet(o, "elapsedMs")),
			MinByteLength: gIntPtr(o, "minByteLength"),
			ErrorCode:     gU32(o, "errorCode"),
		}
		if fn == "buildPingResponse" {
			return BuildPingResponse(opts)
		}
		return BuildPingRequest(opts)
	case "buildRelayPingRequest":
		return BuildRelayPingRequest(ZRTPRelayPingRequestOptions{
			SeqNum: gU32(o, "seqNum"), CallID: gU32(o, "callId"), FromUID: gU32(o, "fromUid"),
			RoutingToken: gU32(o, "routingToken"), SessID: gStr(o, "sessId"),
		})
	case "buildRequestForwardPacket":
		opts := ZRTPRequestForwardOptions{
			SeqNum: gU32(o, "seqNum"), SeqID: gU32(o, "seqId"), FromUID: gU32(o, "fromUid"),
			RoutingToken: gU32(o, "routingToken"), SubCmd: ZRTPForwardSubCommand(gU32(o, "subCmd")),
		}
		if b, ok := gBytes(t, o, "payload"); ok {
			opts.Payload = b
		}
		return BuildRequestForwardPacket(opts)
	case "buildGroupVideoQualityBitrateConfigPacket":
		opts := ZRTPGroupVideoQualityBitrateConfigOptions{
			SeqNum: gU32(o, "seqNum"), SeqID: gU32(o, "seqId"), FromUID: gU32(o, "fromUid"), RoutingToken: gU32(o, "routingToken"),
		}
		if gHas(o, "entries") {
			for _, e := range gArr(t, o, "entries") {
				opts.Entries = append(opts.Entries, ZRTPVideoQualityConfigEntry{
					QualityID: uint8(gU32(e, "qualityId")), Bitrate: gU32(e, "bitrate"),
					Width: uint16(gU32(e, "width")), Height: uint16(gU32(e, "height")),
				})
			}
		}
		return BuildGroupVideoQualityBitrateConfigPacket(opts)
	case "buildGroupVideoQualityRequestPacket":
		opts := ZRTPGroupVideoQualityRequestOptions{
			SeqNum: gU32(o, "seqNum"), SeqID: gU32(o, "seqId"), FromUID: gU32(o, "fromUid"), RoutingToken: gU32(o, "routingToken"),
		}
		for _, p := range gArr(t, o, "partners") {
			opts.Partners = append(opts.Partners, ZRTPVideoQualityRequestEntry{
				PartnerUID: gU32(p, "partnerUid"), QualityID: gU8Ptr(p, "qualityId"),
			})
		}
		return BuildGroupVideoQualityRequestPacket(opts)
	case "buildAudioCodecMutePacket":
		return BuildAudioCodecMutePacket(ZRTPAudioCodecMuteOptions{
			SeqNum: gU32(o, "seqNum"), CallID: gU32(o, "callId"), FromUID: gU32(o, "fromUid"),
			RoutingToken: gU32(o, "routingToken"), Muted: gBool(o, "muted"), CodecType: gU8Ptr(o, "codecType"),
		})
	case "buildEchoRequest":
		return BuildEchoRequest(ZRTPEchoRequestOptions{
			SeqNum: gU32(o, "seqNum"), CallID: gU32(o, "callId"), FromUID: gU32(o, "fromUid"),
			ToUID: gU32(o, "toUid"), Token: gU32(o, "token"),
		})
	case "buildEndCallRequest":
		return BuildEndCallRequest(ZRTPEndCallRequestOptions{
			SeqNum: gU32(o, "seqNum"), CallID: gU32(o, "callId"), FromUID: gU32(o, "fromUid"),
			ToUID: gU32(o, "toUid"), RoutingToken: gU32Ptr(o, "routingToken"), Flags: uint8(gU32(o, "flags")),
		})
	}
	t.Fatalf("unknown builder %q", fn)
	return nil
}

func TestCodecBuildGolden(t *testing.T) {
	g := loadGolden(t, "codec_golden.json")
	seen := map[string]int{}
	for i, c := range gArr(t, g, "build") {
		fn := gStr(c, "fn")
		seen[fn]++
		got := hex.EncodeToString(buildFromGolden(t, fn, gObj(c, "opts")))
		if want := gStr(c, "hex"); got != want {
			t.Errorf("build[%d] %s(%s)\n got %s\nwant %s", i, fn, Stringify(jsGet(c, "opts")), got, want)
		}
	}
	for _, fn := range []string{
		"buildInitCallRequest", "buildInitZaviPingRequest", "buildInitCallResponse", "buildPingRequest", "buildPingResponse",
		"buildRelayPingRequest", "buildRequestForwardPacket", "buildGroupVideoQualityBitrateConfigPacket",
		"buildGroupVideoQualityRequestPacket", "buildAudioCodecMutePacket", "buildEchoRequest", "buildEndCallRequest",
	} {
		if seen[fn] == 0 {
			t.Errorf("no golden case for %s", fn)
		}
	}
}

func TestCodecWrapGolden(t *testing.T) {
	g := loadGolden(t, "codec_golden.json")
	for i, c := range gArr(t, g, "wrap") {
		args := gArr(t, c, "args")
		payload := gBytesOf(t, args[2])
		var got []byte
		switch gStr(c, "fn") {
		case "wrapLegacyMediaPacket":
			got = WrapLegacyMediaPacket(ZRTPLegacyMediaType(jsToUint32(jsToNumber(args[0]))), jsToUint32(jsToNumber(args[1])), payload)
		case "wrapZrtcMediaPacket":
			role := ZRTCRoleCaller // JS default
			if len(args) > 3 {
				role = ZRTCRole(jsToUint32(jsToNumber(args[3])))
			}
			got = WrapZrtcMediaPacket(ZRTCMediaSubCommand(jsToUint32(jsToNumber(args[0]))), jsToUint32(jsToNumber(args[1])), payload, role)
		default:
			t.Fatalf("unknown wrap fn %q", gStr(c, "fn"))
		}
		if want := gStr(c, "hex"); hex.EncodeToString(got) != want {
			t.Errorf("wrap[%d] %s: got %x, want %s", i, gStr(c, "fn"), got, want)
		}
	}
}

// parsedToJS renders a parsed packet in the shape of the JS result.
func parsedToJS(p ParsedZRTPPacket) *JSONObject {
	o := NewJSONObject("family", string(p.Family))
	switch p.Family {
	case ZRTPPacketFamilyRaw:
		o.Set("raw", jsBuf(p.Raw))
	case ZRTPPacketFamilyControl:
		c := p.Control
		o.Set("isResponse", c.IsResponse).Set("packetType", c.PacketType).Set("subType", c.SubType).
			Set("seqNum", c.SeqNum).Set("headerCallId", c.HeaderCallID).Set("fromUid", c.FromUID).
			Set("toUid", c.ToUID).Set("cmd", uint16(c.Cmd)).Set("flags", c.Flags).Set("rawBody", jsBuf(c.RawBody))
		if c.CallID != nil {
			o.Set("callId", *c.CallID)
		}
		if c.SubFlags != nil {
			o.Set("subFlags", *c.SubFlags)
		}
		if c.ErrorCode != nil {
			o.Set("errorCode", *c.ErrorCode)
		}
		if c.RoutingToken != nil {
			o.Set("routingToken", *c.RoutingToken)
		}
		if c.SessID != nil {
			o.Set("sessId", *c.SessID)
		}
		if c.ZrtcConfig != nil {
			o.Set("zrtcConfig", *c.ZrtcConfig)
		}
		if c.ExtraData != nil {
			o.Set("extraData", jsBuf(c.ExtraData))
		}
		if c.RoomPartnerUIDs != nil {
			uids := []any{}
			for _, u := range c.RoomPartnerUIDs {
				uids = append(uids, u)
			}
			o.Set("roomPartnerUids", uids)
		}
		if c.AudioCodecType != nil {
			o.Set("audioCodecType", *c.AudioCodecType)
		}
		if c.VideoQualityConfigs != nil {
			entries := []any{}
			for _, e := range c.VideoQualityConfigs {
				entries = append(entries, NewJSONObject("qualityId", e.QualityID, "bitrate", e.Bitrate, "width", e.Width, "height", e.Height))
			}
			o.Set("videoQualityConfigs", entries)
		}
		if c.VideoQualityRequests != nil {
			reqs := []any{}
			for _, r := range c.VideoQualityRequests {
				reqs = append(reqs, NewJSONObject("partnerUid", r.PartnerUID, "qualityId", r.QualityID))
			}
			o.Set("videoQualityRequests", reqs)
		}
		if c.PingString != nil {
			o.Set("pingString", *c.PingString)
		}
		if c.ForwardPayload != nil {
			o.Set("forwardPayload", jsBuf(c.ForwardPayload))
		}
		if c.EchoToken != nil {
			o.Set("echoToken", *c.EchoToken)
		}
	case ZRTPPacketFamilyLegacyMedia:
		m := p.LegacyMedia
		o.Set("mediaType", uint8(m.MediaType)).Set("isVideo", m.IsVideo).Set("isRtcp", m.IsRtcp).
			Set("isFec", m.IsFec).Set("routingId", m.RoutingID).Set("rtpPayload", jsBuf(m.RtpPayload))
	case ZRTPPacketFamilyZrtcMedia:
		m := p.ZrtcMedia
		o.Set("version", m.Version).Set("role", uint8(m.Role)).Set("routingToken", m.RoutingToken).
			Set("subCmd", uint16(m.SubCmd)).Set("isVideo", m.IsVideo).Set("isRtcp", m.IsRtcp).
			Set("isFec", m.IsFec).Set("rtpPayload", jsBuf(m.RtpPayload))
	case ZRTPPacketFamilyZrtcP2P:
		m := p.ZrtcP2P
		o.Set("version", m.Version).Set("role", uint8(m.Role)).Set("routingToken", m.RoutingToken).
			Set("subCmd", m.SubCmd).Set("seqNum", m.SeqNum).Set("callId", m.CallID).Set("payload", jsBuf(m.Payload))
	}
	return o
}

func TestParseZRTPPacketGolden(t *testing.T) {
	g := loadGolden(t, "codec_golden.json")
	cases := gArr(t, g, "parse")
	if len(cases) < 1000 {
		t.Fatalf("only %d parse cases", len(cases))
	}
	families := map[ZRTPPacketFamily]int{}
	failures := 0
	for i, c := range cases {
		in := mustHex(t, gStr(c, "hex"))
		orig := append([]byte(nil), in...)
		parsed := ParseZRTPPacket(in)
		families[parsed.Family]++
		if !bytes.Equal(in, orig) {
			t.Fatalf("parse[%d] modified its input", i)
		}
		got, want := canon(t, parsedToJS(parsed)), canon(t, jsGet(c, "parsed"))
		if got != want {
			failures++
			if failures <= 10 {
				t.Errorf("parse[%d] %s\n got %s\nwant %s", i, gStr(c, "hex"), got, want)
			}
		}
	}
	if failures > 10 {
		t.Errorf("%d parse mismatches in total", failures)
	}
	for _, f := range []ZRTPPacketFamily{ZRTPPacketFamilyControl, ZRTPPacketFamilyLegacyMedia, ZRTPPacketFamilyZrtcMedia, ZRTPPacketFamilyZrtcP2P, ZRTPPacketFamilyRaw} {
		if families[f] == 0 {
			t.Errorf("no golden parse case of family %s", f)
		}
	}
}

func TestParseZRTPPacketNil(t *testing.T) {
	p := ParseZRTPPacket(nil)
	if p.Family != ZRTPPacketFamilyRaw || p.Raw == nil || len(p.Raw) != 0 {
		t.Fatalf("nil input: %+v", p)
	}
}

func TestBuildZrtcExtendDataGolden(t *testing.T) {
	g := loadGolden(t, "codec_golden.json")
	for i, c := range gArr(t, g, "extendData") {
		o := gObj(c, "opts")
		got := BuildZrtcExtendData(ZrtcExtendDataOptions{
			RtpAddress:  gStr(o, "rtpAddress"),
			RtcpAddress: gStr(o, "rtcpAddress"),
			IsVideo:     gBool(o, "isVideo"),
			SrtpMode:    gIntPtr(o, "srtpMode"),
			SrtpKey:     gStr(o, "srtpKey"),
			Platform:    gIntPtr(o, "platform"),
			PacketMode:  gIntPtr(o, "packetMode"),
		}).String()
		if want := gStr(c, "json"); got != want {
			t.Errorf("extendData[%d]\n got %s\nwant %s", i, got, want)
		}
	}
}

func TestUidToUint32Golden(t *testing.T) {
	g := loadGolden(t, "codec_golden.json")
	for _, c := range gArr(t, g, "uid") {
		in := gStr(c, "in")
		if got, want := UidToUint32(in), gU32(c, "out"); got != want {
			t.Errorf("UidToUint32(%q) = %d, want %d", in, got, want)
		}
	}
}

// The control packets a session exchanges during the InitCall handshake
// survive a build -> parse round trip with the fields the session reads.
func TestInitCallHandshakeRoundTrip(t *testing.T) {
	req := BuildInitCallRequest(ZRTPInitCallRequestOptions{
		CallID: 4242, FromUID: 11, ToUID: 22, SessID: "22_4242_401", SeqNum: 1,
	})
	p := ParseZRTPPacket(req)
	if p.Family != ZRTPPacketFamilyControl || p.Control.Cmd != ZRTPControlCommandInitCallCaller || p.Control.IsResponse {
		t.Fatalf("request parsed as %+v", p)
	}
	if *p.Control.CallID != 4242 || *p.Control.SessID != "22_4242_401" || *p.Control.SubFlags != 22 {
		t.Fatalf("request fields: %+v", p.Control)
	}

	resp := BuildInitCallResponse(ZRTPInitCallResponseOptions{CallID: 4242, RoutingToken: 0xfeedf00d, SessID: "22_4242_401"})
	p = ParseZRTPPacket(resp)
	c := p.Control
	if !c.IsResponse || *c.ErrorCode != 0 || *c.RoutingToken != 0xfeedf00d || *c.CallID != 4242 || *c.SessID != "22_4242_401" {
		t.Fatalf("response fields: %+v", c)
	}

	// Media framed for the relay parses back to the same RTP bytes.
	rtp := BuildRtpPacket(BuildRtpPacketOptions{SequenceNumber: 1, Timestamp: 320, SSRC: 11, Payload: []byte{0xf8, 0xff, 0xfe}})
	legacy := ParseZRTPPacket(WrapLegacyMediaPacket(ZRTPLegacyMediaTypeAudioRtp, *c.RoutingToken, rtp))
	if legacy.Family != ZRTPPacketFamilyLegacyMedia || legacy.LegacyMedia.RoutingID != 0xfeedf00d || !bytes.Equal(legacy.LegacyMedia.RtpPayload, rtp) {
		t.Fatalf("legacy media: %+v", legacy.LegacyMedia)
	}
	mux := ParseZRTPPacket(WrapZrtcMediaPacket(ZRTCMediaSubCommandVideoRtcp, 9, rtp, ZRTCRoleCallee))
	if mux.Family != ZRTPPacketFamilyZrtcMedia || !mux.ZrtcMedia.IsVideo || !mux.ZrtcMedia.IsRtcp || mux.ZrtcMedia.Role != ZRTCRoleCallee || !bytes.Equal(mux.ZrtcMedia.RtpPayload, rtp) {
		t.Fatalf("zrtc media: %+v", mux.ZrtcMedia)
	}
}
