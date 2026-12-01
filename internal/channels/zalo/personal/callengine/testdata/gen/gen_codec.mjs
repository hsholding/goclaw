// Golden vectors for packet_codec.go (ZRTPPacketCodec.js).
import { Buffer } from "node:buffer";
import { enc, hex, load, prng, write } from "./lib.mjs";

const codec = await load("call-engine/ZRTPPacketCodec.js");

const b = (...bytes) => Buffer.from(bytes);

// [function name, options] -- options are passed to the JS builder as is.
const buildCases = [
    ["buildInitCallRequest", { callId: 0x12345678, sessId: "abc_1_401" }],
    ["buildInitCallRequest", { isCaller: true, seqNum: 7, headerCallId: 99, callId: 123456789, fromUid: 0xdeadbeef, toUid: 0x01020304, flags: 1, subFlags: 5, sessId: "1234567890_123456789_401", zrtcConfig: '{"a":1}' }],
    ["buildInitCallRequest", { isCaller: false, seqNum: 1, callId: 42, fromUid: 11, toUid: 22, sessId: "s" }],
    ["buildInitCallRequest", { callId: 42, fromUid: 11, toUid: 22, sessId: "group_42_501", extraData: b(0, 5, 1, 1) }],
    ["buildInitCallRequest", { callId: 42, fromUid: 11, toUid: 22, sessId: "sess", extraData: "" }],
    ["buildInitCallRequest", { callId: 42, fromUid: 11, toUid: 22, sessId: "sess", extraData: "xyz", zrtcConfig: "ignored" }],
    ["buildInitCallRequest", { callId: 42, fromUid: 11, toUid: 22, sessId: "phiên_1_401", headerCallId: 0, subFlags: 0 }],
    ["buildInitCallRequest", { callId: 77, fromUid: 1, toUid: 2, flags: 6, sessId: "flag6" }],
    ["buildInitCallRequest", { callId: 77, fromUid: 1, toUid: 2, flags: 6, sessId: "flag6", debugLoopback: 3, extraData: b(9, 8, 7) }],
    ["buildInitCallRequest", { isCaller: false, callId: 77, fromUid: 1, toUid: 2, flags: 6, sessId: "", zrtcConfig: "cfg" }],
    ["buildInitCallRequest", { callId: 4294967295, fromUid: 4294967295, toUid: 0, flags: 0, sessId: "x" }],

    ["buildInitZaviPingRequest", { fromUid: 1 }],
    ["buildInitZaviPingRequest", { seqNum: 5, headerCallId: 6, callId: 7, fromUid: 8, routingToken: 9, sessId: "zavi_sess", subCmd: 2, subFlags: 10, isVideo: true, debugLoopback: 1 }],
    ["buildInitZaviPingRequest", { fromUid: 8, routingToken: 0xfffffffe, sessId: "z", subCmd: 0, extraData: b(1, 2, 3, 4, 5) }],
    ["buildInitZaviPingRequest", { fromUid: 8, sessId: "z", extraData: b() }],

    ["buildInitCallResponse", { callId: 5, routingToken: 0x0a0b0c0d, sessId: "resp" }],
    ["buildInitCallResponse", { isCaller: false, seqNum: 3, headerCallId: 4, callId: 5, fromUid: 6, toUid: 7, flags: 2, errorCode: -5, routingToken: 0, sessId: "" }],

    ["buildPingRequest", { seqNum: 1, callId: 2, elapsedMs: 1000 }],
    ["buildPingRequest", { seqNum: 1, callId: 2, fromUid: 3, toUid: 4, elapsedMs: "12345" }],
    ["buildPingRequest", { seqNum: 1, callId: 2, elapsedMs: 0, minByteLength: 0 }],
    ["buildPingRequest", { seqNum: 1, callId: 2, elapsedMs: 999999, minByteLength: 64 }],
    ["buildPingRequest", { seqNum: 1, callId: 2, elapsedMs: "123456789012345678901234567890" }],

    ["buildPingResponse", { seqNum: 9, callId: 8, fromUid: 7, toUid: 6, elapsedMs: 55 }],
    ["buildPingResponse", { seqNum: 9, callId: 8, elapsedMs: "0", errorCode: 4000000000, minByteLength: 99 }],

    ["buildRelayPingRequest", { fromUid: 1, routingToken: 2, sessId: "relay_sess" }],
    ["buildRelayPingRequest", { seqNum: 10, callId: 20, fromUid: 30, routingToken: 40, sessId: "" }],

    ["buildRequestForwardPacket", { seqId: 1, fromUid: 2, routingToken: 3, subCmd: 11 }],
    ["buildRequestForwardPacket", { seqNum: 4, seqId: 1, fromUid: 2, routingToken: 3, subCmd: 16, payload: b(1, 2, 3, 4) }],
    ["buildRequestForwardPacket", { seqId: 1, fromUid: 2, routingToken: 3, subCmd: 7, payload: "cam-on" }],
    ["buildRequestForwardPacket", { seqId: 1, fromUid: 2, routingToken: 3, subCmd: 8 }],
    ["buildRequestForwardPacket", { seqId: 1, fromUid: 2, routingToken: 3, subCmd: 12, payload: b(1, 0, 44, 1, 0, 0, 64, 1, 240, 0) }],
    ["buildRequestForwardPacket", { seqId: 1, fromUid: 2, routingToken: 3, subCmd: 13, payload: b() }],
    ["buildRequestForwardPacket", { seqId: 65536, fromUid: 2, routingToken: 3, subCmd: 10, payload: Buffer.alloc(20, 0xab) }],
    ["buildRequestForwardPacket", { seqId: 1, fromUid: 2, routingToken: 3, subCmd: 5 }],
    ["buildRequestForwardPacket", { seqId: 1, fromUid: 2, routingToken: 3, subCmd: 17, payload: "p" }],

    ["buildGroupVideoQualityBitrateConfigPacket", { fromUid: 1, routingToken: 2 }],
    ["buildGroupVideoQualityBitrateConfigPacket", { seqNum: 3, seqId: 4, fromUid: 1, routingToken: 2, entries: [
        { qualityId: 0, bitrate: 300, width: 320, height: 240 },
        { qualityId: 1, bitrate: 1500000, width: 1280, height: 720 },
        { qualityId: 2, bitrate: 10000, width: 640, height: 480 },
        { qualityId: 3, bitrate: 10500, width: 1, height: 2 },
        { qualityId: 4, bitrate: 10499, width: 65535, height: 0 },
        { qualityId: 255, bitrate: 0, width: 16, height: 16 },
    ] }],

    ["buildGroupVideoQualityRequestPacket", { fromUid: 1, routingToken: 2, partners: [] }],
    ["buildGroupVideoQualityRequestPacket", { seqNum: 3, seqId: 4, fromUid: 1, routingToken: 2, partners: [
        { partnerUid: 1001 },
        { partnerUid: 1002, qualityId: 0 },
        { partnerUid: 4294967295, qualityId: 255 },
        { partnerUid: 7, qualityId: 1 },
    ] }],

    ["buildAudioCodecMutePacket", { fromUid: 1, routingToken: 2, muted: true }],
    ["buildAudioCodecMutePacket", { seqNum: 3, callId: 4, fromUid: 1, routingToken: 2, muted: false }],
    ["buildAudioCodecMutePacket", { fromUid: 1, routingToken: 2, muted: true, codecType: 7 }],
    ["buildAudioCodecMutePacket", { fromUid: 1, routingToken: 2, muted: true, codecType: 0 }],

    ["buildEchoRequest", { seqNum: 1, callId: 2, token: 0xcafebabe }],
    ["buildEchoRequest", { seqNum: 1, callId: 2, fromUid: 3, toUid: 4, token: 5 }],

    ["buildEndCallRequest", { callId: 123 }],
    ["buildEndCallRequest", { seqNum: 2, callId: 123, fromUid: 3, toUid: 4 }],
    ["buildEndCallRequest", { callId: 123, fromUid: 3, toUid: 4, routingToken: 5, flags: 1 }],
    ["buildEndCallRequest", { callId: 123, fromUid: 3, toUid: 4, routingToken: 0 }],
];

