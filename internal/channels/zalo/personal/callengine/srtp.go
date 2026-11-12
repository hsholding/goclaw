package callengine

// Port of call-engine/ZaloSrtpSession.js (@softtynet/zca-js 2.3.12).
//
// JS name -> Go name
//
//	SrtpCryptoSuite (string union)          -> SrtpCryptoSuite + SrtpSuiteAesCm128HmacSha1_80 /
//	                                           SrtpSuiteAesCm128HmacSha1_32 / SrtpSuiteAesCm128NullAuth
//	ZaloSrtpSessionOptions                  -> ZaloSrtpSessionOptions
//	SfuSvcExtensionData                     -> SfuSvcExtensionData
//	ParsedRtpPacket                         -> ParsedRtpPacket
//	BuildRtpPacketOptions                   -> BuildRtpPacketOptions
//	buildGroupCallVideoRtpHeaderExtension   -> BuildGroupCallVideoRtpHeaderExtension
//	generateSrtpMasterKeyBase64             -> GenerateSrtpMasterKeyBase64
//	buildRtpPacket                          -> BuildRtpPacket
//	parseRtpPacket                          -> ParseRtpPacket
//	deriveSrtpSessionKey                    -> DeriveSrtpSessionKey
//	class ZaloSrtpSession                   -> ZaloSrtpSession
//	  new ZaloSrtpSession(base64, ...)      -> NewZaloSrtpSessionFromBase64
//	  new ZaloSrtpSession(Buffer, ...)      -> NewZaloSrtpSession
//	  protectRtp(pkt)                       -> (*ZaloSrtpSession).ProtectRtp
//	  protectRtp(pkt, explicitRoc)          -> (*ZaloSrtpSession).ProtectRtpWithRoc
//	  unprotectRtp(pkt)                     -> (*ZaloSrtpSession).UnprotectRtp
//	  unprotectRtp(pkt, explicitRoc)        -> (*ZaloSrtpSession).UnprotectRtpWithRoc
//	  protectRtcp / unprotectRtcp           -> (*ZaloSrtpSession).ProtectRtcp / UnprotectRtcp
//	(private) buildSrtpCtrIv / buildSrtcpCtrIv -> buildSrtpCtrIv / buildSrtcpCtrIv
//
// RTP header fields are big-endian (network order). Errors are returned
// instead of thrown.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// SrtpCryptoSuite names an SRTP protection profile.
type SrtpCryptoSuite string

const (
	SrtpSuiteAesCm128HmacSha1_80 SrtpCryptoSuite = "AES_CM_128_HMAC_SHA1_80"
	SrtpSuiteAesCm128HmacSha1_32 SrtpCryptoSuite = "AES_CM_128_HMAC_SHA1_32"
	SrtpSuiteAesCm128NullAuth    SrtpCryptoSuite = "AES_CM_128_NULL_AUTH"
)

// ZaloSrtpSessionOptions configure a ZaloSrtpSession.
type ZaloSrtpSessionOptions struct {
	// Suite defaults to AES_CM_128_NULL_AUTH when ZeroSeqMode is set and to
	// AES_CM_128_HMAC_SHA1_80 otherwise.
	Suite SrtpCryptoSuite
	// ZeroSeqMode is Zalo group call `srtpNoSeq` (zrtc::SrtpTransport::SetUpKey
	// @ 0x100299ef4, cricket::SrtpSession::ProtectRtp @ 0x100298eb8 and
	// UnprotectRtp @ 0x1002990a0):
	//   - cipher suite AES_CM_128_NULL_AUTH (tag length 0, no 10-byte HMAC tag)
	//   - seqNum = 0 and roc = 0 while computing the AES-128-CTR IV
	//     (IV = salt XOR (ssrc << 64)); the original sequence number stays in
	//     the RTP header, so the `zavi` SFU can rewrite seqNum when forwarding
	//     between members without breaking SRTP decryption.
	// It is implied by Suite == AES_CM_128_NULL_AUTH.
	ZeroSeqMode bool
	// ZeroSsrcMode also uses ssrc = 0 in the IV.
	ZeroSsrcMode bool
	// TagLength overrides the suite's auth tag length in bytes (nil = by suite:
	// 10, 4, or 0 for NULL_AUTH / ZeroSeqMode).
	TagLength *int
}

