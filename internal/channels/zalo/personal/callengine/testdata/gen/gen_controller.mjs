// Golden vectors for controller.go (ZaloCallController.js): the IPC messages
// the JS controller sends for given inputs, with a mock API and a captured
// transport.
import { enc, load, write } from "./lib.mjs";

const { ZaloCallController } = await load("call-engine/ZaloCallController.js");
const { initializeCallEvent } = await load("models/CallEvent.js");

const ME = "5550001112223334445";
const ALICE = "6660001112223334445";
const S = JSON.stringify;

function makeController(options = {}) {
    const state = { calls: [], response: {}, error: null, sent: [], events: [] };
    const api = {
        getContext: () => ({ uid: ME, API_VERSION: 671, language: "en" }),
        listener: { on() {}, removeListener() {} },
        call: new Proxy({}, {
            get: (_, name) => async (...args) => {
                state.calls.push({ name, args: enc(args) });
                if (state.error) throw new Error(state.error);
                return state.response;
            },
        }),
    };
    const controller = new ZaloCallController(api, { socketId: "golden", ...options });
    controller.transport.send = (m) => state.sent.push(JSON.parse(S(m)));
    controller.on("error", (e) => state.events.push({ event: "error", message: e?.message ?? String(e) }));
    controller.on("incoming_call", (info) => state.events.push({ event: "incoming_call", callId: info.callId, callerId: info.callerId }));
    controller.on("call_ended", (d) => state.events.push({ event: "call_ended", data: enc(d) }));
    controller.on("call_stats", (d) => state.events.push({ event: "call_stats", data: enc(d) }));
    controller.on("signal_sent", (type, seqId, params) => state.events.push({ event: "signal_sent", type, seqId, params: enc(params) }));
    controller.on("signal_response", (type, seqId, res) => state.events.push({ event: "signal_response", type, seqId, response: enc(res) }));
    controller.on("ready", () => state.events.push({ event: "ready" }));
    return { controller, state };
}

// --- sendSignal bridge: one fresh controller per case.
const P = { calleeId: ALICE, callId: 777, session: "sess_777", rtpAddress: "1.1.1.1:1000", rtcpAddress: "1.1.1.1:1001", codec: "[]", extendData: { callType: 0 } };
const G = { callId: 888, hostCall: 1001, groupId: 3003, session: "g_sess", callType: 1, status: 2, data: { a: 1 }, partners: ["1002", 1003] };
const signalCases = [
    // [signal type, params (object or JSON string), mock response, mock error, extra message fields]
    [401, { calleeId: ALICE, typeRequest: 3 }, { callId: 555, sessId: "srv_sess", rtpServer: "9.9.9.9:9000", rtcpServer: "9.9.9.9:9001", ts: 1700000000000, fromId: "11", toId: "22", protocol: 5, zrtc_config: { x: 1 }, servers: [{ rtpaddr: "9.9.9.9:9000", rtcpaddr: "9.9.9.9:9001" }], zrtpKey: "zk" }],
    [401, S({ callerId: ALICE, callId: 777, codec: "[1]" }), { ts: 5, rtpIP: "8.8.8.8:1" }],
    [401, { partnerId: ALICE, callId: 777 }, { ts: 5, servers: [{ rtpaddr: "7.7.7.7:7", rtcpaddr: "7.7.7.7:8" }] }],
    [402, { callerId: ALICE, ...P, calleeId: undefined, sessionId: "sid", status: 1 }, { ok: 1 }],
    [403, { uid: ALICE }, {}],
    [404, { uid: ALICE }, { held: true }],
    [405, { ...P, callType: 3 }, {}],
    [406, P, { ended: 1 }],
    [406, { ...P, status: 9 }, "string result"],
    [407, { callerId: ALICE, callId: 777 }, null],
    [408, { ...P, duration: 61, status: 2 }, {}],
    [409, P, {}],
    [411, P, {}],
    [412, P, {}],
    [413, { ...P, isOnCam: 1, isOnMic: false }, {}],
    [415, { ...P, isOnCam: "yes", isOnMic: -1 }, {}],
    [416, { ...P, subCommand: 4 }, { result: "ringing", status: 99, id: 1 }],
    [416, P, "not an object"],
    [417, P, {}],
    [418, { ...P, status: 0 }, {}],
    [501, { groupId: 3003, typeRequest: 1, partners: ["1002"], data: { n: 1 } }, { params: "{}" }],
    [12433, { groupId: "3003", callType: 6 }, {}],
    [502, G, {}],
    [503, G, {}],
    [12436, { callId: 888 }, {}],
    [504, G, {}],
    [505, G, {}],
    [506, G, {}],
    [507, { ...G, duration: 120 }, {}],
    [508, G, { state: 1 }],
    [509, { callId: 888, hostCall: 1001, userId: 2002, callstate: 3, audioState: 1, videostate: 0, params: { p: 1 } }, {}],
    [510, { callId: 888, hostCall: 1001, callState: 2 }, {}],
    [511, { callId: 888, hostCall: 1001, userId: "2002", params: { j: 1 } }, {}],
    [512, { callId: 888, hostCall: 1001 }, {}],
    [513, G, {}],
    [12434, { groupId: 3003, callId: 888 }, {}],
    [514, G, {}],
    [12447, { callId: 888 }, {}],
    [999, { anything: 1 }, { ignored: true }],
    [406, P, {}, "boom"],
    [401, { calleeId: ALICE }, {}, "Missing voice_call service URL"],
];
const signals = [];
let seq = 100;
for (const [type, params, response, error] of signalCases) {
    const { controller, state } = makeController();
    state.response = response;
    state.error = error ?? null;
    const msg = { type: "sendSignal", command: type, data: { seqId: seq++, params } };
    await controller.handleIpcMessage(msg);
    signals.push({ msg: JSON.parse(S(msg)), response: response === undefined ? null : response, error: error ?? null, sent: state.sent, calls: state.calls, events: state.events.filter((e) => e.event !== "signal_response" || true) });
}
// Variants of the envelope: type taken from data.type, params missing (data is the params), seqId missing.
{
    const { controller, state } = makeController();
    state.response = { ok: true };
    const msgs = [
        { type: "sendSignal", data: { type: 406, seqId: 1, calleeId: ALICE, callId: 5 } },
        { type: "sendSignal", command: "407", data: { params: S({ callerId: ALICE, callId: 6 }) } },
        { type: "sendSignal", command: 0, data: {} },
        { type: "sendSignal" },
    ];
    for (const msg of msgs) {
        const before = state.sent.length;
        const callsBefore = state.calls.length;
        await controller.handleIpcMessage(msg);
        signals.push({ msg, response: state.response, error: null, sent: state.sent.slice(before), calls: state.calls.slice(callsBefore), events: [] });
    }
}

