// Golden vectors for srtp.go (ZaloSrtpSession.js).
import { Buffer } from "node:buffer";
import { enc, hex, load, prng, write } from "./lib.mjs";

const srtp = await load("call-engine/ZaloSrtpSession.js");
const { ZaloSrtpSession } = srtp;

// Fixed master key (16 bytes) + master salt (14 bytes).
const keyA = hex("000102030405060708090a0b0c0d0e0f" + "a0a1a2a3a4a5a6a7a8a9aaabacad");
// RFC 3711 appendix B.3 master key / salt.
const keyRfc = hex("E1F97A0D3E018BE0D64FA32C06DE4139" + "0EC675AD498AFEEBB6960B3AABE6");
const keyLong = Buffer.concat([keyRfc, hex("deadbeef")]);

function errOf(fn) {
    try {
        fn();
        return null;
    } catch (e) {
        return e.message;
    }
}

// --- key derivation
const derive = [];
for (const [name, key] of [["A", keyA], ["rfc3711", keyRfc]]) {
    for (const [label, n] of [[0, 16], [1, 20], [2, 14], [3, 16], [4, 20], [5, 14], [0, 40], [7, 0], [255, 5]]) {
        derive.push({
            masterKey: key.subarray(0, 16).toString("hex"),
            masterSalt: key.subarray(16, 30).toString("hex"),
            label,
            length: n,
            out: srtp.deriveSrtpSessionKey(key.subarray(0, 16), key.subarray(16, 30), label, n).toString("hex"),
        });
    }
}
derive.push({ masterKey: keyA.subarray(0, 16).toString("hex"), masterSalt: "0102030405", label: 2, length: 14,
    out: srtp.deriveSrtpSessionKey(keyA.subarray(0, 16), hex("0102030405"), 2, 14).toString("hex") });

// --- RTP build / parse
const ext24 = srtp.buildGroupCallVideoRtpHeaderExtension({ sequenceNumber: 513, absSendTimeMs: 1700000000123 });
const buildCases = [
    { sequenceNumber: 1, timestamp: 320, ssrc: 0x11223344, payload: hex("f8fffe") },
    { payloadType: 97, sequenceNumber: 65535, timestamp: 4294967295, ssrc: 4294967295, marker: true, payload: hex("0001020304050607") },
    { payloadType: 0, sequenceNumber: 0, timestamp: 0, ssrc: 0, payload: Buffer.alloc(0) },
    { payloadType: 98, sequenceNumber: 500, timestamp: 90000, ssrc: 7, csrcList: [0xaabbccdd, 2], payload: hex("6742c01e") },
    { payloadType: 97, sequenceNumber: 513, timestamp: 3000, ssrc: 1001, marker: true, headerExtension: ext24, payload: hex("1c8001020304") },
    { payloadType: 97, sequenceNumber: 9, timestamp: 9, ssrc: 9, csrcList: [5], headerExtension: hex("bede0001 51000100"), payload: hex("aa") },
    { payloadType: 97, sequenceNumber: 9, timestamp: 9, ssrc: 9, headerExtension: hex("bede00"), payload: hex("aa") },
    { payloadType: 255, sequenceNumber: 9, timestamp: 9, ssrc: 9, csrcList: Array.from({ length: 17 }, (_, i) => i + 1), payload: hex("bb") },
];
const rtpBuild = buildCases.map((opts) => ({ opts: enc(opts), hex: srtp.buildRtpPacket(opts).toString("hex") }));

const extCases = [
    { sequenceNumber: 513, absSendTimeMs: 1700000000123 },
    { sequenceNumber: 65535, transportSequenceNumber: 7, spatialId: 1, temporalId: 2, absSendTimeMs: 1731312000999 },
    { sequenceNumber: 0, spatialId: 2, temporalId: 1, maxSpatialId: 2, maxTemporalId: 2, absSendTimeMs: 0 },
    { sequenceNumber: 42, spatialId: 0, temporalId: 2, maxSpatialId: 4, maxTemporalId: 2, absSendTimeMs: 1 },
    { sequenceNumber: 42, temporalId: 1, maxSpatialId: 1, absSendTimeMs: 4102444800500 },
    { sequenceNumber: 42, spatialId: 1, maxTemporalId: 0, transportSequenceNumber: 0, absSendTimeMs: 1700000000000 },
];
const headerExtension = extCases.map((opts) => ({ opts, hex: srtp.buildGroupCallVideoRtpHeaderExtension(opts).toString("hex") }));

