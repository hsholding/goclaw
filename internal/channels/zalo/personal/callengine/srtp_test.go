package callengine

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
)

func TestDeriveSrtpSessionKeyGolden(t *testing.T) {
	g := loadGolden(t, "srtp_golden.json")
	for i, c := range gArr(t, g, "derive") {
		got, err := DeriveSrtpSessionKey(mustHex(t, gStr(c, "masterKey")), mustHex(t, gStr(c, "masterSalt")), uint8(gU32(c, "label")), gInt(c, "length"))
		if err != nil {
			t.Fatalf("derive[%d]: %v", i, err)
		}
		if want := gStr(c, "out"); hex.EncodeToString(got) != want {
			t.Errorf("derive[%d] label %d: got %x, want %s", i, gU32(c, "label"), got, want)
		}
	}
	if _, err := DeriveSrtpSessionKey(make([]byte, 15), make([]byte, 14), 0, 16); err == nil || !strings.HasPrefix(err.Error(), "zalo call:") {
		t.Errorf("15-byte master key: err = %v", err)
	}
}

func rtpBuildOptsFromGolden(t *testing.T, o *JSONObject) BuildRtpPacketOptions {
	t.Helper()
	opts := BuildRtpPacketOptions{
		PayloadType:    gU8Ptr(o, "payloadType"),
		SequenceNumber: uint16(gU32(o, "sequenceNumber")),
		Timestamp:      gU32(o, "timestamp"),
		SSRC:           gU32(o, "ssrc"),
		Marker:         gBool(o, "marker"),
	}
	if gHas(o, "csrcList") {
		for _, c := range gArr(t, o, "csrcList") {
			opts.CsrcList = append(opts.CsrcList, jsToUint32(jsToNumber(c)))
		}
	}
	opts.HeaderExtension, _ = gBytes(t, o, "headerExtension")
	opts.Payload, _ = gBytes(t, o, "payload")
	return opts
}

func TestBuildRtpPacketGolden(t *testing.T) {
	g := loadGolden(t, "srtp_golden.json")
	for i, c := range gArr(t, g, "rtpBuild") {
		got := BuildRtpPacket(rtpBuildOptsFromGolden(t, gObj(c, "opts")))
		if want := gStr(c, "hex"); hex.EncodeToString(got) != want {
			t.Errorf("rtpBuild[%d]: got %x, want %s", i, got, want)
		}
	}
}

func TestBuildGroupCallVideoRtpHeaderExtensionGolden(t *testing.T) {
	g := loadGolden(t, "srtp_golden.json")
	for i, c := range gArr(t, g, "headerExtension") {
		o := gObj(c, "opts")
		opts := GroupCallVideoRtpHeaderExtensionOptions{
			SequenceNumber: uint16(gU32(o, "sequenceNumber")),
			SpatialID:      gInt(o, "spatialId"),
			TemporalID:     gInt(o, "temporalId"),
			MaxSpatialID:   gIntPtr(o, "maxSpatialId"),
			MaxTemporalID:  gIntPtr(o, "maxTemporalId"),
			AbsSendTimeMs:  Ptr(jsToInt64(jsToNumber(jsGet(o, "absSendTimeMs")))),
		}
		if gHas(o, "transportSequenceNumber") {
			opts.TransportSequenceNumber = Ptr(uint16(gU32(o, "transportSequenceNumber")))
		}
		got := BuildGroupCallVideoRtpHeaderExtension(opts)
		if want := gStr(c, "hex"); hex.EncodeToString(got) != want {
			t.Errorf("headerExtension[%d] %s: got %x, want %s", i, Stringify(o), got, want)
		}
	}
	// Without AbsSendTimeMs the wall clock is used; the fixed parts stay put.
	ext := BuildGroupCallVideoRtpHeaderExtension(GroupCallVideoRtpHeaderExtensionOptions{SequenceNumber: 0x0102})
	if len(ext) != 24 || !bytes.Equal(ext[:5], []byte{0xbe, 0xde, 0x00, 0x05, 0x32}) || ext[8] != 0x51 || ext[11] != 0xc2 || ext[15] != 0xd6 || ext[23] != 0 {
		t.Errorf("header extension layout: %x", ext)
	}
}

