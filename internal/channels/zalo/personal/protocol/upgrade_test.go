package protocol

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// fakeZalo is a minimal stand-in for Zalo's HTTP services. It decrypts the
// `params` of each request with the session key and answers with an encrypted
// envelope, exactly like the real endpoints.
type fakeZalo struct {
	t      *testing.T
	key    []byte
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []fakeCall
	handle func(path string, params map[string]any) (data any, innerCode int)
}

type fakeCall struct {
	Method string
	Path   string
	Query  url.Values
	Params map[string]any
	Body   []byte // multipart body for uploads
}

func newFakeZalo(t *testing.T) (*fakeZalo, *Session) {
	t.Helper()
	key := []byte("0123456789abcdef")
	f := &fakeZalo{t: t, key: key}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)

	sess := NewSession()
	sess.UID = "1000"
	sess.IMEI = "imei-test"
	sess.SecretKey = base64.StdEncoding.EncodeToString(key)
	sess.LoginInfo = &LoginInfo{UID: "1000"}
	all := map[string][]string{}
	for _, k := range []string{"chat", "group", "file", "profile", "group_poll", "reaction"} {
		all[k] = []string{f.srv.URL}
	}
	raw, _ := json.Marshal(all)
	if err := json.Unmarshal(raw, &sess.LoginInfo.ZpwServiceMapV3); err != nil {
		t.Fatal(err)
	}
	return f, sess
}

func (f *fakeZalo) serve(w http.ResponseWriter, r *http.Request) {
	call := fakeCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()}
	enc := r.URL.Query().Get("params")
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		call.Body, _ = io.ReadAll(r.Body)
	} else if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if v := r.PostForm.Get("params"); v != "" {
			enc = v
		}
	}
	if enc != "" {
		plain, err := DecodeAESCBC(f.key, enc)
		if err != nil {
			f.t.Errorf("fake zalo: cannot decrypt params for %s: %v", r.URL.Path, err)
		}
		_ = json.Unmarshal(plain, &call.Params)
	}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()

	var data any = map[string]any{"msgId": 987654321}
	innerCode := 0
	if f.handle != nil {
		data, innerCode = f.handle(r.URL.Path, call.Params)
	}
	inner, _ := json.Marshal(map[string]any{"error_code": innerCode, "error_message": "inner", "data": data})
	encResp, err := EncodeAESCBC(f.key, string(inner), false)
	if err != nil {
		f.t.Fatal(err)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"error_code": 0, "data": encResp})
}

func (f *fakeZalo) last() fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		f.t.Fatal("fake zalo: no calls recorded")
	}
	return f.calls[len(f.calls)-1]
}

func textMsg(msgID, cliID, from, to, text string) TMessage {
	return TMessage{MsgID: msgID, CliMsgID: cliID, UIDFrom: from, IDTo: to, TS: "1700000000000",
		MsgType: "webchat", Content: Content{String: &text}}
}