const parseInputs = rtpBuild.map((c) => Buffer.from(c.hex, "hex"));
parseInputs.push(
    // padding: 4 bytes of padding, padding longer than the payload, zero padding count
    hex("a070 0001 00000001 00000002 0102030400000004"),
    hex("a070 0001 00000001 00000002 01020350"),
    hex("a070 0001 00000001 00000002 01020300"),
    hex("a070 0001 00000001 00000002"),
    // extension id 14 (7 bytes: layer + 3 seqs), then id 12
    hex("9061 0002 00000003 00000004 bede0003 e6 54 0001 0002 0003 c2 21 0009 00 aabb"),
    // id 12 first, then id 14 overrides
    hex("9061 0002 00000003 00000004 bede0003 c2 21 0009 e6 54 0001 0002 0003 00 aabb"),
    // id 12 only
    hex("9061 0002 00000003 00000004 bede0001 c2 87 1234 cc"),
    // id 15 stops parsing; element overrunning the extension; non-BEDE profile
    hex("9061 0002 00000003 00000004 bede0002 f0 c2 21 0009 000000 cc"),
    hex("9061 0002 00000003 00000004 bede0001 cf 21 0009 cc"),
    hex("9061 0002 00000003 00000004 10000001 c2 21 0009 cc"),
    // csrc[0] == 0 -> senderUid is the ssrc
    hex("8161 0002 00000003 00000004 00000000 dd"),
    // version 0 / 3 are not validated
    hex("0061 0002 00000003 00000004 ee"),
    hex("c0e1 0002 00000003 00000004 ee"),
);
const rtpParse = parseInputs.map((buf) => ({ hex: buf.toString("hex"), parsed: enc(srtp.parseRtpPacket(Buffer.from(buf))) }));
const rtpParseErrors = [
    hex(""), hex("80"), hex("8061 0002 00000003 000000"),
    hex("8f61 0002 00000003 00000004 00000001"),
    hex("9061 0002 00000003 00000004 bede"),
    hex("9061 0002 00000003 00000004 bede0002 01020304"),
].map((buf) => ({ hex: buf.toString("hex"), error: errOf(() => srtp.parseRtpPacket(buf)) }));

// --- sessions: a list of operations replayed on one sender and one receiver.
const rnd = prng(3711);
function payload(n) {
    const p = Buffer.alloc(n);
    for (let i = 0; i < n; i++) p[i] = Math.floor(rnd() * 256);
    return p;
}
function rtpPacket(seq, ts, ssrc, n, extra = {}) {
    return srtp.buildRtpPacket({ payloadType: 112, sequenceNumber: seq, timestamp: ts, ssrc, payload: payload(n), ...extra });
}
function rtcpPacket(ssrc, n) {
    // Sender report-like: V=2, PT=200, length, ssrc, body.
    const head = Buffer.alloc(8);
    head[0] = 0x80;
    head[1] = 200;
    head.writeUInt16BE(Math.ceil(n / 4) + 1, 2);
    head.writeUInt32BE(ssrc >>> 0, 4);
    return Buffer.concat([head, payload(n)]);
}

const sessionConfigs = [
    { name: "sha1_80", key: keyA, options: { suite: "AES_CM_128_HMAC_SHA1_80" } },
    { name: "default_suite", key: keyRfc, options: {} },
    { name: "sha1_32", key: keyA, options: { suite: "AES_CM_128_HMAC_SHA1_32" } },
    { name: "null_auth", key: keyA, options: { suite: "AES_CM_128_NULL_AUTH" } },
    { name: "zero_seq_option", key: keyRfc, options: { zeroSeqMode: true } },
    { name: "zero_seq_with_tag", key: keyA, options: { suite: "AES_CM_128_HMAC_SHA1_80", zeroSeqMode: true, tagLength: 10 } },
    { name: "zero_ssrc", key: keyA, options: { suite: "AES_CM_128_HMAC_SHA1_80", zeroSsrcMode: true } },
    { name: "zero_seq_zero_ssrc", key: keyA, options: { zeroSeqMode: true, zeroSsrcMode: true } },
    { name: "tag_length_6", key: keyA, options: { suite: "AES_CM_128_HMAC_SHA1_80", tagLength: 6 } },
    { name: "tag_length_0_sha1_80", key: keyA, options: { suite: "AES_CM_128_HMAC_SHA1_80", tagLength: 0 } },
    { name: "tag_length_20", key: keyA, options: { suite: "AES_CM_128_HMAC_SHA1_32", tagLength: 20 } },
    { name: "long_key_input", key: keyLong, options: { suite: "AES_CM_128_HMAC_SHA1_80" } },
];