func parsedRtpToJS(p *ParsedRtpPacket) *JSONObject {
	csrc := []any{}
	for _, c := range p.CsrcList {
		csrc = append(csrc, c)
	}
	o := NewJSONObject(
		"version", p.Version, "padding", p.Padding, "extension", p.Extension, "csrcCount", p.CsrcCount,
		"csrcList", csrc, "senderUid", p.SenderUID, "marker", p.Marker, "payloadType", p.PayloadType,
		"sequenceNumber", p.SequenceNumber, "timestamp", p.Timestamp, "ssrc", p.SSRC,
		"headerLength", p.HeaderLength, "header", jsBuf(p.Header), "payload", jsBuf(p.Payload),
	)
	if p.SfuExt != nil {
		o.Set("sfuExt", NewJSONObject(
			"spatialId", p.SfuExt.SpatialID, "temporalId", p.SfuExt.TemporalID,
			"maxSpatialId", p.SfuExt.MaxSpatialID, "maxTemporalId", p.SfuExt.MaxTemporalID,
			"seq", []any{p.SfuExt.Seq[0], p.SfuExt.Seq[1], p.SfuExt.Seq[2]},
		))
	}
	return o
}

func TestParseRtpPacketGolden(t *testing.T) {
	g := loadGolden(t, "srtp_golden.json")
	sawSfu := false
	for i, c := range gArr(t, g, "rtpParse") {
		parsed, err := ParseRtpPacket(mustHex(t, gStr(c, "hex")))
		if err != nil {
			t.Fatalf("rtpParse[%d]: %v", i, err)
		}
		sawSfu = sawSfu || parsed.SfuExt != nil
		assertSameJSON(t, "rtpParse "+gStr(c, "hex"), parsedRtpToJS(parsed), jsGet(c, "parsed"))
	}
	if !sawSfu {
		t.Error("no golden RTP packet with an SFU extension")
	}
	for i, c := range gArr(t, g, "rtpParseErrors") {
		_, err := ParseRtpPacket(mustHex(t, gStr(c, "hex")))
		want := "zalo call: " + gStr(c, "error")
		if err == nil || err.Error() != want {
			t.Errorf("rtpParseErrors[%d]: err = %v, want %q", i, err, want)
		}
	}
}

func srtpOptsFromGolden(o *JSONObject) ZaloSrtpSessionOptions {
	return ZaloSrtpSessionOptions{
		Suite:        SrtpCryptoSuite(gStr(o, "suite")),
		ZeroSeqMode:  gBool(o, "zeroSeqMode"),
		ZeroSsrcMode: gBool(o, "zeroSsrcMode"),
		TagLength:    gIntPtr(o, "tagLength"),
	}
}