const rtp = hex("80f0 0001 00000140 11223344 f8fffe");
const wrapCases = [
    ["wrapLegacyMediaPacket", [3, 0x01020304, rtp]],
    ["wrapLegacyMediaPacket", [5, 0, rtp]],
    ["wrapLegacyMediaPacket", [13, 4294967295, b()]],
    ["wrapLegacyMediaPacket", [15, 77, rtp]],
    ["wrapLegacyMediaPacket", [7, 77, rtp]],
    ["wrapZrtcMediaPacket", [6, 0x01020304, rtp]],
    ["wrapZrtcMediaPacket", [8, 9, rtp, 1]],
    ["wrapZrtcMediaPacket", [7, 9, b(), 0]],
    ["wrapZrtcMediaPacket", [9, 9, rtp, 1]],
    ["wrapZrtcMediaPacket", [10, 9, rtp, 0]],
];

const build = buildCases.map(([fn, opts]) => ({ fn, opts: enc(opts), hex: codec[fn](opts).toString("hex") }));
const wrap = wrapCases.map(([fn, args]) => ({ fn, args: enc(args), hex: codec[fn](...args).toString("hex") }));

// --- parser inputs: everything built above, hand-made responses, truncations
// and deterministic pseudo-random packets.
const parseInputs = [];
for (const c of [...build, ...wrap]) parseInputs.push(Buffer.from(c.hex, "hex"));