// SfuSvcExtensionData is the SVC layer info the `zavi` SFU puts in the RTP
// header extension of group video packets.
type SfuSvcExtensionData struct {
	SpatialID     int
	TemporalID    int
	MaxSpatialID  int
	MaxTemporalID int
	Seq           [3]uint16
}

// ParsedRtpPacket is a parsed RTP packet (RFC 3550). Header and Payload alias
// the input.
type ParsedRtpPacket struct {
	Version   uint8
	Padding   bool
	Extension bool
	CsrcCount int
	CsrcList  []uint32
	// SenderUID: in a group call (GroupCallPeer::verifyVideoPacket @
	// 0x100220d40) the `zavi` SFU puts the real sender's 32-bit voipUid in
	// csrc[0] (bytes 12..15) when csrcCount > 0 && csrc[0] != 0; otherwise it
	// is the ssrc (bytes 8..11).
	SenderUID      uint32
	Marker         bool
	PayloadType    uint8
	SequenceNumber uint16
	Timestamp      uint32
	SSRC           uint32
	HeaderLength   int
	Header         []byte // fixed header + CSRCs + extension
	Payload        []byte // without RTP padding
	SfuExt         *SfuSvcExtensionData
}

// BuildRtpPacketOptions are the inputs of BuildRtpPacket.
type BuildRtpPacketOptions struct {
	PayloadType    *uint8 // default 112 (Opus)
	SequenceNumber uint16
	Timestamp      uint32
	SSRC           uint32
	CsrcList       []uint32 // at most 15 are written
	Marker         bool
	// HeaderExtension is a complete RFC 5285 one-byte header extension block
	// (0xBEDE, 4-byte header + N*4 bytes of elements). When it has at least 4
	// bytes the X bit (0x10) of RTP byte 0 is set automatically.
	HeaderExtension []byte
	Payload         []byte
}

// GroupCallVideoRtpHeaderExtensionOptions are the inputs of
// BuildGroupCallVideoRtpHeaderExtension.
type GroupCallVideoRtpHeaderExtensionOptions struct {
	SequenceNumber          uint16
	TransportSequenceNumber *uint16 // default SequenceNumber
	SpatialID               int
	TemporalID              int
	MaxSpatialID            *int // default SpatialID
	MaxTemporalID           *int // default TemporalID
	// AbsSendTimeMs is the wall clock in Unix milliseconds (nil = now).
	AbsSendTimeMs *int64
}

