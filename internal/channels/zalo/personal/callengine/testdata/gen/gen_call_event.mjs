// Golden vectors for call_event.go (models/CallEvent.js initializeCallEvent,
// ZaloRtcSession.js parseIncomingCallEvent) and for the JS-semantics helpers
// in jsvalue.go.
import { enc, load, write } from "./lib.mjs";

const { parseIncomingCallEvent } = await load("call-engine/ZaloRtcSession.js");
const { initializeCallEvent } = await load("models/CallEvent.js");

const SRTP_KEY = "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIzNDU2"; // 44 chars
const S = JSON.stringify;

const ME = "5550001112223334445"; // local Zalo UID
const ALICE = "6660001112223334445";
const BOB = "7770001112223334445";
const CAROL = "8880001112223334445";

// [name, event (whole event or bare data), localUid]
const parseCases = [
    ["one_to_one_params_string", {
        type: "request", act: "request", act_type: "voip",
        data: {
            params: S({ id: 123456789, uidN: ALICE, Dname: "Alice", avatar: "https://a/alice.jpg", uidFrom: 1001, uidTo: 2002,
                rtpIP: "1.2.3.4:5000", rtcpIP: "1.2.3.4:5001", codec: '[{"name":"opus/16000/1","payload":112}]', zrtpKey: "zk", callType: 0,
                extendData: S({ callType: 0, srtpMode: 0, serverAddr: [{ rtp: "9.9.9.9:1", rtcp: "9.9.9.9:2" }] }) }),
        },
    }, ME],
    ["one_to_one_video_object_params", {
        act: "request",
        data: {
            callId: "987654321", callerId: ALICE, callerName: "Alice A", callerAvatar: "ava",
            params: { fromId: "1001", receiverId: "2002", servers: [{ rtpaddr: "5.6.7.8:9000", rtcpaddr: "5.6.7.8:9001" }],
                extendData: { callType: 1, video: { codec: [{ name: "h264", payload: 97 }] }, srtpKey: SRTP_KEY, srtpMode: "1", zrtpKey: "ext-zk", sessId: "ext_sess" } },
        },
    }, ME],
    ["bare_data_no_wrapper", {
        act: "request", call_id: 55, uidFrom: "3003", uidTo: 4004, name: "Bare", rtpAddress: "10.0.0.1:7000", session: "bare_sess", codec: "[]",
    }, undefined],
    ["data_string_json", {
        act: "request", data: { id: 77, data: S({ uidN: BOB, rtpServer: "host.example:1234", callSetting: S({ session: "cs_sess", servers: [{ rtp: "8.8.8.8:53", rtcp: "8.8.4.4:53" }], srtpMode: 1, enc: { key: SRTP_KEY, noSeq: 0, audSrtpNoSeq: 1 } }) }) },
    }, ME],
    ["rtp_arrays_in_extend", {
        act: "request", data: { callId: 9, uidN: ALICE, params: S({ extendData: S({ rtp: [{ ip: "1.1.1.1", port: 1111 }], rtcp: [{ ip: "2.2.2.2", port: 2222 }], callType: 3 }) }) },
    }, ME],
    ["rtp_array_in_params_no_rtcp", {
        act: "request", data: { callId: 9, uidN: ALICE, params: { rtp: [{ ip: "1.1.1.1", port: "1111" }], servers: "not json" } },
    }, ME],
    ["no_address_at_all", { act: "request", data: { callId: 10, uidN: ALICE } }, ME],
    ["address_without_port_and_bad_port", { act: "request", data: { callId: 10, uidN: ALICE, rtpAddress: "relay.zalo", rtcpAddress: "relay.zalo:abc" } }, ME],
    ["ipv6_like_address", { act: "request", data: { callId: 10, uidN: ALICE, rtpAddress: "::FFFF:1.2.3.4:5000" } }, ME],
    ["empty_event", {}, undefined],
    ["data_is_null", { act: "request", data: null, callId: 3 }, ME],
    ["params_null", { act: "request", data: { callId: 3, params: null, uidN: ALICE } }, ME],
    ["numeric_caller_mapped_via_noise", {
        act: "request", data: { callId: 11, uidFrom: 1001, mapNoiseId: { [ALICE]: 1001, [ME]: 2002 } },
    }, ME],
    ["group_request_full", {
        type: "group_request", act: "group_request", act_type: "voip",
        data: {
            callId: 424242, hostCall: 1001, groupId: 3003, groupNoiseId: "9990001112223334445", groupName: "Team", groupAvatar: "https://g/team.jpg",
            uidN: ALICE, Dname: "Alice", avatar: "https://a/alice.jpg", callType: 6,
            mapNoiseId: { [ALICE]: 1001, [BOB]: 1002, [ME]: 2002, [CAROL]: "1003" },
            partnerInfo: [
                { id: BOB, name: "Bob", avatar: "bob.jpg", state: 2, extra: { a: 1 } },
                { userId: 1003, dName: "Carol", zpw_avatar: "carol.jpg", callstate: "3" },
                { id: 2002, name: "Me" },
            ],
            params: S({ data: S({ hostCall: 1001, groupId: 3003, groupName: "Inner Team", callSetting: S({ session: "grp_sess", servers: S([{ rtpaddr: "7.7.7.7:7000", rtcpaddr: "7.7.7.7:7001" }]), srtpNoSeq: 1 }) }) }),
        },
    }, ME],
    ["group_reverse_map_and_partner_strings", {
        act: "group_request",
        data: {
            id: 31337, hostCall: "1001", groupId: "4000000000", callType: 5,
            mapNoiseId: { 1001: ALICE, 1002: BOB, 2002: ME },
            partners: ["1002", 1001, BOB, " ", "", CAROL, 2002, "5005"],
            uidFrom: 1001, uidTo: 2002, rtpIP: "3.3.3.3:3000",
        },
    }, ME],
    ["group_noise_id_json_string", {
        act: "group_request",
        data: { callId: 5, params: S({ hostCall: 1001, data: S({ noiseId: S([ALICE, BOB, ME]), hostCall: 1001, groupId: "777", mapNoiseId: { [ALICE]: 1001, [BOB]: 1002 } }) }) },
    }, ME],
    ["group_caller_gets_host_voip_id", {
        act: "group_request",
        data: { callId: 6, uidN: ALICE, hostCall: 1001, groupNoiseId: "9990001112223334445", partners: [BOB], name: "Alice", groupName: "G" },
    }, ME],
    ["group_detected_by_call_type_only", { act: "request", data: { callId: 7, uidN: ALICE, callType: 5 } }, ME],
    ["group_partner_edge_cases", {
        act: "group_request",
        data: {
            callId: 8, hostCall: 1001, groupId: 3003,
            mapNoiseId: { [ALICE]: 1001, [BOB]: 1002, weird: "abc", [CAROL]: 0, "12345": "short", "99999999999": 7 },
            partnerInfo: [
                { uid: ALICE, id: 1001, name: 5, state: null },
                { noiseId: BOB, userId: "1002", displayName: "Bob B", callState: 4 },
                { id: "1002" },
                { id: "abc" },
                { id: "" },
                {},
                null,
                [1, 2],
                true,
                { id: "42", Dname: "Forty Two", state: "x" },
                { id: 4294967296 },
                { id: -5 },
            ],
        },
    }, ME],
    ["group_local_removed_by_receiver_id", {
        act: "group_request",
        data: { callId: 12, hostCall: 1001, groupId: 3003, receiverId: 2002, partnerInfo: [{ id: "2002" }, { userId: 2002, id: "x" }, { id: BOB }], mapNoiseId: { [BOB]: 1002, [CAROL]: 2002 } },
    }, ME],
    ["group_without_local_uid", {
        act: "group_request",
        data: { callId: 13, hostCall: 1001, groupId: 3003, uidTo: 2002, mapNoiseId: { [ALICE]: 1001, [ME]: 2002 }, partnerInfo: [{ id: ME }] },
    }, undefined],
    ["srtp_in_top_level_enc", {
        act: "request", enc: S({ srtpKey: SRTP_KEY, enable: 2, srtpNoSeq: "0" }), data: { callId: 14, uidN: ALICE },
    }, ME],
    ["srtp_in_zrtc_config", {
        act: "request", data: { callId: 15, uidN: ALICE, callSetting: { zrtcConfig: S({ masterKey: SRTP_KEY, vidSrtpNoSeq: 1, audSrtpNoSeq: 0, srtpMode: 3 }) } },
    }, ME],
    ["srtp_key_too_short", { act: "request", data: { callId: 16, uidN: ALICE, params: { extendData: { srtpKey: "short", encKey: "alsoshort" } } } }, ME],
    ["codec_fallbacks", { act: "request", data: { callId: 17, uidN: ALICE, codec: "raw-codec", params: { codec: "[]" } } }, ME],
    ["sess_id_from_extend", { act: "group_request", data: { callId: 18, params: { extendData: { sessId: "from_ext", callId: 99 } } } }, ME],
    ["truthy_falsy_group_flags", { act: "request", data: { callId: 19, uidN: ALICE, groupId: 0, groupNoiseId: "", hostCall: null, params: { hostCall: 0 } } }, ME],
    ["inner_data_same_string_as_raw_data", { act: "request", data: { callId: 20, uidN: ALICE, data: "same", params: { data: "same", hostCall: "" } } }, ME],
    ["act_from_data", { data: { act: "group_request", callId: 21, hostCall: 77 } }, ME],
    ["non_string_act", { act: 5, data: { act: "request", callId: 22, uidN: ALICE } }, ME],
    ["caller_name_number_and_bool", { act: "request", data: { callId: 23, uidN: 1234567890, Dname: 42, avatar: false, uidTo: "abc" } }, ME],
    ["ids_as_floats_and_strings", { act: "request", data: { callId: "24", uidN: ALICE, uidFrom: "0x10", uidTo: " 77 ", receiverId: "88" } }, ME],
    ["local_uid_numeric_string", { act: "request", data: { callId: 25, uidN: ALICE } }, "123456"],
];