// --- other IPC messages on one controller.
const ipc = [];
{
    const { controller, state } = makeController({ displayName: "Tester", avatar: "https://a/me.jpg" });
    const msgs = [
        { type: "request", command: "getAliasName", data: { uid: ALICE, name: "Alice" } },
        { type: "getAliasName", data: { uid: 5 } },
        { type: "request", command: "getAliasName" },
        { type: "endCall", data: { reason: "hangup", duration: 3 } },
        { type: "update", command: "endCall", data: null },
        { type: "stats", data: { bitrate: 1 } },
        { type: "x", command: "stats" },
        { type: "unknown", data: 1 },
        { type: "ready" },
        { type: "ready" },
    ];
    for (const msg of msgs) {
        const before = state.sent.length;
        const evBefore = state.events.length;
        await controller.handleIpcMessage(msg);
        ipc.push({ msg, sent: state.sent.slice(before), events: state.events.slice(evBefore) });
    }
}

// --- forwardCallEvent: a sequence on one controller (the ring_ring memory matters).
const forward = [];
{
    const { controller, state } = makeController();
    const events = [
        [{ params: S({ id: 1, uidN: ALICE, rtpIP: "1.1.1.1:1" }) }, "request", "voip"],
        [{ callId: 1, codec: "[c]", params: { a: 1 } }, "answer", "voip"],
        [{ callId: 1, params: S({ a: 2 }) }, "answer", "voip"],
        [{ call_id: 2 }, "ringring", "voip"],
        [{ id: 2, params: { b: 1 } }, "answer", ""],
        [{ callId: 2 }, "end", "voip"],
        [{ callId: 2 }, "endcall", "voip"],
        [{ callId: 3 }, "answerack", "voip"],
        [{ callId: 4, hostCall: 1001, groupId: 3003 }, "group_request", "voip"],
        [{ callId: 4 }, "group_ringring", "voip"],
        [{ callId: 4 }, "group_end", "voip"],
        [{ callId: 4 }, "group_endcall", "custom"],
        [{}, "answer", "voip"],
        [{ callId: 5 }, "answer", "voip"],
        [{ callId: 6, extra: [1, 2] }, "onoff_camera", "voip"],
    ];
    for (const [data, act, actType] of events) {
        const before = state.sent.length;
        const evBefore = state.events.length;
        const event = initializeCallEvent(data, act, actType);
        controller.forwardCallEvent(event);
        forward.push({ data, act, actType, sent: state.sent.slice(before), events: state.events.slice(evBefore) });
    }
}

// --- makeGroupCall (IPC request).
const groupCalls = [];
{
    const { controller, state } = makeController();
    const cases = [
        { groupId: 3003, partners: [1002, "1003"] },
        { groupId: "3003", groupName: "Team", groupAvatar: "g.jpg", isVideoCall: true, members: [{ id: 1002, name: "Bob", avatar: "b.jpg" }, { id: "1003" }] },
        { groupId: "3003", callType: 6, isVideoCall: false },
        { groupId: "3003", callType: 5, isVideoCall: true, members: [], partners: ["9"] },
        { groupId: "3003", callType: 3 },
    ];
    for (const options of cases) {
        const before = state.sent.length;
        controller.makeGroupCall(options);
        groupCalls.push({ options, sent: state.sent.slice(before) });
    }
}

write("controller_golden.json", { context: { uid: ME, API_VERSION: 671, language: "en" }, signals, ipc, forward, groupCalls });