// BuildGroupCallVideoRtpHeaderExtension builds the 24-byte RFC 5285 one-byte
// RTP header extension (0xBEDE, 5 words = 20 bytes of elements) required on
// every outgoing video RTP packet in a Zalo group call
// (zrtc::VideoRtpRtcp::_create @ 0x10028d8b4, RTPSender::BuildRTPHeaderExtension
// @ 0x1003f078c, RTPSender::BuildVideoGroupCallExtension @ 0x1003f0ef0,
// VCMReceiver::InsertPacketGC @ 0x100437e24):
//   - element 1 (id 3, L 2 -> 0x32): 3-byte kRtpExtensionAbsoluteSendTime
//   - element 2 (id 5, L 1 -> 0x51): 2-byte kRtpExtensionTransportSequenceNumber
//   - element 3 (id 12, L 2 -> 0xc2): 3-byte kRtpExtensionVideoGroupCall
//     (layerByte + uint16 BE seq)
//   - element 4 (id 13, L 6 -> 0xd6): 7-byte kRtpExtensionCaptureNtpTime
//     (24-bit ntpSec + 32-bit ntpFrac)
//   - 1 byte of RFC 5285 padding (0x00)
func BuildGroupCallVideoRtpHeaderExtension(options GroupCallVideoRtpHeaderExtensionOptions) []byte {
	ext := make([]byte, 24)
	// RFC 5285 one-byte header magic 0xBEDE + length = 5 words.
	binary.BigEndian.PutUint16(ext[0:], 0xbede)
	binary.BigEndian.PutUint16(ext[2:], 0x0005)
	nowMs := time.Now().UnixMilli()
	if options.AbsSendTimeMs != nil {
		nowMs = *options.AbsSendTimeMs
	}
	// Element 1: AbsoluteSendTime (6.18 fixed point seconds, 24 bits).
	absSendTime := uint32(int64(math.Floor(float64(nowMs)*262.144))) & 0xffffff
	ext[4] = 0x32
	ext[5] = byte(absSendTime >> 16)
	ext[6] = byte(absSendTime >> 8)
	ext[7] = byte(absSendTime)
	// Element 2: TransportSequenceNumber.
	seq16 := options.SequenceNumber
	transportSeq16 := seq16
	if options.TransportSequenceNumber != nil {
		transportSeq16 = *options.TransportSequenceNumber
	}
	ext[8] = 0x51
	binary.BigEndian.PutUint16(ext[9:], transportSeq16)
	// Element 3: VideoGroupCall (layer byte + seq).
	spatialID := options.SpatialID
	temporalID := options.TemporalID
	maxSpatialID := intOr(options.MaxSpatialID, spatialID)
	maxTemporalID := intOr(options.MaxTemporalID, temporalID)
	curLayer := byte(spatialID*3+temporalID) & 0x0f
	maxLayer := byte(maxSpatialID*3+maxTemporalID) & 0x0f
	ext[11] = 0xc2
	ext[12] = curLayer<<4 | maxLayer
	binary.BigEndian.PutUint16(ext[13:], seq16)
	// Element 4: CaptureNtpTime (NTP epoch = Unix + 2208988800 s).
	ntpSec := uint32(floorDiv(nowMs, 1000)+2208988800) & 0xffffff
	ntpFrac := uint32(int64(math.Floor(float64(nowMs%1000) / 1000 * 4294967296)))
	ext[15] = 0xd6
	ext[16] = byte(ntpSec >> 16)
	ext[17] = byte(ntpSec >> 8)
	ext[18] = byte(ntpSec)
	binary.BigEndian.PutUint32(ext[19:], ntpFrac)
	// 1 byte of RFC 5285 padding.
	ext[23] = 0x00
	return ext
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// GenerateSrtpMasterKeyBase64 returns a random master key (16 bytes) + master
// salt (14 bytes) = 30 bytes, as the 40-character Base64 string used by
// zrtc::SrtpTransport.
func GenerateSrtpMasterKeyBase64() string {
	raw := make([]byte, 30)
	_, _ = rand.Read(raw) // never fails (Go 1.24+: crashes the program instead)
	return base64.StdEncoding.EncodeToString(raw)
}

// BuildRtpPacket builds a WebRTC RTP packet: 12-byte header + optional CSRC
// list + optional RFC 5285 extension + payload.
func BuildRtpPacket(options BuildRtpPacketOptions) []byte {
	csrcCount := min(15, len(options.CsrcList))
	hasExtension := len(options.HeaderExtension) >= 4
	headerLen := 12 + csrcCount*4
	total := headerLen + len(options.Payload)
	if hasExtension {
		total += len(options.HeaderExtension)
	}
	out := make([]byte, headerLen, total)
	out[0] = 0x80 | byte(csrcCount)
	if hasExtension {
		out[0] |= 0x10
	}
	pt := uint8(112)
	if options.PayloadType != nil {
		pt = *options.PayloadType
	}
	out[1] = pt & 0x7f
	if options.Marker {
		out[1] |= 0x80
	}
	binary.BigEndian.PutUint16(out[2:], options.SequenceNumber)
	binary.BigEndian.PutUint32(out[4:], options.Timestamp)
	binary.BigEndian.PutUint32(out[8:], options.SSRC)
	for i := 0; i < csrcCount; i++ {
		binary.BigEndian.PutUint32(out[12+i*4:], options.CsrcList[i])
	}
	if hasExtension {
		out = append(out, options.HeaderExtension...)
	}
	return append(out, options.Payload...)
}

// ParseRtpPacket parses a WebRTC RTP packet (RFC 3550), including the RFC 5285
// one-byte header extension elements that carry the SFU layer info.
func ParseRtpPacket(packet []byte) (*ParsedRtpPacket, error) {
	if len(packet) < 12 {
		return nil, fmt.Errorf("zalo call: Invalid RTP packet length: %d", len(packet))
	}
	firstByte := packet[0]
	secondByte := packet[1]
	extension := (firstByte>>4)&0x01 == 1
	padding := (firstByte>>5)&0x01 == 1
	csrcCount := int(firstByte & 0x0f)
	ssrc := binary.BigEndian.Uint32(packet[8:])
	headerLength := 12 + csrcCount*4
	if len(packet) < headerLength {
		return nil, errors.New("zalo call: RTP packet shorter than CSRC header length")
	}
	csrcList := make([]uint32, 0, csrcCount)
	for i := 0; i < csrcCount; i++ {
		csrcList = append(csrcList, binary.BigEndian.Uint32(packet[12+i*4:]))
	}
	senderUID := ssrc
	if len(csrcList) > 0 && csrcList[0] != 0 {
		senderUID = csrcList[0]
	}
	var sfuExt *SfuSvcExtensionData
	if extension {
		if len(packet) < headerLength+4 {
			return nil, errors.New("zalo call: RTP packet shorter than extension header")
		}
		extProfile := binary.BigEndian.Uint16(packet[headerLength:])
		extLenWords := int(binary.BigEndian.Uint16(packet[headerLength+2:]))
		extStart := headerLength + 4
		headerLength += 4 + extLenWords*4
		if len(packet) < headerLength {
			return nil, errors.New("zalo call: RTP packet shorter than extension payload")
		}
		// Decode the RFC 5285 one-byte header (0xBEDE) to extract
		// kRtpExtensionVideoSvcLayerIdx (id 14), matching
		// RtpHeaderParser::ParseOneByteExtensionHeader (0x1003f5df0) and
		// VCMReceiver::InsertPacketGC (0x100437e24). id 12 (VideoGroupCall,
		// one seq) is the fallback when no id 14 element was seen first.
		if extProfile == 0xbede {
			pos := extStart
			for pos < headerLength {
				b := packet[pos]
				if b == 0 {
					pos++
					continue
				}
				extID := (b >> 4) & 0x0f
				extLen := int(b&0x0f) + 1
				if extID == 15 {
					break
				}
				if pos+1+extLen > headerLength {
					break
				}
				if extID == 14 && extLen >= 7 {
					layerByte := packet[pos+1]
					curLayer := int(layerByte>>4) & 0x0f
					maxLayer := int(layerByte & 0x0f)
					sfuExt = &SfuSvcExtensionData{
						SpatialID:     curLayer / 3,
						TemporalID:    curLayer % 3,
						MaxSpatialID:  maxLayer / 3,
						MaxTemporalID: maxLayer % 3,
						Seq: [3]uint16{
							binary.BigEndian.Uint16(packet[pos+2:]),
							binary.BigEndian.Uint16(packet[pos+4:]),
							binary.BigEndian.Uint16(packet[pos+6:]),
						},
					}
				} else if extID == 12 && extLen >= 3 && sfuExt == nil {
					layerByte := packet[pos+1]
					curLayer := int(layerByte>>4) & 0x0f
					maxLayer := int(layerByte & 0x0f)
					seq0 := binary.BigEndian.Uint16(packet[pos+2:])
					sfuExt = &SfuSvcExtensionData{
						SpatialID:     curLayer / 3,
						TemporalID:    curLayer % 3,
						MaxSpatialID:  maxLayer / 3,
						MaxTemporalID: maxLayer % 3,
						Seq:           [3]uint16{seq0, seq0, seq0},
					}
				}
				pos += 1 + extLen
			}
		}
	}
	payloadEnd := len(packet)
	if padding && len(packet) > headerLength {
		paddingLen := int(packet[len(packet)-1])
		if paddingLen > 0 && headerLength+paddingLen <= len(packet) {
			payloadEnd = len(packet) - paddingLen
		}
	}
	return &ParsedRtpPacket{
		Version:        (firstByte >> 6) & 0x03,
		Padding:        padding,
		Extension:      extension,
		CsrcCount:      csrcCount,
		CsrcList:       csrcList,
		SenderUID:      senderUID,
		Marker:         (secondByte>>7)&0x01 == 1,
		PayloadType:    secondByte & 0x7f,
		SequenceNumber: binary.BigEndian.Uint16(packet[2:]),
		Timestamp:      binary.BigEndian.Uint32(packet[4:]),
		SSRC:           ssrc,
		HeaderLength:   headerLength,
		Header:         packet[:headerLength],
		Payload:        packet[headerLength:payloadEnd],
		SfuExt:         sfuExt,
	}, nil
}

// aesCtr runs AES-128-CTR with a 16-byte IV over src.
func aesCtr(key, iv, src []byte) ([]byte, error) {
	if len(key) != 16 {
		return nil, fmt.Errorf("zalo call: SRTP AES-128 key must be 16 bytes (got %d bytes)", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("zalo call: %w", err)
	}
	out := make([]byte, len(src))
	cipher.NewCTR(block, iv).XORKeyStream(out, src)
	return out, nil
}

// DeriveSrtpSessionKey is the SRTP/SRTCP session key derivation of RFC 3711
// section 4.3.1 (AES-CM PRF, key derivation rate 0): the keystream of
// AES-128-CTR(masterKey, IV = (masterSalt XOR label<<48) || 0x0000).
//
// Labels: 0 RTP encryption, 1 RTP auth, 2 RTP salt, 3 RTCP encryption,
// 4 RTCP auth, 5 RTCP salt.
func DeriveSrtpSessionKey(masterKey, masterSalt []byte, label uint8, outByteLength int) ([]byte, error) {
	iv := make([]byte, 16)
	copy(iv[:14], masterSalt)
	// The label sits in byte 7 (i.e. label << 48 within the 112-bit salt).
	iv[7] ^= label
	if outByteLength < 0 {
		outByteLength = 0
	}
	return aesCtr(masterKey, iv, make([]byte, outByteLength))
}

// buildSrtpCtrIv is the SRTP packet IV (RFC 3711 4.1.1):
// salt XOR (ssrc << 64) XOR (roc||seq << 16).
func buildSrtpCtrIv(sessionSalt []byte, ssrc, roc uint32, seqNum uint16) []byte {
	iv := make([]byte, 16)
	copy(iv[:14], sessionSalt)
	var tmp [4]byte
	binary.BigEndian.PutUint32(tmp[:], ssrc)
	for i := 0; i < 4; i++ {
		iv[4+i] ^= tmp[i]
	}
	binary.BigEndian.PutUint32(tmp[:], roc)
	for i := 0; i < 4; i++ {
		iv[8+i] ^= tmp[i]
	}
	iv[12] ^= byte(seqNum >> 8)
	iv[13] ^= byte(seqNum)
	return iv
}

// buildSrtcpCtrIv is the SRTCP packet IV: salt XOR (ssrc << 64) XOR
// (31-bit index << 16).
func buildSrtcpCtrIv(sessionSalt []byte, ssrc, srtcpIndex uint32) []byte {
	iv := make([]byte, 16)
	copy(iv[:14], sessionSalt)
	var tmp [4]byte
	binary.BigEndian.PutUint32(tmp[:], ssrc)
	for i := 0; i < 4; i++ {
		iv[4+i] ^= tmp[i]
	}
	binary.BigEndian.PutUint32(tmp[:], srtcpIndex&0x7fffffff)
	for i := 0; i < 4; i++ {
		iv[10+i] ^= tmp[i]
	}
	return iv
}

// ZaloSrtpSession encrypts / decrypts SRTP and SRTCP, compatible with
// zrtc::SrtpTransport (AES_CM_128_HMAC_SHA1_80 / AES_CM_128_HMAC_SHA1_32 /
// AES_CM_128_NULL_AUTH).
//
// The exported fields are read-only after construction. Methods are safe for
// concurrent use (the rollover counters and the SRTCP index are guarded by a
// mutex).
type ZaloSrtpSession struct {
	MasterKey       []byte // 16 bytes
	MasterSalt      []byte // 14 bytes
	MasterKeyBase64 string // the 30 key+salt bytes
	Suite           SrtpCryptoSuite
	TagLength       int
	ZeroSeqMode     bool
	ZeroSsrcMode    bool
	RtpKey          []byte // label 0, 16 bytes
	RtpAuthKey      []byte // label 1, 20 bytes
	RtpSalt         []byte // label 2, 14 bytes
	RtcpKey         []byte // label 3, 16 bytes
	RtcpAuthKey     []byte // label 4, 20 bytes
	RtcpSalt        []byte // label 5, 14 bytes

	mu          sync.Mutex
	sendRoc     uint32
	recvRoc     uint32
	lastSendSeq int // -1 = none yet
	lastRecvSeq int
	srtcpIndex  uint32
}

// decodeBase64Lenient mimics Buffer.from(s, "base64"): whitespace is ignored
// and both alphabets, padded or not, are accepted.
func decodeBase64Lenient(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		case '-':
			return '+'
		case '_':
			return '/'
		}
		return r
	}, s)
	s = strings.TrimRight(s, "=")
	return base64.RawStdEncoding.DecodeString(s)
}

