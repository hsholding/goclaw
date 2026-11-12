// Golden vectors for transport.go (ZaloCallTransport.js): AES-128-CBC + hex +
// `$` framing + 4000-character chunking.
import { load, write } from "./lib.mjs";

const { ZaloCallTransport, DEFAULT_ZALOCALL_IPC_KEY_BASE64 } = await load("call-engine/ZaloCallTransport.js");

const keys = [
    undefined, // default key
    "AAECAwQFBgcICQoLDA0ODw==", // 00..0f
    "c2hvcnQ=", // 5 bytes -> zero padded
    "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", // 32 bytes -> first 16
];

const big = (n, ch = "x") => ch.repeat(n);
// payloads: objects go through JSON.stringify, strings are used verbatim.
const payloads = [
    { type: "ready" },
    { type: "request", command: "serverTime" },
    { type: "sendSignal", command: 401, data: { seqId: 7, params: '{"calleeId":"123","callId":0}' } },
    { type: "control", data: { act: "ring_ring", act_type: "voip", inCallStatus: "zalo", data: { callId: 123456789, codec: "[]", params: "{}" } } },
    { type: "unicode", data: { name: "Phạm Chí Thành 😀", html: "<b>&amp;</b>", quote: "\"\\\n\t", sep: "  " } },
    { 10: "ten", 2: "two", b: 1, a: [1, 2.5, -3, 1e21, true, null, { z: 1, 1: 2 }], "01": "not an index" },
    { type: "empty", data: {} },
    "",
    "{}",
    '{"type":"raw string payload","n":1}',
    "plain text that is not JSON",
    // exactly 15 bytes (one block with 1 byte of padding) and 16 bytes (extra full padding block)
    '{"t":"1234567"}',
    '{"t":"12345678"}',
    // chunk boundaries: ciphertext hex of exactly 4000, 4032, 8000 characters and beyond
    JSON.stringify({ type: "big", data: big(1999 - 24) }),
    JSON.stringify({ type: "big", data: big(2000 - 24) }),
    JSON.stringify({ type: "big", data: big(3999 - 24) }),
    JSON.stringify({ type: "big", data: big(4000 - 24) }),
    { type: "big", data: big(5000, "é") },
    { type: "big", data: big(12345) },
];

const cases = [];
for (const keyBase64 of keys) {
    const t = new ZaloCallTransport({ socketId: "golden", ...(keyBase64 ? { keyBase64 } : {}) });
    for (const payload of payloads) {
        const frames = t.encryptFrames(payload);
        const plain = typeof payload === "string" ? payload : JSON.stringify(payload);
        let decrypted;
        let decryptError = null;
        try {
            decrypted = t.decryptFrame(frames.join(""));
        } catch (e) {
            decryptError = e.message;
        }
        cases.push({
            keyBase64: keyBase64 ?? null,
            payloadIsString: typeof payload === "string",
            plain,
            frames,
            frameLengths: frames.map((f) => f.length),
            decryptedJson: decryptError === null ? JSON.stringify(decrypted) : null,
            decryptError,
        });
    }
}

const t = new ZaloCallTransport({ socketId: "golden" });
write("transport_golden.json", {
    defaultKeyBase64: DEFAULT_ZALOCALL_IPC_KEY_BASE64,
    socketId: t.socketId,
    receiveSocketPath: t.receiveSocketPath,
    sendSocketPath: t.sendSocketPath,
    cases,
});