const sessions = sessionConfigs.map((cfg) => {
    const keyB64 = cfg.key.toString("base64");
    const sender = new ZaloSrtpSession(keyB64, cfg.options);
    const receiver = new ZaloSrtpSession(Buffer.from(cfg.key), cfg.options);
    const info = {};
    for (const f of ["masterKey", "masterSalt", "masterKeyBase64", "suite", "tagLength", "zeroSeqMode", "zeroSsrcMode",
        "rtpKey", "rtpAuthKey", "rtpSalt", "rtcpKey", "rtcpAuthKey", "rtcpSalt"]) info[f] = sender[f];
    const ops = [];
    const ssrc = 0xcafe0001;
    // Sequence numbers crossing the 16-bit wrap twice (ROC 0 -> 1 -> 2), with
    // different payload sizes (0, < 1 block, 1 block, multi-block).
    const seqs = [65533, 65534, 65535, 0, 1, 2, 40000, 65535, 3, 4];
    const sizes = [0, 3, 16, 17, 160, 33, 1, 64, 100, 1200];
    seqs.forEach((seq, i) => {
        const pkt = rtpPacket(seq, 1000 + i * 320, ssrc, sizes[i]);
        const out = sender.protectRtp(pkt);
        ops.push({ op: "protectRtp", in: pkt.toString("hex"), out: out.toString("hex") });
        ops.push({ op: "unprotectRtp", in: out.toString("hex"), out: receiver.unprotectRtp(out).toString("hex") });
    });
    // Another SSRC, CSRC + header extension + marker, and RTP padding.
    const pktExt = rtpPacket(5, 5000, 1001, 50, { payloadType: 97, marker: true, csrcList: [77, 88], headerExtension: ext24 });
    const outExt = sender.protectRtp(pktExt);
    ops.push({ op: "protectRtp", in: pktExt.toString("hex"), out: outExt.toString("hex") });
    ops.push({ op: "unprotectRtp", in: outExt.toString("hex"), out: receiver.unprotectRtp(outExt).toString("hex") });
    const padded = hex("a070 0006 00000001 00000002 0102030405060708 00000004");
    const outPadded = sender.protectRtp(padded);
    ops.push({ op: "protectRtp", in: padded.toString("hex"), out: outPadded.toString("hex") });
    // Explicit ROC (does not touch the session counters).
    const pktRoc = rtpPacket(7, 7000, ssrc, 20);
    for (const roc of [0, 1, 0x12345678, 4294967295]) {
        const out = sender.protectRtp(pktRoc, roc);
        ops.push({ op: "protectRtp", roc, in: pktRoc.toString("hex"), out: out.toString("hex") });
        ops.push({ op: "unprotectRtp", roc, in: out.toString("hex"), out: receiver.unprotectRtp(out, roc).toString("hex") });
    }
    // Tampered packets must be rejected when there is a tag.
    const good = sender.protectRtp(rtpPacket(8, 8000, ssrc, 20));
    const bad = Buffer.from(good);
    bad[bad.length - 1] ^= 0x01;
    ops.push({ op: "unprotectRtpError", in: bad.toString("hex"), error: errOf(() => receiver.unprotectRtp(bad)) });
    ops.push({ op: "unprotectRtp", in: good.toString("hex"), out: receiver.unprotectRtp(good).toString("hex") });
    ops.push({ op: "unprotectRtpError", in: "8070", error: errOf(() => receiver.unprotectRtp(hex("8070"))) });
    ops.push({ op: "protectRtpError", in: "8070", error: errOf(() => sender.protectRtp(hex("8070"))) });
    // SRTCP: the index increments per packet.
    for (const n of [0, 20, 44, 5]) {
        const pkt = rtcpPacket(ssrc, n);
        const out = sender.protectRtcp(pkt);
        ops.push({ op: "protectRtcp", in: pkt.toString("hex"), out: out.toString("hex") });
        ops.push({ op: "unprotectRtcp", in: out.toString("hex"), out: receiver.unprotectRtcp(out).toString("hex") });
    }
    const goodRtcp = sender.protectRtcp(rtcpPacket(1001, 28));
    const badRtcp = Buffer.from(goodRtcp);
    badRtcp[9] ^= 0x80;
    ops.push({ op: "unprotectRtcpError", in: badRtcp.toString("hex"), error: errOf(() => receiver.unprotectRtcp(badRtcp)) });
    ops.push({ op: "unprotectRtcp", in: goodRtcp.toString("hex"), out: receiver.unprotectRtcp(goodRtcp).toString("hex") });
    ops.push({ op: "protectRtcpError", in: "80c80001", error: errOf(() => sender.protectRtcp(hex("80c80001"))) });
    ops.push({ op: "unprotectRtcpError", in: "80c8000100000001", error: errOf(() => receiver.unprotectRtcp(hex("80c8000100000001"))) });
    return { name: cfg.name, keyBase64: keyB64, options: cfg.options, info: enc(info), ops };
});

// An SRTCP packet with the E bit clear is passed through undecrypted.
{
    const s = new ZaloSrtpSession(keyA, "AES_CM_128_HMAC_SHA1_80");
    const head = hex("80c80002 cafe0001");
    const body = hex("0102030405060708");
    const trailer = hex("00000005");
    const crypto = await import("node:crypto");
    const tag = crypto.createHmac("sha1", s.rtcpAuthKey).update(head).update(body).update(trailer).digest().subarray(0, 10);
    const pkt = Buffer.concat([head, body, trailer, tag]);
    sessions[0].ops.push({ op: "unprotectRtcp", in: pkt.toString("hex"), out: s.unprotectRtcp(pkt).toString("hex") });
}

const constructorErrors = [
    { keyHex: keyA.subarray(0, 29).toString("hex"), error: errOf(() => new ZaloSrtpSession(Buffer.from(keyA.subarray(0, 29)))) },
    { keyBase64: "QUJD", error: errOf(() => new ZaloSrtpSession("QUJD")) },
];

write("srtp_golden.json", { derive, rtpBuild, headerExtension, rtpParse, rtpParseErrors, sessions, constructorErrors });