// NewZaloSrtpSessionFromBase64 creates a session from the Base64 of master
// key (16 bytes) + master salt (14 bytes).
func NewZaloSrtpSessionFromBase64(masterKeyBase64 string, options ZaloSrtpSessionOptions) (*ZaloSrtpSession, error) {
	raw, err := decodeBase64Lenient(masterKeyBase64)
	if err != nil {
		return nil, fmt.Errorf("zalo call: SRTP master key is not valid base64: %w", err)
	}
	return NewZaloSrtpSession(raw, options)
}

// NewZaloSrtpSession creates a session from the raw master key (first 16
// bytes) + master salt (next 14 bytes) and derives the six session keys.
func NewZaloSrtpSession(masterKeyAndSalt []byte, options ZaloSrtpSessionOptions) (*ZaloSrtpSession, error) {
	if len(masterKeyAndSalt) < 30 {
		return nil, fmt.Errorf("zalo call: SRTP master key + salt must be at least 30 bytes (got %d bytes)", len(masterKeyAndSalt))
	}
	raw := append([]byte(nil), masterKeyAndSalt[:30]...)
	s := &ZaloSrtpSession{
		MasterKey:       raw[:16],
		MasterSalt:      raw[16:30],
		MasterKeyBase64: base64.StdEncoding.EncodeToString(raw),
		ZeroSeqMode:     options.ZeroSeqMode || options.Suite == SrtpSuiteAesCm128NullAuth,
		ZeroSsrcMode:    options.ZeroSsrcMode,
		lastSendSeq:     -1,
		lastRecvSeq:     -1,
	}
	s.Suite = options.Suite
	if s.Suite == "" {
		if s.ZeroSeqMode {
			s.Suite = SrtpSuiteAesCm128NullAuth
		} else {
			s.Suite = SrtpSuiteAesCm128HmacSha1_80
		}
	}
	switch {
	case options.TagLength != nil:
		s.TagLength = *options.TagLength
	case s.Suite == SrtpSuiteAesCm128NullAuth || s.ZeroSeqMode:
		s.TagLength = 0
	case s.Suite == SrtpSuiteAesCm128HmacSha1_32:
		s.TagLength = 4
	default:
		s.TagLength = 10
	}
	for _, d := range []struct {
		dst   *[]byte
		label uint8
		n     int
	}{
		{&s.RtpKey, 0x00, 16},
		{&s.RtpAuthKey, 0x01, 20},
		{&s.RtpSalt, 0x02, 14},
		{&s.RtcpKey, 0x03, 16},
		{&s.RtcpAuthKey, 0x04, 20},
		{&s.RtcpSalt, 0x05, 14},
	} {
		key, err := DeriveSrtpSessionKey(s.MasterKey, s.MasterSalt, d.label, d.n)
		if err != nil {
			return nil, err
		}
		*d.dst = key
	}
	return s, nil
}