func TestSendText_PlainKeepsOriginalWireFormat(t *testing.T) {
	f, sess := newFakeZalo(t)

	id, err := SendMessage(context.Background(), sess, "2000", ThreadTypeUser, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if id != "987654321" {
		t.Errorf("msgId = %q", id)
	}
	c := f.last()
	if c.Path != "/api/message/sms" || c.Method != http.MethodPost {
		t.Errorf("DM send went to %s %s", c.Method, c.Path)
	}
	if c.Query.Get("nretry") != "0" || c.Query.Get("zpw_ver") != "671" || c.Query.Get("zpw_type") != "30" {
		t.Errorf("unexpected query: %v", c.Query)
	}
	if c.Params["message"] != "hello" || c.Params["toid"] != "2000" || c.Params["imei"] != "imei-test" {
		t.Errorf("unexpected DM params: %v", c.Params)
	}
	if _, has := c.Params["qmsgId"]; has {
		t.Error("plain message must not carry quote fields")
	}

	if _, err := SendMessage(context.Background(), sess, "g1", ThreadTypeGroup, "hi group"); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	if c.Path != "/api/group/sendmsg" {
		t.Errorf("group send went to %s", c.Path)
	}
	if c.Params["grid"] != "g1" || c.Params["visibility"] != float64(0) {
		t.Errorf("unexpected group params: %v", c.Params)
	}
	if _, has := c.Params["imei"]; has {
		t.Error("group text send must not carry imei")
	}
}

func TestSendText_APIVersionOverride(t *testing.T) {
	f, sess := newFakeZalo(t)
	sess.APIVersion = 689
	if _, err := SendMessage(context.Background(), sess, "2000", ThreadTypeUser, "x"); err != nil {
		t.Fatal(err)
	}
	if got := f.last().Query.Get("zpw_ver"); got != "689" {
		t.Errorf("zpw_ver = %q, want 689", got)
	}
}

func TestSendText_QuoteDM(t *testing.T) {
	f, sess := newFakeZalo(t)
	q := textMsg("111", "222", "2000", "1000", "original")
	q.TTL = 0

	if _, err := SendText(context.Background(), sess, "2000", ThreadTypeUser, "reply", SendOptions{Quote: &q}); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Path != "/api/message/quote" {
		t.Fatalf("quote DM went to %s", c.Path)
	}
	want := map[string]any{
		"message": "reply", "toid": "2000", "imei": "imei-test",
		"qmsgOwner": "2000", "qmsgId": "111", "qmsgCliId": "222",
		"qmsgType": float64(1), "qmsgTs": "1700000000000", "qmsg": "original",
	}
	for k, v := range want {
		if c.Params[k] != v {
			t.Errorf("param %s = %v, want %v", k, c.Params[k], v)
		}
	}
	if _, has := c.Params["qmsgAttach"]; has {
		t.Error("DM quote must not carry qmsgAttach")
	}
}

func TestSendText_QuoteGroupAttachment(t *testing.T) {
	f, sess := newFakeZalo(t)
	q := TMessage{MsgID: "111", CliMsgID: "222", UIDFrom: "2000", IDTo: "g1", TS: "1",
		MsgType: "chat.photo", Content: Content{Raw: json.RawMessage(`{"href":"https://x/a.jpg","thumb":"https://x/t.jpg"}`)}}

	if _, err := SendText(context.Background(), sess, "g1", ThreadTypeGroup, "nice", SendOptions{Quote: &q}); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Path != "/api/group/quote" {
		t.Fatalf("quote group went to %s", c.Path)
	}
	if c.Params["qmsgType"] != float64(32) || c.Params["qmsg"] != "" || c.Params["grid"] != "g1" {
		t.Errorf("unexpected params: %v", c.Params)
	}
	attach, _ := c.Params["qmsgAttach"].(string)
	var obj map[string]string
	if err := json.Unmarshal([]byte(attach), &obj); err != nil {
		t.Fatalf("qmsgAttach is not JSON: %q", attach)
	}
	if obj["oriUrl"] != "https://x/a.jpg" || obj["normalUrl"] != "https://x/a.jpg" || obj["thumbUrl"] != "https://x/t.jpg" {
		t.Errorf("qmsgAttach = %v", obj)
	}
}

func TestSendText_GroupMention(t *testing.T) {
	f, sess := newFakeZalo(t)
	opts := SendOptions{Mentions: []OutMention{{UID: "2000", Pos: 0, Len: 4}, {UID: "bad", Pos: 50, Len: 3}}}
	if _, err := SendText(context.Background(), sess, "g1", ThreadTypeGroup, "@Anh hello", opts); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Path != "/api/group/mention" {
		t.Fatalf("mention went to %s", c.Path)
	}
	var mentions []map[string]any
	if err := json.Unmarshal([]byte(c.Params["mentionInfo"].(string)), &mentions); err != nil {
		t.Fatal(err)
	}
	if len(mentions) != 1 || mentions[0]["uid"] != "2000" || mentions[0]["type"] != float64(0) {
		t.Errorf("mentionInfo = %v (out-of-range mention must be dropped)", mentions)
	}

	// Mentions are group-only: a DM with mentions is a plain message.
	if _, err := SendText(context.Background(), sess, "2000", ThreadTypeUser, "@Anh hello", opts); err != nil {
		t.Fatal(err)
	}
	if c := f.last(); c.Path != "/api/message/sms" || c.Params["mentionInfo"] != nil {
		t.Errorf("DM with mentions: path=%s mentionInfo=%v", c.Path, c.Params["mentionInfo"])
	}
}

func TestCanQuote(t *testing.T) {
	ok := textMsg("1", "2", "a", "b", "t")
	poll := ok
	poll.MsgType = "group.poll"
	noCli := ok
	noCli.CliMsgID = ""
	webchatObj := TMessage{MsgID: "1", CliMsgID: "2", MsgType: "webchat", Content: Content{Raw: json.RawMessage(`{}`)}}
	for name, tc := range map[string]struct {
		m    *TMessage
		want bool
	}{"text": {&ok, true}, "poll": {&poll, false}, "no cliMsgId": {&noCli, false}, "webchat object": {&webchatObj, false}, "nil": {nil, false}} {
		if got := CanQuote(tc.m); got != tc.want {
			t.Errorf("CanQuote(%s) = %v, want %v", name, got, tc.want)
		}
	}
}

func TestAPIError_CarriesCodeAndMeaning(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(string, map[string]any) (any, int) { return nil, 127 }

	_, err := SendMessage(context.Background(), sess, "2000", ThreadTypeUser, "x")
	if err == nil {
		t.Fatal("expected error")
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 127 {
		t.Fatalf("error is not APIError 127: %v", err)
	}
	if !IsNotDelivered(err) || !IsThrottled(err) {
		t.Error("127 must be classified as not delivered and throttled")
	}
	if !strings.Contains(err.Error(), "error code 127") || !strings.Contains(err.Error(), "not delivered") {
		t.Errorf("error text lacks code/meaning: %v", err)
	}
	if IsNotDelivered(errors.New("timeout")) {
		t.Error("a plain error must not be treated as not-delivered")
	}
}

func TestAddReaction(t *testing.T) {
	f, sess := newFakeZalo(t)
	if err := AddReaction(context.Background(), sess, "g1", ThreadTypeGroup, "9007199254740993", "1700000000001", ReactionLike); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Path != "/api/group/reaction" || c.Params["grid"] != "g1" || c.Params["imei"] != "imei-test" {
		t.Fatalf("unexpected reaction call: %s %v", c.Path, c.Params)
	}
	list := c.Params["react_list"].([]any)
	message := list[0].(map[string]any)["message"].(string)
	// The message ID exceeds 2^53: it must be written as an exact integer literal.
	if !strings.Contains(message, `"gMsgID":9007199254740993`) || !strings.Contains(message, `"rType":3`) || !strings.Contains(message, `"rIcon":"/-strong"`) {
		t.Errorf("reaction message = %s", message)
	}

	if err := AddReaction(context.Background(), sess, "2000", ThreadTypeUser, "5", "6", ReactionNone); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	message = c.Params["react_list"].([]any)[0].(map[string]any)["message"].(string)
	if c.Path != "/api/message/reaction" || c.Params["toid"] != "2000" || !strings.Contains(message, `"rType":-1`) {
		t.Errorf("clear reaction: %s %s", c.Path, message)
	}

	if err := AddReaction(context.Background(), sess, "2000", ThreadTypeUser, "abc", "6", ReactionLike); err == nil {
		t.Error("non-numeric msgId must be rejected")
	}
}

func TestSendSeenEvent(t *testing.T) {
	f, sess := newFakeZalo(t)
	m := textMsg("111", "222", "2000", "1000", "hi") // idTo is this account → "0" on the wire

	if err := SendSeenEvent(context.Background(), sess, ThreadTypeUser, []TMessage{m}); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Path != "/api/message/seenv2" || c.Query.Get("nretry") != "0" {
		t.Fatalf("seen DM: %s %v", c.Path, c.Query)
	}
	var infos struct {
		SenderID string           `json:"senderId"`
		Data     []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(c.Params["msgInfos"].(string)), &infos); err != nil {
		t.Fatal(err)
	}
	if infos.SenderID != "2000" || len(infos.Data) != 1 {
		t.Fatalf("msgInfos = %+v", infos)
	}
	d := infos.Data[0]
	if d["cmi"] != "222" || d["gmi"] != "111" || d["si"] != "2000" || d["di"] != "0" || d["mt"] != "webchat" {
		t.Errorf("receipt entry = %v", d)
	}

	g := textMsg("5", "6", "2000", "g1", "hi")
	if err := SendSeenEvent(context.Background(), sess, ThreadTypeGroup, []TMessage{g}); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	if c.Path != "/api/group/seenv2" || c.Params["imei"] != "imei-test" || !strings.Contains(c.Params["msgInfos"].(string), `"grid":"g1"`) {
		t.Errorf("seen group: %s %v", c.Path, c.Params)
	}

	other := textMsg("7", "8", "3000", "1000", "x")
	if err := SendSeenEvent(context.Background(), sess, ThreadTypeUser, []TMessage{m, other}); err == nil {
		t.Error("messages from different threads must be rejected")
	}
}

func TestUploadChunked(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(_ string, p map[string]any) (any, int) {
		if p["chunkId"] == p["totalChunk"] {
			return map[string]any{"fileId": "777", "finished": 1}, 0
		}
		return map[string]any{"fileId": "-1", "finished": 0}, 0
	}
	data := []byte(strings.Repeat("a", 25))

	// Unknown chunk size → one request, as before the upgrade.
	if _, err := uploadChunked(context.Background(), sess, "upload file", "asyncfile/upload", "2000", ThreadTypeUser, "f.bin", data, 42); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].Params["totalChunk"] != float64(1) || f.calls[0].Path != "/api/message/asyncfile/upload" || f.calls[0].Query.Get("type") != "2" {
		t.Fatalf("single chunk: %d calls, %v", len(f.calls), f.calls[0].Params)
	}

	// Server-provided chunk size → ceil(25/10) = 3 sequential chunks.
	f.calls = nil
	sess.Settings = &Settings{}
	sess.Settings.Features.Sharefile.ChunkSizeFile = 10
	plain, err := uploadChunked(context.Background(), sess, "upload file", "asyncfile/upload", "g1", ThreadTypeGroup, "f.bin", data, 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 3 {
		t.Fatalf("want 3 chunk requests, got %d", len(f.calls))
	}
	for i, c := range f.calls {
		if c.Params["chunkId"] != float64(i+1) || c.Params["totalChunk"] != float64(3) || c.Params["totalSize"] != float64(25) || c.Params["clientId"] != float64(42) || c.Params["grid"] != "g1" {
			t.Errorf("chunk %d params = %v", i+1, c.Params)
		}
		if c.Path != "/api/group/asyncfile/upload" || c.Query.Get("type") != "11" {
			t.Errorf("chunk %d: %s type=%s", i+1, c.Path, c.Query.Get("type"))
		}
	}
	if n := strings.Count(string(f.calls[2].Body), "a"); n < 5 {
		t.Errorf("last chunk should carry the 5-byte tail, body has %d", n)
	}
	if !strings.Contains(string(plain), `"777"`) {
		t.Errorf("result should come from the final chunk: %s", plain)
	}
}

func TestUploadLimitFromSettings(t *testing.T) {
	sess := NewSession()
	if got := uploadLimit(sess); got != maxUploadSize {
		t.Errorf("fallback limit = %d", got)
	}
	sess.Settings = &Settings{}
	sess.Settings.Features.Sharefile.MaxSizeShareFile = 1024
	if got := uploadLimit(sess); got != 1024*1024*1024 {
		t.Errorf("limit from settings = %d", got)
	}
}

func TestSharefileSettings_TolerantDecode(t *testing.T) {
	var s Settings
	raw := `{"features":{"socket":{"ping_interval":1000},"sharefile":{"chunk_size_file":"3145728","max_size_share_file_v3":1024,"max_file":50,"restricted_ext_file":["exe"],"weird":{"a":1}}}}`
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	sf := s.Features.Sharefile
	if sf.ChunkSizeFile != 3145728 || sf.MaxSizeShareFile != 1024 || sf.MaxFile != 50 || len(sf.RestrictedExtFile) != 1 {
		t.Errorf("sharefile = %+v", sf)
	}
	// A malformed block must not break settings (and therefore login).
	if err := json.Unmarshal([]byte(`{"features":{"socket":{"ping_interval":5},"sharefile":"oops"}}`), &s); err != nil {
		t.Fatalf("malformed sharefile broke settings decode: %v", err)
	}
	if s.Features.Socket.PingInterval != 5 {
		t.Error("socket settings lost")
	}
}

func TestServiceMap_CapturesAllKeys(t *testing.T) {
	var li LoginInfo
	raw := `{"uid":"1","zpw_service_map_v3":{"chat":["https://c"],"group":["https://g"],"reaction":["https://r"],"odd":123}}`
	if err := json.Unmarshal([]byte(raw), &li); err != nil {
		t.Fatal(err)
	}
	sm := &li.ZpwServiceMapV3
	if sm.Service("reaction") != "https://r" || sm.Service("chat") != "https://c" || len(sm.Chat) != 1 {
		t.Errorf("service map = %+v", sm)
	}
	if sm.Service("missing") != "" || sm.Service("odd") != "" {
		t.Error("unknown / malformed keys must resolve to empty")
	}
	// Struct-literal maps (no All) keep working.
	lit := &ZpwServiceMapV3{File: []string{"https://f"}}
	if lit.Service("file") != "https://f" {
		t.Error("named-field fallback broken")
	}
}

func TestFetchGroupMembers(t *testing.T) {
	f, sess := newFakeZalo(t)
	f.handle = func(path string, p map[string]any) (any, int) {
		switch path {
		case "/api/group/getgi/v2":
			return map[string]any{
				"name": "Nhóm A", "totalMember": 3, "creatorId": "10",
				"adminIds":    []string{"20"},
				"memberIds":   []string{"10", "20_5", "uid:30"},
				"currentMems": []map[string]any{{"id": "10", "dName": "Chủ nhóm"}},
			}, 0
		case "/api/social/group/members":
			return map[string]any{"profiles": map[string]any{
				"20": map[string]any{"id": "20", "displayName": "Phó nhóm", "zaloName": "pho"},
			}}, 0
		}
		return nil, 114
	}
	detail, err := FetchGroupMembers(context.Background(), sess, "g1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Name != "Nhóm A" || len(detail.Members) != 3 {
		t.Fatalf("detail = %+v", detail)
	}
	byID := map[string]GroupMemberInfo{}
	for _, m := range detail.Members {
		byID[m.UserID] = m
	}
	if !byID["10"].IsCreator || byID["10"].DisplayName != "Chủ nhóm" {
		t.Errorf("creator = %+v", byID["10"])
	}
	if !byID["20"].IsAdmin || byID["20"].DisplayName != "Phó nhóm" {
		t.Errorf("admin (id with _version suffix) = %+v", byID["20"])
	}
	if _, ok := byID["30"]; !ok {
		t.Error("uid: prefix not normalised")
	}
	// Only profiles missing from currentMems are requested, with the _0 suffix.
	var profileCall fakeCall
	for _, c := range f.calls {
		if c.Path == "/api/social/group/members" {
			profileCall = c
		}
	}
	if profileCall.Method != http.MethodGet {
		t.Errorf("member profiles must be a GET, got %s", profileCall.Method)
	}
	got, _ := json.Marshal(profileCall.Params["friend_pversion_map"])
	if string(got) != `["20_0","30_0"]` {
		t.Errorf("friend_pversion_map = %s", got)
	}
	if first := f.calls[0]; first.Method != http.MethodPost || first.Params["grid"] != "g1" {
		t.Errorf("getgi/v2 must be POST {grid}: %s %v", first.Method, first.Params)
	}
}

func TestParseUndoAndReaction(t *testing.T) {
	if _, _, ok := parseUndo(Content{Raw: json.RawMessage(`{"href":"x"}`)}); ok {
		t.Error("an attachment is not an undo")
	}
	text := "hi"
	if _, _, ok := parseUndo(Content{String: &text}); ok {
		t.Error("text is not an undo")
	}
	msgID, cliID, ok := parseUndo(Content{Raw: json.RawMessage(`{"globalMsgId":9007199254740993,"cliMsgId":"55","deleteMsg":1}`)})
	if !ok || msgID != "9007199254740993" || cliID != "55" {
		t.Errorf("parseUndo = %q %q %v", msgID, cliID, ok)
	}

	// Reaction content arrives as a JSON string holding an object.
	r := reactionFrame{UIDFrom: "2000", IDTo: "g1",
		Content: json.RawMessage(`"{\"rIcon\":\"/-heart\",\"rMsg\":[{\"gMsgID\":123,\"cMsgID\":456}]}"`)}
	ev, ok := r.toEvent("1000", true)
	if !ok || ev.Kind != EventReaction || ev.ThreadID != "g1" || ev.ThreadType != ThreadTypeGroup || ev.Icon != "/-heart" || ev.MsgID != "123" || ev.CliMsgID != "456" || ev.IsSelf {
		t.Errorf("reaction event = %+v", ev)
	}
	self := reactionFrame{UIDFrom: "0", IDTo: "2000", Content: json.RawMessage(`{"rIcon":""}`)}
	ev, ok = self.toEvent("1000", false)
	if !ok || !ev.IsSelf || ev.ActorID != "1000" || ev.ThreadID != "2000" {
		t.Errorf("self reaction event = %+v", ev)
	}
}

func TestGroupEventIsSelf(t *testing.T) {
	thread, self, actor := groupEventIsSelf("1000", json.RawMessage(`{"groupId":"g1","sourceId":"2000","updateMembers":[{"id":"1000","dName":"me"}]}`))
	if thread != "g1" || !self || actor != "2000" {
		t.Errorf("join of self: %q %v %q", thread, self, actor)
	}
	_, self, _ = groupEventIsSelf("1000", json.RawMessage(`{"group_id":"g2","sourceId":"2000","updateMembers":[{"id":"3000"}]}`))
	if self {
		t.Error("event about someone else flagged as self")
	}
	if got := string(unwrapJSONString(json.RawMessage(`"{\"groupId\":\"g1\"}"`))); got != `{"groupId":"g1"}` {
		t.Errorf("unwrapJSONString = %s", got)
	}
}

func TestListener_UndoFrameBecomesEventNotMessage(t *testing.T) {
	sess := NewSession()
	sess.UID = "1000"
	ln := &Listener{sess: sess, messageCh: make(chan Message, 4), eventCh: make(chan Event, 4), errorCh: make(chan error, 4)}

	payload := `{"data":{"msgs":[` +
		`{"msgId":"1","cliMsgId":"2","uidFrom":"2000","idTo":"0","ts":"1","msgType":"chat.undo","content":{"globalMsgId":777,"cliMsgId":888,"deleteMsg":1}},` +
		`{"msgId":"3","cliMsgId":"4","uidFrom":"2000","idTo":"0","ts":"1","msgType":"webchat","content":"still here"}]}}`
	ln.handleUserMessages(context.Background(), payload, 0)

	select {
	case ev := <-ln.eventCh:
		if ev.Kind != EventUndo || ev.MsgID != "777" || ev.CliMsgID != "888" || ev.ThreadID != "2000" || ev.IsSelf {
			t.Errorf("undo event = %+v", ev)
		}
	default:
		t.Fatal("no undo event emitted")
	}
	select {
	case m := <-ln.messageCh:
		if um := m.(UserMessage); um.Data.Content.Text() != "still here" {
			t.Errorf("unexpected message: %+v", um.Data)
		}
	default:
		t.Fatal("regular message lost")
	}
	if len(ln.messageCh) != 0 {
		t.Error("the undo frame must not also be delivered as a message")
	}
}

func TestListener_ControlEventsGroupAndFileDone(t *testing.T) {
	sess := NewSession()
	sess.UID = "1000"
	ln := &Listener{sess: sess, messageCh: make(chan Message, 4), eventCh: make(chan Event, 8), errorCh: make(chan error, 4)}
	urlCh := ln.RegisterUploadCallback("315077459047")

	payload := `{"data":{"controls":[` +
		`{"content":{"act_type":"file_done","fileId":315077459047,"data":{"url":"https://f/x"}}},` +
		`{"content":{"act_type":"group","act":"join","data":"{\"groupId\":\"g1\",\"sourceId\":\"2000\",\"updateMembers\":[{\"id\":\"1000\"}]}"}},` +
		`{"content":{"act_type":"group","act":"join_reject","data":{"groupId":"g1"}}},` +
		`{"content":{"act_type":"fr","act":"req","data":{}}},` +
		`{"content":{"act_type":"fr","act":"req_v2","data":{"fromUid":"2000"}}}]}}`
	ln.handleControlEvents(context.Background(), payload, 0)

	select {
	case u := <-urlCh:
		if u != "https://f/x" {
			t.Errorf("file_done url = %q", u)
		}
	default:
		t.Fatal("file_done callback not fired (existing behaviour regressed)")
	}
	var kinds []string
	for len(ln.eventCh) > 0 {
		ev := <-ln.eventCh
		kinds = append(kinds, string(ev.Kind)+":"+ev.Act)
		if ev.Kind == EventGroup && (!ev.IsSelf || ev.ThreadID != "g1") {
			t.Errorf("group join event = %+v", ev)
		}
	}
	if strings.Join(kinds, ",") != "group_event:join,friend_event:req_v2" {
		t.Errorf("events = %v (join_reject and legacy req must be dropped)", kinds)
	}
}

func TestUtf16Len(t *testing.T) {
	if utf16Len("abc") != 3 || utf16Len("việt") != 4 || utf16Len("a😀") != 3 {
		t.Error("utf16Len mismatch with JavaScript String.length")
	}
}