const parse = parseCases.map(([name, event, localUid]) => {
    const res = parseIncomingCallEvent(structuredClone(event), localUid);
    const { rawEvent, ...rest } = res;
    return { name, event, localUid: localUid ?? null, result: enc(rest) };
});

const initCases = [
    [{ params: S({ callId: 5, uidN: ALICE }) }, "request", "voip"],
    [{ call_id: "6", uidFrom: 1001, params: { id: 9 } }, "ringring", "voip"],
    [{ id: 7, fromId: null, callId: undefined }, "answer", "voip"],
    [{ callId: 8, callerId: "x", uidN: "y" }, "end_call", "voip"],
    [{ params: "not json" }, "group_sharescreen", "voip"],
    [{ params: "[1,2]" }, "group_join", ""],
    [{ params: S({ uidFrom: 0 }) }, "whatever", "voip"],
    [{ id: 0, params: S({ call_id: -1 }) }, "cancel", "voip"],
    [{}, "group_endcall", "voip"],
];
const acts = ["request", "answer", "answer_ack", "answerack", "cancel", "end", "endcall", "end_call", "ringring", "ring_ring", "onoff_camera",
    "mute_audio", "audio_to_video", "share_screen", "group_sharescreen", "group_request", "group_ring_ring", "group_ringring", "group_answer",
    "group_answer_ack", "group_answerack", "group_cancel", "group_end_call", "group_endcall", "group_end", "group_add_user", "group_join_call",
    "group_join", "group_notify", "group_broadcast", "group_broadcast_config", "zzz", ""];