// truncTag cuts the HMAC-SHA1 digest to the tag length. The digest is 20
// bytes, so a larger TagLength yields a 20-byte tag (JS
// `digest.subarray(0, tagLength)`).
func (s *ZaloSrtpSession) truncTag(digest []byte) []byte {
	n := s.TagLength
	if n < 0 {
		n = 0
	}
	if n > len(digest) {
		n = len(digest)
	}
	return digest[:n]
}

func hmacSha1(key []byte, parts ...[]byte) []byte {
	h := hmac.New(sha1.New, key)
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func concatBytes(parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// ProtectRtp encrypts an RTP packet into SRTP (AES-128-CTR + HMAC-SHA1 tag,
// or NULL_AUTH for group call `srtpNoSeq`), tracking the rollover counter
// from the sequence numbers it sees.
//
// Like the JS code, RTP padding bytes are not carried over to the output.
func (s *ZaloSrtpSession) ProtectRtp(rtpPacket []byte) ([]byte, error) {
	return s.protectRtp(rtpPacket, nil)
}

// ProtectRtpWithRoc is ProtectRtp with an explicit rollover counter; the
// session's own counter is neither used nor updated.
func (s *ZaloSrtpSession) ProtectRtpWithRoc(rtpPacket []byte, explicitRoc uint32) ([]byte, error) {
	return s.protectRtp(rtpPacket, &explicitRoc)
}

func (s *ZaloSrtpSession) protectRtp(rtpPacket []byte, explicitRoc *uint32) ([]byte, error) {
	parsed, err := ParseRtpPacket(rtpPacket)
	if err != nil {
		return nil, err
	}
	seq := int(parsed.SequenceNumber)

	s.mu.Lock()
	roc := s.sendRoc
	if explicitRoc != nil {
		roc = *explicitRoc
	} else if !s.ZeroSeqMode {
		if s.lastSendSeq != -1 && seq < s.lastSendSeq && s.lastSendSeq-seq > 0x8000 {
			s.sendRoc++
			roc = s.sendRoc
		}
		s.lastSendSeq = seq
	}
	s.mu.Unlock()

	ivSsrc, ivRoc, ivSeq := parsed.SSRC, roc, parsed.SequenceNumber
	if s.ZeroSsrcMode {
		ivSsrc = 0
	}
	if s.ZeroSeqMode {
		ivRoc, ivSeq = 0, 0
	}
	iv := buildSrtpCtrIv(s.RtpSalt, ivSsrc, ivRoc, ivSeq)
	encryptedPayload, err := aesCtr(s.RtpKey, iv, parsed.Payload)
	if err != nil {
		return nil, err
	}
	if s.TagLength <= 0 {
		return concatBytes(parsed.Header, encryptedPayload), nil
	}
	var rocBuf [4]byte
	binary.BigEndian.PutUint32(rocBuf[:], ivRoc)
	authTag := s.truncTag(hmacSha1(s.RtpAuthKey, parsed.Header, encryptedPayload, rocBuf[:]))
	return concatBytes(parsed.Header, encryptedPayload, authTag), nil
}

// UnprotectRtp verifies the HMAC-SHA1 tag (when TagLength > 0) and decrypts
// an SRTP packet back to plain RTP, tracking the receive rollover counter.
func (s *ZaloSrtpSession) UnprotectRtp(srtpPacket []byte) ([]byte, error) {
	return s.unprotectRtp(srtpPacket, nil)
}

// UnprotectRtpWithRoc is UnprotectRtp with an explicit rollover counter; the
// session's own counter is neither used nor updated.
func (s *ZaloSrtpSession) UnprotectRtpWithRoc(srtpPacket []byte, explicitRoc uint32) ([]byte, error) {
	return s.unprotectRtp(srtpPacket, &explicitRoc)
}

func (s *ZaloSrtpSession) unprotectRtp(srtpPacket []byte, explicitRoc *uint32) ([]byte, error) {
	tagLength := max(s.TagLength, 0)
	if len(srtpPacket) < 12+tagLength {
		return nil, fmt.Errorf("zalo call: Invalid SRTP packet length: %d", len(srtpPacket))
	}
	rtpPortion := srtpPacket[:len(srtpPacket)-tagLength]
	parsed, err := ParseRtpPacket(rtpPortion)
	if err != nil {
		return nil, err
	}
	seq := int(parsed.SequenceNumber)

	s.mu.Lock()
	defer s.mu.Unlock()
	roc := s.recvRoc
	if explicitRoc != nil {
		roc = *explicitRoc
	} else if !s.ZeroSeqMode && s.lastRecvSeq != -1 {
		if seq < s.lastRecvSeq && s.lastRecvSeq-seq > 0x8000 {
			roc = s.recvRoc + 1
		}
	}
	if tagLength > 0 {
		receivedTag := srtpPacket[len(srtpPacket)-tagLength:]
		var rocBuf [4]byte
		if !s.ZeroSeqMode {
			binary.BigEndian.PutUint32(rocBuf[:], roc)
		}
		expectedTag := s.truncTag(hmacSha1(s.RtpAuthKey, parsed.Header, parsed.Payload, rocBuf[:]))
		if !hmac.Equal(receivedTag, expectedTag) {
			return nil, errors.New("zalo call: SRTP authentication tag verification failed")
		}
	}
	if explicitRoc == nil && !s.ZeroSeqMode {
		s.recvRoc = roc
		s.lastRecvSeq = seq
	}
	ivSsrc, ivRoc, ivSeq := parsed.SSRC, roc, parsed.SequenceNumber
	if s.ZeroSsrcMode {
		ivSsrc = 0
	}
	if s.ZeroSeqMode {
		ivRoc, ivSeq = 0, 0
	}
	iv := buildSrtpCtrIv(s.RtpSalt, ivSsrc, ivRoc, ivSeq)
	decryptedPayload, err := aesCtr(s.RtpKey, iv, parsed.Payload)
	if err != nil {
		return nil, err
	}
	return concatBytes(parsed.Header, decryptedPayload), nil
}

// ProtectRtcp encrypts an RTCP packet into SRTCP (RFC 3711 section 3.4):
// the first 8 bytes stay in clear, then the encrypted payload, the 4-byte
// `E | index` trailer and the auth tag. The SRTCP index starts at 0 and
// increments per packet.
func (s *ZaloSrtpSession) ProtectRtcp(rtcpPacket []byte) ([]byte, error) {
	if len(rtcpPacket) < 8 {
		return nil, fmt.Errorf("zalo call: Invalid RTCP packet length: %d", len(rtcpPacket))
	}
	header := rtcpPacket[:8]
	payload := rtcpPacket[8:]
	ssrc := binary.BigEndian.Uint32(rtcpPacket[4:])

	s.mu.Lock()
	index := s.srtcpIndex & 0x7fffffff
	s.srtcpIndex++
	s.mu.Unlock()

	iv := buildSrtcpCtrIv(s.RtcpSalt, ssrc, index)
	encryptedPayload, err := aesCtr(s.RtcpKey, iv, payload)
	if err != nil {
		return nil, err
	}
	var indexTrailer [4]byte
	binary.BigEndian.PutUint32(indexTrailer[:], 0x80000000|index)
	authTag := s.truncTag(hmacSha1(s.RtcpAuthKey, header, encryptedPayload, indexTrailer[:]))
	return concatBytes(header, encryptedPayload, indexTrailer[:], authTag), nil
}

// UnprotectRtcp verifies and decrypts an SRTCP packet back to plain RTCP. A
// packet whose E bit is clear is returned without decryption.
func (s *ZaloSrtpSession) UnprotectRtcp(srtcpPacket []byte) ([]byte, error) {
	tagLength := max(s.TagLength, 0)
	if len(srtcpPacket) < 8+4+tagLength {
		return nil, fmt.Errorf("zalo call: Invalid SRTCP packet length: %d", len(srtcpPacket))
	}
	tagStart := len(srtcpPacket) - tagLength
	indexStart := tagStart - 4
	header := srtcpPacket[:8]
	encryptedPayload := srtcpPacket[8:indexStart]
	indexTrailer := srtcpPacket[indexStart:tagStart]
	receivedTag := srtcpPacket[tagStart:]
	expectedTag := s.truncTag(hmacSha1(s.RtcpAuthKey, header, encryptedPayload, indexTrailer))
	if !hmac.Equal(receivedTag, expectedTag) {
		return nil, errors.New("zalo call: SRTCP authentication tag verification failed")
	}
	eAndIndex := binary.BigEndian.Uint32(indexTrailer)
	isEncrypted := eAndIndex&0x80000000 != 0
	index := eAndIndex & 0x7fffffff
	if !isEncrypted {
		return concatBytes(header, encryptedPayload), nil
	}
	ssrc := binary.BigEndian.Uint32(header[4:])
	iv := buildSrtcpCtrIv(s.RtcpSalt, ssrc, index)
	decryptedPayload, err := aesCtr(s.RtcpKey, iv, encryptedPayload)
	if err != nil {
		return nil, err
	}
	return concatBytes(header, decryptedPayload), nil
}