function ctrl(type, sub, cmd, flags, body) {
    const h = Buffer.alloc(21);
    h[0] = type;
    h[1] = sub;
    h.writeUInt32LE(0x11111111, 2);
    h.writeUInt32LE(0x22222222, 6);
    h.writeUInt32LE(0x33333333, 10);
    h.writeUInt32LE(0x44444444, 14);
    h.writeUInt16LE(cmd, 18);
    h[20] = flags;
    return Buffer.concat([h, body]);
}
const u32 = (n) => { const x = Buffer.alloc(4); x.writeUInt32LE(n >>> 0); return x; };
const u16 = (n) => { const x = Buffer.alloc(2); x.writeUInt16LE(n); return x; };
const str = (s) => Buffer.concat([u16(Buffer.byteLength(s)), Buffer.from(s)]);

parseInputs.push(
    // InitCall responses: full, without sessId, error only, negative error
    ctrl(2, 0x7e, 11, 1, Buffer.concat([u32(0), u32(555), u32(0xaabbccdd), str("sess_resp")])),
    ctrl(2, 0x7e, 12, 1, Buffer.concat([u32(0), u32(555), u32(0xaabbccdd)])),
    ctrl(2, 0x7e, 11, 1, u32(0xffffff9c)),
    ctrl(2, 0x7e, 11, 1, Buffer.concat([u32(1), u32(2), u32(3), u16(100), Buffer.from("short")])),
    // InitZaviPing request / responses
    ctrl(2, 0x7e, 51, 1, Buffer.concat([u32(0), str("zavi_resp")])),
    ctrl(2, 0x7e, 51, 1, u32(0xfffffffb)),
    ctrl(1, 0x7e, 51, 1, Buffer.concat([u32(9), u32(8), str("zs"), u16(0)])),
    // ZaviRoomUpdated (request and response), with zero UIDs and a trailing partial
    ctrl(1, 0x01, 50, 0, Buffer.concat([u32(0), u32(1001), u32(0), u32(1002), b(1, 2)])),
    ctrl(2, 0x01, 50, 0, Buffer.concat([u32(0xfffffffe)])),
    ctrl(1, 0x01, 50, 0, b(1, 2, 3)),
    // AudioCodec
    ctrl(1, 0x01, 1, 1, b(9)),
    ctrl(2, 0x01, 1, 1, b(3, 0, 0)),
    ctrl(1, 0x01, 1, 1, b()),
    // RelayPing response
    ctrl(2, 0x01, 2, 1, Buffer.concat([u32(0), str("relay")])),
    ctrl(2, 0x01, 2, 1, u32(7)),
    ctrl(1, 0x01, 2, 1, b(5)),
    // Ping response (unsigned error code) and truncated
    ctrl(2, 0x01, 5, 1, Buffer.concat([u32(0xfffffff0), str("4242")])),
    ctrl(2, 0x01, 5, 1, u32(0)),
    ctrl(1, 0x01, 5, 1, Buffer.concat([u16(50), Buffer.from("12")])),
    // RequestForward: response, short request, 4-byte length larger than the packet,
    // quality config / request with counts larger than the payload
    ctrl(2, 0x01, 32, 11, u32(0xffffffff)),
    ctrl(1, 0x01, 32, 11, b(1, 2)),
    ctrl(1, 0x01, 32, 16, Buffer.concat([u32(1000), b(1, 2, 3)])),
    ctrl(1, 0x01, 32, 12, Buffer.concat([u16(19), b(3), b(1), u32(300), u16(320), u16(240), b(2), u32(800), u16(640), u16(480)])),
    ctrl(1, 0x01, 32, 13, Buffer.concat([u16(11), b(5), u32(1001), b(1), u32(1002), b(255)])),
    ctrl(1, 0x01, 32, 12, u16(0)),
    ctrl(1, 0x01, 32, 13, b(9)),
    ctrl(2, 0x01, 32, 12, u32(5)),
    // EndCall / Echo responses
    ctrl(2, 0x7e, 3, 0, Buffer.concat([u32(0), u32(0xcafebabe)])),
    ctrl(2, 0x01, 3, 1, u32(0xffffffff)),
    ctrl(1, 0x01, 3, 1, b(1, 2, 3)),
    // GroupCallMessage and an unknown command
    ctrl(1, 0x01, 33, 0, Buffer.from("group message")),
    ctrl(1, 0x01, 999, 5, b(1)),
    // InitCall request with a session length larger than the packet, and an empty extra
    ctrl(1, 0x7e, 11, 1, Buffer.concat([u32(1), u32(2), u16(500), Buffer.from("abc")])),
    ctrl(1, 0x7e, 11, 1, Buffer.concat([u32(1), u32(2), str("abc"), u16(0)])),
    ctrl(1, 0x7e, 12, 6, Buffer.concat([u32(1), b(1, 5, 0), str("abc"), u16(4), Buffer.from("ab")])),
    ctrl(1, 0x7e, 11, 1, Buffer.concat([u32(1), u32(2), str("bad\xff\xfeutf"), str("\xc3")])),
    // 20-byte control-looking packet (too short for the header)
    Buffer.concat([b(1, 0x7e), Buffer.alloc(18, 1)]),
    Buffer.concat([b(2, 0x01), Buffer.alloc(5, 1)]),
    // Incoming relay media (1-byte header)
    Buffer.concat([b(4), rtp]),
    Buffer.concat([b(14), rtp]),
    Buffer.concat([b(4), rtp.subarray(0, 11)]),
    Buffer.concat([b(14), rtp.subarray(0, 12)]),
    // FEC (7): 1-byte form, 5-byte form, and the ambiguous cases
    Buffer.concat([b(7), rtp]),
    Buffer.concat([b(7), u32(0x00000081), rtp]),
    Buffer.concat([b(7), u32(0x01000081), rtp]),
    Buffer.concat([b(7), b(0x80, 1, 2, 3), b(0x80), Buffer.alloc(12, 5)]),
    Buffer.concat([b(7), b(0x80, 1, 2, 0), b(0x80), Buffer.alloc(12, 5)]),
    Buffer.concat([b(7), b(0x80, 1, 2, 0), b(0x40), Buffer.alloc(12, 5)]),
    Buffer.concat([b(7), b(0x40, 1, 2, 0), b(0x80), Buffer.alloc(12, 5)]),
    Buffer.concat([b(7), b(0x80, 1, 2, 0), b(0x80), Buffer.alloc(7, 5)]),
    Buffer.concat([b(7), b(0x80, 1, 2, 3)]),
    // 5-byte media
    Buffer.concat([b(3), u32(77), rtp]),
    Buffer.concat([b(5), u32(77), hex("80c80006 11223344 0102030405060708090a0b0c0d0e0f10")]),
    Buffer.concat([b(13), u32(77)]),
    Buffer.concat([b(15), u32(0xffffffff), b(1)]),
    // 0x7f media, P2P and too-short
    Buffer.concat([b(0x7f, 0, 1), u32(9), u16(6), rtp]),
    Buffer.concat([b(0x7f, 2, 0), u32(9), u16(9)]),
    Buffer.concat([b(0x7f, 0, 2), u32(9), u16(1), u32(100), u32(200), Buffer.from("ping")]),
    Buffer.concat([b(0x7f, 0, 1), u32(9), u16(4), u32(100), u32(200)]),
    Buffer.concat([b(0x7f, 0, 1), u32(9), u16(3), u32(100)]),
    b(0x7f, 0, 1, 9, 0, 0, 0, 6),
    // raw
    b(),
    b(1, 2, 3, 4),
    b(0, 0, 0, 0, 0, 0),
    b(8, 1, 2, 3, 4, 5, 6),
    Buffer.from("hello world, not a zrtp packet"),
);