// TestSrtpSessionGolden replays, for every suite / mode, the exact sequence of
// protect / unprotect calls the JS generator ran on a sender and a receiver
// session and compares every output byte for byte (including the rollover
// counter crossing the 16-bit sequence wrap twice and the SRTCP index).
func TestSrtpSessionGolden(t *testing.T) {
	g := loadGolden(t, "srtp_golden.json")
	suites := map[SrtpCryptoSuite]bool{}
	for _, sc := range gArr(t, g, "sessions") {
		name := gStr(sc, "name")
		t.Run(name, func(t *testing.T) {
			opts := srtpOptsFromGolden(gObj(sc, "options"))
			keyB64 := gStr(sc, "keyBase64")
			sender, err := NewZaloSrtpSessionFromBase64(keyB64, opts)
			if err != nil {
				t.Fatal(err)
			}
			rawKey, _ := base64.StdEncoding.DecodeString(keyB64)
			receiver, err := NewZaloSrtpSession(rawKey, opts)
			if err != nil {
				t.Fatal(err)
			}
			suites[sender.Suite] = true

			info := gObj(sc, "info")
			for field, got := range map[string][]byte{
				"masterKey": sender.MasterKey, "masterSalt": sender.MasterSalt,
				"rtpKey": sender.RtpKey, "rtpAuthKey": sender.RtpAuthKey, "rtpSalt": sender.RtpSalt,
				"rtcpKey": sender.RtcpKey, "rtcpAuthKey": sender.RtcpAuthKey, "rtcpSalt": sender.RtcpSalt,
			} {
				if want := gStr(gObj(info, field), "$hex"); hex.EncodeToString(got) != want {
					t.Errorf("%s = %x, want %s", field, got, want)
				}
			}
			if sender.MasterKeyBase64 != gStr(info, "masterKeyBase64") || string(sender.Suite) != gStr(info, "suite") ||
				sender.TagLength != gInt(info, "tagLength") || sender.ZeroSeqMode != gBool(info, "zeroSeqMode") ||
				sender.ZeroSsrcMode != gBool(info, "zeroSsrcMode") {
				t.Errorf("session info: %+v, want %s", sender, Stringify(info))
			}

			counts := map[string]int{}
			for i, op := range gArr(t, sc, "ops") {
				kind := gStr(op, "op")
				counts[kind]++
				in := mustHex(t, gStr(op, "in"))
				orig := append([]byte(nil), in...)
				var out []byte
				var err error
				roc := gU32Ptr(op, "roc")
				switch strings.TrimSuffix(kind, "Error") {
				case "protectRtp":
					if roc != nil {
						out, err = sender.ProtectRtpWithRoc(in, *roc)
					} else {
						out, err = sender.ProtectRtp(in)
					}
				case "unprotectRtp":
					if roc != nil {
						out, err = receiver.UnprotectRtpWithRoc(in, *roc)
					} else {
						out, err = receiver.UnprotectRtp(in)
					}
				case "protectRtcp":
					out, err = sender.ProtectRtcp(in)
				case "unprotectRtcp":
					out, err = receiver.UnprotectRtcp(in)
				default:
					t.Fatalf("unknown op %q", kind)
				}
				if !bytes.Equal(in, orig) {
					t.Fatalf("op[%d] %s modified its input", i, kind)
				}
				if strings.HasSuffix(kind, "Error") {
					// error == null in the golden file: JS accepted the packet
					// (no auth tag in this mode).
					if wantMsg, isErr := jsGet(op, "error").(string); isErr {
						if err == nil || err.Error() != "zalo call: "+wantMsg {
							t.Errorf("op[%d] %s: err = %v, want %q", i, kind, err, wantMsg)
						}
					} else if err != nil {
						t.Errorf("op[%d] %s: unexpected error %v", i, kind, err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("op[%d] %s: %v", i, kind, err)
				}
				if want := gStr(op, "out"); hex.EncodeToString(out) != want {
					t.Errorf("op[%d] %s\n  in %x\n got %x\nwant %s", i, kind, in, out, want)
				}
			}
			for _, kind := range []string{"protectRtp", "unprotectRtp", "protectRtcp", "unprotectRtcp"} {
				if counts[kind] == 0 {
					t.Errorf("no %s op in the golden sequence", kind)
				}
			}
		})
	}
	for _, s := range []SrtpCryptoSuite{SrtpSuiteAesCm128HmacSha1_80, SrtpSuiteAesCm128HmacSha1_32, SrtpSuiteAesCm128NullAuth} {
		if !suites[s] {
			t.Errorf("suite %s not covered by the golden sessions", s)
		}
	}
}

func TestSrtpConstructorErrorsGolden(t *testing.T) {
	g := loadGolden(t, "srtp_golden.json")
	for i, c := range gArr(t, g, "constructorErrors") {
		var err error
		if gHas(c, "keyHex") {
			_, err = NewZaloSrtpSession(mustHex(t, gStr(c, "keyHex")), ZaloSrtpSessionOptions{})
		} else {
			_, err = NewZaloSrtpSessionFromBase64(gStr(c, "keyBase64"), ZaloSrtpSessionOptions{})
		}
		want := "zalo call: " + gStr(c, "error")
		if err == nil || err.Error() != want {
			t.Errorf("constructorErrors[%d]: err = %v, want %q", i, err, want)
		}
	}
	if _, err := NewZaloSrtpSessionFromBase64("!!!not base64!!!", ZaloSrtpSessionOptions{}); err == nil {
		t.Error("invalid base64 accepted")
	}
}

func TestGenerateSrtpMasterKeyBase64(t *testing.T) {
	a, b := GenerateSrtpMasterKeyBase64(), GenerateSrtpMasterKeyBase64()
	if len(a) != 40 || a == b {
		t.Fatalf("keys %q %q", a, b)
	}
	raw, err := base64.StdEncoding.DecodeString(a)
	if err != nil || len(raw) != 30 {
		t.Fatalf("decoded %d bytes, err %v", len(raw), err)
	}
	s, err := NewZaloSrtpSessionFromBase64(a, ZaloSrtpSessionOptions{})
	if err != nil || s.MasterKeyBase64 != a {
		t.Fatalf("session from generated key: %v", err)
	}
}

// The master key copy is independent of the caller's slice.
func TestSrtpSessionCopiesKey(t *testing.T) {
	raw := bytes.Repeat([]byte{7}, 30)
	s, err := NewZaloSrtpSession(raw, ZaloSrtpSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	raw[0] = 99
	if s.MasterKey[0] != 7 {
		t.Error("session aliases the caller's key slice")
	}
}

// A receiver that sees packets across the sequence wrap advances its rollover
// counter, and a replay from before the wrap no longer authenticates.
func TestSrtpRolloverState(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 30)
	sender, _ := NewZaloSrtpSession(key, ZaloSrtpSessionOptions{})
	receiver, _ := NewZaloSrtpSession(key, ZaloSrtpSessionOptions{})
	pkt := func(seq uint16) []byte {
		return BuildRtpPacket(BuildRtpPacketOptions{SequenceNumber: seq, Timestamp: 1, SSRC: 5, Payload: []byte("payload")})
	}
	var before []byte
	for _, seq := range []uint16{65534, 65535, 0, 1} {
		plain := pkt(seq)
		enc, err := sender.ProtectRtp(plain)
		if err != nil {
			t.Fatal(err)
		}
		if seq == 65535 {
			before = enc
		}
		dec, err := receiver.UnprotectRtp(enc)
		if err != nil {
			t.Fatalf("seq %d: %v", seq, err)
		}
		if !bytes.Equal(dec, plain) {
			t.Fatalf("seq %d: round trip mismatch", seq)
		}
	}
	if sender.sendRoc != 1 || receiver.recvRoc != 1 {
		t.Fatalf("roc after wrap: send %d recv %d, want 1 1", sender.sendRoc, receiver.recvRoc)
	}
	// seq 65535 was protected with ROC 0; the receiver now guesses ROC 1 for
	// it only if it looks like a wrap, which it does not (65535 > 1).
	if _, err := receiver.UnprotectRtp(before); err == nil {
		t.Error("packet from the previous rollover period accepted with the new ROC")
	}
	if dec, err := receiver.UnprotectRtpWithRoc(before, 0); err != nil || !bytes.Equal(dec, pkt(65535)) {
		t.Errorf("explicit ROC 0: %v", err)
	}
}

// Zero-seq (NULL_AUTH) mode: the ciphertext does not depend on the sequence
// number, so an SFU can renumber packets without breaking decryption.
func TestSrtpZeroSeqSurvivesRenumbering(t *testing.T) {
	key := bytes.Repeat([]byte{2}, 30)
	sender, _ := NewZaloSrtpSession(key, ZaloSrtpSessionOptions{Suite: SrtpSuiteAesCm128NullAuth})
	receiver, _ := NewZaloSrtpSession(key, ZaloSrtpSessionOptions{ZeroSeqMode: true})
	plain := BuildRtpPacket(BuildRtpPacketOptions{SequenceNumber: 100, Timestamp: 9, SSRC: 77, Payload: []byte("group video")})
	enc, err := sender.ProtectRtp(plain)
	if err != nil {
		t.Fatal(err)
	}
	if len(enc) != len(plain) {
		t.Fatalf("NULL_AUTH added %d bytes", len(enc)-len(plain))
	}
	enc[2], enc[3] = 0x12, 0x34 // the SFU rewrites the sequence number
	dec, err := receiver.UnprotectRtp(enc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dec[12:], []byte("group video")) || dec[2] != 0x12 || dec[3] != 0x34 {
		t.Errorf("decrypted %x", dec)
	}
}

func TestSrtpConcurrentUse(t *testing.T) {
	key := bytes.Repeat([]byte{3}, 30)
	s, _ := NewZaloSrtpSession(key, ZaloSrtpSessionOptions{})
	rtcp := append([]byte{0x80, 200, 0, 1, 0, 0, 0, 5}, bytes.Repeat([]byte{9}, 16)...)
	var wg sync.WaitGroup
	seen := sync.Map{}
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				pkt := BuildRtpPacket(BuildRtpPacketOptions{SequenceNumber: uint16(i), SSRC: uint32(w), Payload: []byte("x")})
				if _, err := s.ProtectRtp(pkt); err != nil {
					t.Error(err)
					return
				}
				out, err := s.ProtectRtcp(rtcp)
				if err != nil {
					t.Error(err)
					return
				}
				// Every SRTCP packet gets its own index.
				idx := string(out[len(out)-14 : len(out)-10])
				if _, dup := seen.LoadOrStore(idx, true); dup {
					t.Errorf("SRTCP index %x used twice", idx)
					return
				}
			}
		}(w)
	}
	wg.Wait()
}