const init = initCases.map(([data, act, actType]) => ({ data: enc(data), act, actType, result: enc(initializeCallEvent(data, act, actType)) }));
const actTypes = acts.map((act) => ({ act, type: initializeCallEvent({}, act, "voip").type }));

// JS semantics: String(v), Number(v), Boolean(v), JSON round trip.
const values = [null, true, false, 0, -0, 1, -1, 1.5, 1e21, 1e-7, 123456789012, 0.000001, 4294967295, "", " ", "abc", "42", " 42 ", "4.2e1", "0x1f", "0b11", "0o17",
    "-0x1f", "1_000", "Infinity", "-Infinity", "+Infinity", "NaN", "1e999", ".5", "5.", "+.5e-1", "1,2", "12px", "\t\n7\r", [], [5], ["7"], [1, 2], [null], [[]], {}, { a: 1 }];
const numStr = (n) => (Number.isFinite(n) ? n : String(n));
const coercions = values.map((v) => ({ json: S(v), string: String(v), number: numStr(Number(v)), truthy: Boolean(v), uint32: Number(v) >>> 0 }));
const parseInts = ["42", "  42abc", "-7.9", "+3", "abc", "", "0x10", "1e3", " \n12"].map((s) => ({ in: s, out: numStr(Number.parseInt(s, 10)) }));
const roundTrips = [
    '{"b":1,"a":2,"10":"x","2":"y","01":"z","4294967295":"big","4294967294":"idx","-1":"neg","1.5":"f"}',
    '{"a":{"2":1,"1":2,"x":[{"9":1,"8":2}]},"a2":"<>&\\u2028\\u00e9\\ud83d\\ude00\\"\\\\\\/\\b\\f\\n\\r\\t\\u0001"}',
    '{"dup":1,"other":2,"dup":3}',
    '[1,2.50,-0,1E3,1e-7,9007199254740991,0.1,true,false,null,""]',
    ' { "sp" : [ ] , "o" : { } } ',
].map((text) => ({ text, json: S(JSON.parse(text)) }));

write("call_event_golden.json", { parse, init, actTypes, coercions, parseInts, roundTrips });