// Truncations of every built packet (exercises all the length guards).
for (const c of build) {
    const full = Buffer.from(c.hex, "hex");
    for (let n = 19; n < full.length; n += 1) parseInputs.push(full.subarray(0, n));
}

// Pseudo-random packets biased towards the interesting first bytes / commands.
const rnd = prng(20261111);
const firstBytes = [1, 2, 3, 4, 5, 7, 13, 14, 15, 0x7f, 0, 6, 0x80];
const cmds = [1, 2, 3, 5, 11, 12, 32, 33, 50, 51, 4];
for (let i = 0; i < 600; i++) {
    const len = Math.floor(rnd() * 90);
    const buf = Buffer.alloc(len);
    for (let j = 0; j < len; j++) buf[j] = Math.floor(rnd() * 256);
    if (len > 0) buf[0] = firstBytes[Math.floor(rnd() * firstBytes.length)];
    if (len >= 21 && (buf[0] === 1 || buf[0] === 2)) {
        buf.writeUInt16LE(cmds[Math.floor(rnd() * cmds.length)], 18);
        const r = rnd();
        if (r < 0.3) buf[20] = 6;
        else if (r < 0.5) buf[20] = 12;
        else if (r < 0.7) buf[20] = 13;
        // Small length prefixes so the string branches are reached.
        if (rnd() < 0.7) for (const off of [21, 25, 28, 29, 33]) if (off + 1 < len && rnd() < 0.6) buf.writeUInt16LE(Math.floor(rnd() * 12), off);
    }
    if (len >= 9 && buf[0] === 0x7f && rnd() < 0.7) buf.writeUInt16LE(1 + Math.floor(rnd() * 11), 7);
    parseInputs.push(buf);
}

const parse = parseInputs.map((buf) => ({ hex: buf.toString("hex"), parsed: enc(codec.parseZRTPPacket(Buffer.from(buf))) }));

const extendCases = [
    { rtpAddress: "1.2.3.4:5000", rtcpAddress: "1.2.3.4:5001" },
    { rtpAddress: "1.2.3.4:5000", rtcpAddress: "" },
    { rtpAddress: "10.0.0.1:1", rtcpAddress: "10.0.0.2:2", isVideo: true, srtpMode: 1, srtpKey: "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIzNDU2", platform: 1, packetMode: 1 },
    { rtpAddress: "", rtcpAddress: "", isVideo: false, srtpMode: 0, srtpKey: "", platform: 0, packetMode: 0 },
];
const extendData = extendCases.map((opts) => ({ opts, json: JSON.stringify(codec.buildZrtcExtendData(opts)) }));

const uidInputs = ["", "0", "1", "4294967295", "4294967296", "1234567890123456789", "9223372036854775807", "18446744073709551615",
    "-1", "-4294967296", "  42  ", "0x1F", "0b101", "0o17", "017", "12abc", "abc", "12.5", "1e3", " ", "+7", "0xzz", "99999999999999999999999x"];
const uid = uidInputs.map((v) => ({ in: v, out: codec.uidToUint32(v) }));

const enumNames = ["ZRTPControlCommand", "ZRTPForwardSubCommand", "ZRTPLegacyMediaType", "ZRTCMediaSubCommand", "ZRTCRole"];
const enums = {};
for (const name of enumNames) {
    enums[name] = {};
    for (const [k, v] of Object.entries(codec[name])) if (typeof v === "number") enums[name][k] = v;
}

write("codec_golden.json", {
    constants: { DEFAULT_ZALO_AUDIO_CODEC: codec.DEFAULT_ZALO_AUDIO_CODEC, DEFAULT_ZALO_VIDEO_CODEC: codec.DEFAULT_ZALO_VIDEO_CODEC },
    enums,
    build,
    wrap,
    parse,
    extendData,
    uid,
});
