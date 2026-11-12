package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Port of the zca-js `chat` domain (softty 2.3.12, 52 APIs). The fork HS has
// the same wire format for every API it shares with softty (the two builds
// differ only in transpilation), so there is no fork/softty divergence here.
//
// Params convention: each JS positional argument is one JSON key named after
// the argument (sendMessage(message, threadId, type) -> {message, threadId,
// type}). When the JS function takes a single options object, its fields are
// the top-level keys.

func init() {
	register("addReaction", "chat", (*API).AddReaction)
	register("addUnreadMark", "chat", (*API).AddUnreadMark)
	register("deleteChat", "chat", (*API).DeleteChat)
	register("deleteMessage", "chat", (*API).DeleteMessage)
	register("fetchImportantMessages", "chat", (*API).FetchImportantMessages)
	register("forwardMessage", "chat", (*API).ForwardMessage)
	register("getArchivedChatList", "chat", (*API).GetArchivedChatList)
	register("getAutoDeleteChat", "chat", (*API).GetAutoDeleteChat)
	register("getBlockSharingConversations", "chat", (*API).GetBlockSharingConversations)
	register("getConvOfflineMessages", "chat", (*API).GetConvOfflineMessages)
	register("getDirectMessageStatus", "chat", (*API).GetDirectMessageStatus)
	register("getHiddenConversations", "chat", (*API).GetHiddenConversations)
	register("getLastSeen", "chat", (*API).GetLastSeen)
	register("getLastSeenReaction", "chat", (*API).GetLastSeenReaction)
	register("getMute", "chat", (*API).GetMute)
	register("getPinConversations", "chat", (*API).GetPinConversations)
	register("getRecentSearchList", "chat", (*API).GetRecentSearchList)
	register("getSuggestedConversations", "chat", (*API).GetSuggestedConversations)
	register("getTranslateSetting", "chat", (*API).GetTranslateSetting)
	register("getUnreadMark", "chat", (*API).GetUnreadMark)
	register("markSubTabSeen", "chat", (*API).MarkSubTabSeen)
	register("parseLink", "chat", (*API).ParseLink)
	register("preloadConversations", "chat", (*API).PreloadConversations)
	register("removeUnreadMark", "chat", (*API).RemoveUnreadMark)
	register("renewMessageLink", "chat", (*API).RenewMessageLink)
	register("resetHiddenConversPin", "chat", (*API).ResetHiddenConversPin)
	register("sendBankCard", "chat", (*API).SendBankCard)
	register("sendCard", "chat", (*API).SendCard)
	register("sendDeliveredEvent", "chat", (*API).SendDeliveredEvent)
	register("sendLink", "chat", (*API).SendLink)
	register("sendMessage", "chat", (*API).SendMessage)
	register("sendReport", "chat", (*API).SendReport)
	register("sendSeenEvent", "chat", (*API).SendSeenEvent)
	register("sendSticker", "chat", (*API).SendSticker)
	register("sendTypingEvent", "chat", (*API).SendTypingEvent)
	register("sendVideo", "chat", (*API).SendVideo)
	register("sendVoice", "chat", (*API).SendVoice)
	register("setHiddenConversations", "chat", (*API).SetHiddenConversations)
	register("setMute", "chat", (*API).SetMute)
	register("setPinnedConversations", "chat", (*API).SetPinnedConversations)
	register("translateMessage", "chat", (*API).TranslateMessage)
	register("translateMessageAuto", "chat", (*API).TranslateMessageAuto)
	register("translateMessageSuggest", "chat", (*API).TranslateMessageSuggest)
	register("undo", "chat", (*API).Undo)
	register("undoMultiMessage", "chat", (*API).UndoMultiMessage)
	register("updateArchivedChatList", "chat", (*API).UpdateArchivedChatList)
	register("updateAutoDeleteChat", "chat", (*API).UpdateAutoDeleteChat)
	register("updateBlockSharingConversation", "chat", (*API).UpdateBlockSharingConversation)
	register("updateHiddenConversPin", "chat", (*API).UpdateHiddenConversPin)
	register("updatePinConversations", "chat", (*API).UpdatePinConversations)
	register("updateRecentSearch", "chat", (*API).UpdateRecentSearch)
	register("updateTranslateSetting", "chat", (*API).UpdateTranslateSetting)
}

// ---------------------------------------------------------------------------
// shared helpers (all prefixed "chat" to stay clear of the other domain files)
// ---------------------------------------------------------------------------

// chatAIFallbackURL is zca-js ZALO_DOMAINS.AI_FEATURES_FALLBACK.
const chatAIFallbackURL = "https://tt-ai-features-wpa.chat.zalo.me"

// chatEmptyResult is returned by the APIs that wrap an existing Go function
// which only reports success or failure.
var chatEmptyResult = Raw(`{}`)

// ChatIDList is a JSON value that is either one string or an array of strings
// (zca-js accepts both for several threadId arguments).
type ChatIDList []string

func (l *ChatIDList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*l = nil
		return nil
	}
	if data[0] == '[' {
		var raws []json.RawMessage
		if err := json.Unmarshal(data, &raws); err != nil {
			return err
		}
		out := make([]string, 0, len(raws))
		for _, r := range raws {
			out = append(out, rawJSONToDecimalString(r))
		}
		*l = out
		return nil
	}
	*l = []string{rawJSONToDecimalString(data)}
	return nil
}

// ChatMessageList is one TMessage or an array of them.
type ChatMessageList []TMessage

func (l *ChatMessageList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*l = nil
		return nil
	}
	if data[0] == '[' {
		var msgs []TMessage
		if err := json.Unmarshal(data, &msgs); err != nil {
			return err
		}
		*l = msgs
		return nil
	}
	var m TMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	*l = []TMessage{m}
	return nil
}

// chatRaw turns an optional raw JSON value into a payload value: nil (dropped)
// when absent or null, the raw value otherwise.
func chatRaw(r json.RawMessage) any {
	r = bytes.TrimSpace(r)
	if len(r) == 0 || string(r) == "null" {
		return nil
	}
	return json.RawMessage(r)
}

// chatRawOr is chatRaw with a default literal for absent values.
func chatRawOr(r json.RawMessage, def string) json.RawMessage {
	if v := chatRaw(r); v != nil {
		return v.(json.RawMessage)
	}
	return json.RawMessage(def)
}

// chatCompactJSON is JSON.stringify of an already-encoded value.
func chatCompactJSON(r json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, r); err != nil {
		return string(r)
	}
	return buf.String()
}

func chatIntOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func chatBoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func chatStripG(id string) string { return strings.TrimPrefix(id, "g") }

func (a *API) chatSession(op string) error {
	if a == nil || a.sess == nil {
		return fmt.Errorf("zalo_personal: %s: API has no session", op)
	}
	return nil
}

func chatCheckType(op string, t ThreadType) error {
	if t != ThreadTypeUser && t != ThreadTypeGroup {
		return fmt.Errorf("zalo_personal: %s: thread type is invalid", op)
	}
	return nil
}

// chatParseStringField replaces obj[field] by its parsed content when the
// server returned it as a JSON string (zca-js does JSON.parse on it).
func chatParseStringField(raw Raw, field string) Raw {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return raw
	}
	var s string
	v, ok := obj[field]
	if !ok || json.Unmarshal(v, &s) != nil || !json.Valid([]byte(s)) {
		return raw
	}
	obj[field] = json.RawMessage(s)
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

// chatAI performs a request against the ai_features service, falling back to
// the fixed domain zca-js uses when the service map has no such key.
func (a *API) chatAI(ctx context.Context, op, method, path string, payload map[string]any, noParams bool) (Raw, error) {
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	r := req{Op: op, Service: "ai_features", Path: path, Method: method, Payload: payload, NoParams: noParams}
	if getServiceURL(a.sess, "ai_features") == "" {
		r.BaseURL = chatAIFallbackURL
	}
	return a.do(ctx, r)
}

// chatHeadSize issues the HEAD request sendVideo / sendVoice use to learn the
// media size. A non-2xx answer yields 0, a transport error is returned.
func (a *API) chatHeadSize(ctx context.Context, op, kind, mediaURL string) (int64, error) {
	if err := a.chatSession(op); err != nil {
		return 0, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodHead, mediaURL, nil)
	if err != nil {
		return 0, fmt.Errorf("zalo_personal: %s: unable to get %s content: %w", op, kind, err)
	}
	if a.sess.UserAgent != "" {
		hr.Header.Set("User-Agent", a.sess.UserAgent)
	}
	resp, err := a.sess.Client.Do(hr)
	if err != nil {
		return 0, fmt.Errorf("zalo_personal: %s: unable to get %s content: %w", op, kind, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return 0, nil
	}
	n, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	if n < 0 {
		n = 0
	}
	return n, nil
}

// ---------------------------------------------------------------------------
// reactions
// ---------------------------------------------------------------------------

// chatReactionTypes is the full icon -> rType table of zca-js addReaction.
// Icons not listed are sent with rType -1.
var chatReactionTypes = map[string]int{
	":>":        0,   // HAHA
	"/-strong":  3,   // LIKE
	"/-heart":   5,   // HEART
	":o":        32,  // WOW
	":-((":      2,   // CRY
	":-h":       20,  // ANGRY
	":-*":       8,   // KISS
	":')":       7,   // TEARS_OF_JOY
	"/-shit":    66,  // SHIT
	"/-rose":    120, // ROSE
	"/-break":   65,  // BROKEN_HEART
	"/-weak":    4,   // DISLIKE
	";xx":       29,  // LOVE
	";-/":       51,  // CONFUSED
	";-)":       45,  // WINK
	"/-fade":    121, // FADE
	"/-li":      67,  // SUN
	"/-bd":      126, // BIRTHDAY
	"/-bome":    127, // BOMB
	"/-ok":      68,  // OK
	"/-v":       69,  // PEACE
	"/-thanks":  70,  // THANKS
	"/-punch":   71,  // PUNCH
	"/-share":   72,  // SHARE
	"_()_":      73,  // PRAY
	"/-no":      131, // NO
	"/-bad":     132, // BAD
	"/-loveu":   133, // LOVE_YOU
	"--b":       1,   // SAD
	":((":       16,  // VERY_SAD
	"x-)":       21,  // COOL
	"8-)":       22,  // NERD
	";-d":       23,  // BIG_SMILE
	"b-)":       26,  // SUNGLASSES
	":--|":      30,  // NEUTRAL
	"p-(":       35,  // SAD_FACE
	":-bye":     36,  // BYE
	"|-)":       38,  // SLEEPY
	":wipe":     39,  // WIPE
	":-dig":     42,  // DIG
	"&-(":       44,  // ANGUISH
	":handclap": 46,  // HANDCLAP
	">-|":       47,  // ANGRY_FACE
	":-f":       48,  // F_CHAIR
	":-l":       49,  // L_CHAIR
	":-r":       50,  // R_CHAIR
	";-x":       52,  // SILENT
	":-o":       53,  // SURPRISE
	";-s":       54,  // EMBARRASSED
	";-a":       60,  // AFRAID
	":-<":       61,  // SAD2
	":))":       62,  // BIG_LAUGH
	"$-)":       63,  // RICH
	"/-beer":    99,  // BEER
}

// AddReactionDest identifies the message a reaction is added to.
type AddReactionDest struct {
	Data struct {
		MsgID    string `json:"msgId"`
		CliMsgID string `json:"cliMsgId"`
	} `json:"data"`
	ThreadID string     `json:"threadId"`
	Type     ThreadType `json:"type"`
}

// AddReactionParams: Icon is either a reaction icon string (one of the zca-js
// Reactions values, "" removes the reaction) or a custom object
// {"rType": n, "source": n, "icon": "..."}.
type AddReactionParams struct {
	Icon json.RawMessage `json:"icon"`
	Dest AddReactionDest `json:"dest"`
}

// AddReaction ports zca-js chat.addReaction.
// POST {reaction}/api/message/reaction | {reaction}/api/group/reaction
// Like zca-js, a `msgIds` string in the response is parsed into an array.
func (a *API) AddReaction(ctx context.Context, p AddReactionParams) (Raw, error) {
	const op = "addReaction"
	if err := chatCheckType(op, p.Dest.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	var (
		rIcon  string
		rType  int
		source = 6
	)
	raw := bytes.TrimSpace(p.Icon)
	switch {
	case len(raw) > 0 && raw[0] == '{':
		var custom struct {
			RType  *int    `json:"rType"`
			Source *int    `json:"source"`
			Icon   *string `json:"icon"`
		}
		if err := json.Unmarshal(raw, &custom); err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: invalid reaction: %w", op, err)
		}
		if custom.RType == nil || custom.Source == nil || custom.Icon == nil {
			return nil, fmt.Errorf("zalo_personal: %s: invalid reaction", op)
		}
		rIcon, rType, source = *custom.Icon, *custom.RType, *custom.Source
	case len(raw) == 0 || string(raw) == "null":
		return nil, fmt.Errorf("zalo_personal: %s: invalid reaction", op)
	default:
		if err := json.Unmarshal(raw, &rIcon); err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: invalid reaction: %w", op, err)
		}
		t, ok := chatReactionTypes[rIcon]
		if !ok {
			// zca-js sends unknown icons with rType -1, but a negative rType
			// REMOVES a reaction. A non-empty unknown icon (a Unicode emoji)
			// gets the stable custom type Ant CRM uses instead.
			t = ReactionType(rIcon)
		}
		rType = t
	}
	if !isNumericID(p.Dest.Data.MsgID) || !isNumericID(p.Dest.Data.CliMsgID) {
		return nil, fmt.Errorf("zalo_personal: %s: reaction needs numeric msgId and cliMsgId", op)
	}

	message := jsonString(map[string]any{
		"rMsg": []map[string]any{{
			"gMsgID":  json.Number(p.Dest.Data.MsgID),
			"cMsgID":  json.Number(p.Dest.Data.CliMsgID),
			"msgType": 1,
		}},
		"rIcon":  rIcon,
		"rType":  rType,
		"source": source,
	})
	payload := map[string]any{
		"react_list": []map[string]any{{
			"message":  message,
			"clientId": time.Now().UnixMilli(),
		}},
	}
	path := "/api/message/reaction"
	if isGroupThread(p.Dest.Type) {
		path = "/api/group/reaction"
		payload["grid"] = p.Dest.ThreadID
		payload["imei"] = a.sess.IMEI
	} else {
		payload["toid"] = p.Dest.ThreadID
	}
	data, err := a.post(ctx, op, "reaction", path, payload)
	if err != nil {
		return nil, err
	}
	return chatParseStringField(data, "msgIds"), nil
}

// ---------------------------------------------------------------------------
// unread marks
// ---------------------------------------------------------------------------

type AddUnreadMarkParams struct {
	ThreadID string     `json:"threadId"`
	Type     ThreadType `json:"type"`
}

// AddUnreadMark ports zca-js chat.addUnreadMark.
// POST {conversation}/api/conv/addUnreadMark
// Like zca-js, a `data` string in the response is parsed into an object.
func (a *API) AddUnreadMark(ctx context.Context, p AddUnreadMarkParams) (Raw, error) {
	const op = "addUnreadMark"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	ts := time.Now().UnixMilli()
	conv := []map[string]any{{
		"id":       p.ThreadID,
		"cliMsgId": strconv.FormatInt(ts, 10),
		"fromUid":  "0",
		"ts":       ts,
	}}
	inner := map[string]any{"imei": a.sess.IMEI}
	if isGroupThread(p.Type) {
		inner["convsGroup"], inner["convsUser"] = conv, []any{}
	} else {
		inner["convsUser"], inner["convsGroup"] = conv, []any{}
	}
	data, err := a.post(ctx, op, "conversation", "/api/conv/addUnreadMark", map[string]any{"param": jsonString(inner)})
	if err != nil {
		return nil, err
	}
	return chatParseStringField(data, "data"), nil
}

type RemoveUnreadMarkParams struct {
	ThreadID string     `json:"threadId"`
	Type     ThreadType `json:"type"`
}

// RemoveUnreadMark ports zca-js chat.removeUnreadMark.
// POST {conversation}/api/conv/removeUnreadMark
// Like zca-js, a `data` string in the response is parsed into an object.
func (a *API) RemoveUnreadMark(ctx context.Context, p RemoveUnreadMarkParams) (Raw, error) {
	const op = "removeUnreadMark"
	ids := []string{p.ThreadID}
	idData := []map[string]any{{"id": p.ThreadID, "ts": time.Now().UnixMilli()}}
	inner := map[string]any{}
	if isGroupThread(p.Type) {
		inner["convsGroup"], inner["convsUser"] = ids, []any{}
		inner["convsGroupData"], inner["convsUserData"] = idData, []any{}
	} else {
		inner["convsUser"], inner["convsGroup"] = ids, []any{}
		inner["convsUserData"], inner["convsGroupData"] = idData, []any{}
	}
	data, err := a.post(ctx, op, "conversation", "/api/conv/removeUnreadMark", map[string]any{"param": jsonString(inner)})
	if err != nil {
		return nil, err
	}
	return chatParseStringField(data, "data"), nil
}

type GetUnreadMarkParams struct{}

// GetUnreadMark ports zca-js chat.getUnreadMark.
// GET {conversation}/api/conv/getUnreadMark
// Like zca-js, a `data` string in the response is parsed into an object.
func (a *API) GetUnreadMark(ctx context.Context, _ GetUnreadMarkParams) (Raw, error) {
	data, err := a.get(ctx, "getUnreadMark", "conversation", "/api/conv/getUnreadMark", map[string]any{})
	if err != nil {
		return nil, err
	}
	return chatParseStringField(data, "data"), nil
}

// ---------------------------------------------------------------------------
// delete / undo / forward
// ---------------------------------------------------------------------------

// DeleteChatParams: LastMessage is {ownerId, cliMsgId, globalMsgId} of the
// newest message in the conversation, sent through unchanged as `conver`.
type DeleteChatParams struct {
	LastMessage json.RawMessage `json:"lastMessage"`
	ThreadID    string          `json:"threadId"`
	Type        ThreadType      `json:"type"`
}

// DeleteChat ports zca-js chat.deleteChat.
// POST {chat}/api/message/deleteconver | {group}/api/group/deleteconver (nretry=0)
func (a *API) DeleteChat(ctx context.Context, p DeleteChatParams) (Raw, error) {
	const op = "deleteChat"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"cliMsgId": strconv.FormatInt(time.Now().UnixMilli(), 10),
		"conver":   chatRaw(p.LastMessage),
		"onlyMe":   1,
		"imei":     a.sess.IMEI,
	}
	service, path := "chat", "/api/message/deleteconver"
	if isGroupThread(p.Type) {
		service, path = "group", "/api/group/deleteconver"
		payload["grid"] = p.ThreadID
	} else {
		payload["toid"] = p.ThreadID
	}
	return a.do(ctx, req{Op: op, Service: service, Path: path, Method: http.MethodPost,
		Payload: payload, Query: map[string]any{"nretry": 0}})
}

// DeleteMessageDest identifies the message to delete.
type DeleteMessageDest struct {
	Data struct {
		CliMsgID string `json:"cliMsgId"`
		MsgID    string `json:"msgId"`
		UIDFrom  string `json:"uidFrom"`
	} `json:"data"`
	ThreadID string     `json:"threadId"`
	Type     ThreadType `json:"type"`
}

type DeleteMessageParams struct {
	Dest   DeleteMessageDest `json:"dest"`
	OnlyMe bool              `json:"onlyMe"`
}

// DeleteMessage ports zca-js chat.deleteMessage.
// POST {chat}/api/message/delete | {group}/api/group/deletemsg
func (a *API) DeleteMessage(ctx context.Context, p DeleteMessageParams) (Raw, error) {
	const op = "deleteMessage"
	if err := chatCheckType(op, p.Dest.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	isGroup := isGroupThread(p.Dest.Type)
	d := p.Dest.Data
	if a.sess.UID == d.UIDFrom && !p.OnlyMe {
		return nil, fmt.Errorf("zalo_personal: %s: to delete your message for everyone, use undo api instead", op)
	}
	if !isGroup && !p.OnlyMe {
		return nil, fmt.Errorf("zalo_personal: %s: can't delete message for everyone in a private chat", op)
	}
	payload := map[string]any{
		"cliMsgId": time.Now().UnixMilli(),
		"msgs": []map[string]any{{
			"cliMsgId":    d.CliMsgID,
			"globalMsgId": d.MsgID,
			"ownerId":     d.UIDFrom,
			"destId":      p.Dest.ThreadID,
		}},
		"onlyMe": chatBoolInt(p.OnlyMe),
	}
	service, path := "chat", "/api/message/delete"
	if isGroup {
		service, path = "group", "/api/group/deletemsg"
		payload["grid"] = p.Dest.ThreadID
	} else {
		payload["toid"] = p.Dest.ThreadID
		payload["imei"] = a.sess.IMEI
	}
	return a.post(ctx, op, service, path, payload)
}

type UndoPayload struct {
	MsgID    string `json:"msgId"`
	CliMsgID string `json:"cliMsgId"`
}

type UndoParams struct {
	Payload  UndoPayload `json:"payload"`
	ThreadID string      `json:"threadId"`
	Type     ThreadType  `json:"type"`
}

// Undo ports zca-js chat.undo (wraps UndoMessage).
// POST {chat}/api/message/undo | {group}/api/group/undomsg
// The wrapped function reports only success, so the result is `{}`.
func (a *API) Undo(ctx context.Context, p UndoParams) (Raw, error) {
	const op = "undo"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	if err := UndoMessage(ctx, a.sess, p.ThreadID, p.Type, p.Payload.MsgID, p.Payload.CliMsgID); err != nil {
		return nil, err
	}
	return chatEmptyResult, nil
}

// UndoMultiMessageItem is one message to recall. CliMsgID / CliMsgIDUndo are
// passed through as given (number or string).
type UndoMultiMessageItem struct {
	CliMsgID     json.RawMessage `json:"cliMsgId"`
	CliMsgIDUndo json.RawMessage `json:"cliMsgIdUndo"`
	GlobalMsgID  json.RawMessage `json:"globalMsgId"`
}

type UndoMultiMessageParams struct {
	Msgs     []UndoMultiMessageItem `json:"msgs"`
	ThreadID string                 `json:"threadId"`
	Type     ThreadType             `json:"type"`
}

// UndoMultiMessage ports zca-js chat.undoMultiMessage.
// POST {chat}/api/message/multi_undo | {group}/api/group/multi_undomsg
func (a *API) UndoMultiMessage(ctx context.Context, p UndoMultiMessageParams) (Raw, error) {
	const op = "undoMultiMessage"
	if len(p.Msgs) == 0 {
		return nil, fmt.Errorf("zalo_personal: %s: missing messages to undo", op)
	}
	if p.ThreadID == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing threadId", op)
	}
	isGroup := isGroupThread(p.Type) || strings.HasPrefix(p.ThreadID, "g")
	threadID := chatStripG(p.ThreadID)
	now := time.Now().UnixMilli()
	msgs := make([]map[string]any, 0, len(p.Msgs))
	for i, m := range p.Msgs {
		item := map[string]any{"globalMsgId": rawJSONToDecimalString(m.GlobalMsgID)}
		if chatRaw(m.CliMsgIDUndo) != nil {
			item["cliMsgId"] = chatRaw(m.CliMsgID)
			item["cliMsgIdUndo"] = chatRaw(m.CliMsgIDUndo)
		} else {
			item["cliMsgId"] = now + int64(i)
			item["cliMsgIdUndo"] = chatRaw(m.CliMsgID)
		}
		msgs = append(msgs, compact(item))
	}
	if isGroup {
		return a.post(ctx, op, "group", "/api/group/multi_undomsg", map[string]any{"grid": threadID, "msgs": msgs})
	}
	return a.post(ctx, op, "chat", "/api/message/multi_undo", map[string]any{"toid": threadID, "msgs": msgs})
}

// ForwardMessagePayload: Reference is the optional {id, ts, logSrcType, fwLvl}
// object of the forwarded message.
type ForwardMessagePayload struct {
	Message   string          `json:"message"`
	TTL       int             `json:"ttl"`
	Reference json.RawMessage `json:"reference"`
}

type ForwardMessageParams struct {
	Payload   ForwardMessagePayload `json:"payload"`
	ThreadIDs []string              `json:"threadIds"`
	Type      ThreadType            `json:"type"`
}

// ForwardMessage ports zca-js chat.forwardMessage.
// POST {file}/api/message/mforward | {file}/api/group/mforward
func (a *API) ForwardMessage(ctx context.Context, p ForwardMessageParams) (Raw, error) {
	const op = "forwardMessage"
	if p.Payload.Message == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing message content", op)
	}
	if len(p.ThreadIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: %s: missing thread IDs", op)
	}
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	clientID := strconv.FormatInt(time.Now().UnixMilli(), 10)
	ttl := p.Payload.TTL

	msgInfo := map[string]any{"message": p.Payload.Message}
	decorLog := "null"
	if ref := chatRaw(p.Payload.Reference); ref != nil {
		refRaw := ref.(json.RawMessage)
		msgInfo["reference"] = jsonString(map[string]any{"type": 3, "data": chatCompactJSON(refRaw)})
		var fields struct {
			ID    json.RawMessage `json:"id"`
			TS    json.RawMessage `json:"ts"`
			FwLvl json.RawMessage `json:"fwLvl"`
		}
		if err := json.Unmarshal(refRaw, &fields); err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: invalid reference: %w", op, err)
		}
		st := func() map[string]any {
			return compact(map[string]any{"st": 1, "ts": chatRaw(fields.TS), "id": chatRaw(fields.ID)})
		}
		decorLog = jsonString(map[string]any{"fw": compact(map[string]any{
			"pmsg": st(), "rmsg": st(), "fwLvl": chatRaw(fields.FwLvl),
		})})
	}

	targets := make([]map[string]any, 0, len(p.ThreadIDs))
	idKey := "toUid"
	if isGroupThread(p.Type) {
		idKey = "grid"
	}
	for _, id := range p.ThreadIDs {
		targets = append(targets, map[string]any{"clientId": clientID, idKey: id, "ttl": ttl})
	}
	payload := map[string]any{
		"ttl":      ttl,
		"msgType":  "1",
		"totalIds": len(p.ThreadIDs),
		"msgInfo":  jsonString(msgInfo),
		"decorLog": decorLog,
	}
	path := "/api/message/mforward"
	if isGroupThread(p.Type) {
		path = "/api/group/mforward"
		payload["grids"] = targets
	} else {
		payload["toIds"] = targets
		payload["imei"] = a.sess.IMEI
	}
	return a.post(ctx, op, "file", path, payload)
}

// ---------------------------------------------------------------------------
// simple getters
// ---------------------------------------------------------------------------

// FetchImportantMessagesParams: NewestID wins over LastID when set; LastID
// defaults to "-1", Limit to 50.
type FetchImportantMessagesParams struct {
	Limit    *int    `json:"limit"`
	NewestID *string `json:"newestId"`
	LastID   *string `json:"lastId"`
}

// FetchImportantMessages ports zca-js chat.fetchImportantMessages.
// GET {chat}/api/message/fetchImportant (cmd 12114)
func (a *API) FetchImportantMessages(ctx context.Context, p FetchImportantMessagesParams) (Raw, error) {
	const op = "fetchImportantMessages"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	payload := map[string]any{"limit": chatIntOr(p.Limit, 50), "uid": a.sess.UID}
	switch {
	case p.NewestID != nil:
		payload["newestId"] = *p.NewestID
	case p.LastID != nil:
		payload["lastId"] = *p.LastID
	default:
		payload["lastId"] = "-1"
	}
	return a.get(ctx, op, "chat", "/api/message/fetchImportant", payload)
}

type GetArchivedChatListParams struct{}

// GetArchivedChatList ports zca-js chat.getArchivedChatList.
// GET {label}/api/archivedchat/list
func (a *API) GetArchivedChatList(ctx context.Context, _ GetArchivedChatListParams) (Raw, error) {
	const op = "getArchivedChatList"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "label", "/api/archivedchat/list", map[string]any{"version": 1, "imei": a.sess.IMEI})
}

type GetAutoDeleteChatParams struct{}

// GetAutoDeleteChat ports zca-js chat.getAutoDeleteChat.
// GET {conversation}/api/conv/autodelete/getConvers
func (a *API) GetAutoDeleteChat(ctx context.Context, _ GetAutoDeleteChatParams) (Raw, error) {
	return a.get(ctx, "getAutoDeleteChat", "conversation", "/api/conv/autodelete/getConvers", map[string]any{})
}

type GetBlockSharingConversationsParams struct{}

// GetBlockSharingConversations ports zca-js chat.getBlockSharingConversations.
// GET {conversation}/api/conv/blocksharing/getConvers (cmd 12178)
func (a *API) GetBlockSharingConversations(ctx context.Context, _ GetBlockSharingConversationsParams) (Raw, error) {
	return a.get(ctx, "getBlockSharingConversations", "conversation", "/api/conv/blocksharing/getConvers", map[string]any{})
}

// GetConvOfflineMessagesParams: QueueInfo is passed through unchanged.
type GetConvOfflineMessagesParams struct {
	QueueInfo json.RawMessage `json:"queueInfo"`
	LastActID *string         `json:"lastActId"`
	LastMsgID *string         `json:"lastMsgId"`
}

// GetConvOfflineMessages ports zca-js chat.getConvOfflineMessages.
// GET {conversation}/api/conv/cm/grOfl (cmd 12300)
func (a *API) GetConvOfflineMessages(ctx context.Context, p GetConvOfflineMessagesParams) (Raw, error) {
	payload := map[string]any{"queueInfo": chatRaw(p.QueueInfo), "lastActId": "0", "lastMsgId": "0"}
	if p.LastActID != nil {
		payload["lastActId"] = *p.LastActID
	}
	if p.LastMsgID != nil {
		payload["lastMsgId"] = *p.LastMsgID
	}
	return a.get(ctx, "getConvOfflineMessages", "conversation", "/api/conv/cm/grOfl", payload)
}

// GetDirectMessageStatusParams: each Data item is a user ID string or a
// query object {"tId": "..."}.
type GetDirectMessageStatusParams struct {
	Data []json.RawMessage `json:"data"`
}

// GetDirectMessageStatus ports zca-js chat.getDirectMessageStatus.
// POST {chat}/api/message/getStatusMsg (cmd 12016)
// The response is returned as is; the zca-js normalisation (unwrapping a
// nested JSON string and defaulting `statusInfos` to []) is not replicated.
func (a *API) GetDirectMessageStatus(ctx context.Context, p GetDirectMessageStatusParams) (Raw, error) {
	const op = "getDirectMessageStatus"
	if len(p.Data) == 0 {
		return nil, fmt.Errorf("zalo_personal: %s: missing data", op)
	}
	items := make([]any, 0, len(p.Data))
	for _, d := range p.Data {
		d = bytes.TrimSpace(d)
		if len(d) > 0 && d[0] == '"' {
			var id string
			if err := json.Unmarshal(d, &id); err != nil {
				return nil, fmt.Errorf("zalo_personal: %s: invalid data: %w", op, err)
			}
			items = append(items, map[string]any{"tId": id})
			continue
		}
		items = append(items, json.RawMessage(d))
	}
	return a.post(ctx, op, "chat", "/api/message/getStatusMsg",
		map[string]any{"param": jsonString(map[string]any{"data": items})})
}

type GetHiddenConversationsParams struct{}

// GetHiddenConversations ports zca-js chat.getHiddenConversations.
// GET {conversation}/api/hiddenconvers/get-all
func (a *API) GetHiddenConversations(ctx context.Context, _ GetHiddenConversationsParams) (Raw, error) {
	const op = "getHiddenConversations"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "conversation", "/api/hiddenconvers/get-all", map[string]any{"imei": a.sess.IMEI})
}

type GetLastSeenParams struct {
	GroupIDs []string `json:"groupIds"`
	UserIDs  []string `json:"userIds"`
}

func chatStripGAll(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, chatStripG(id))
	}
	return out
}

// GetLastSeen ports zca-js chat.getLastSeen.
// GET {chat}/api/preloadconvers/get-last-seen (cmd 12009)
// Like zca-js, a `data` JSON string in the response is unwrapped.
func (a *API) GetLastSeen(ctx context.Context, p GetLastSeenParams) (Raw, error) {
	const op = "getLastSeen"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	group := chatStripGAll(p.GroupIDs)
	oneone := []string{}
	switch {
	case len(p.UserIDs) > 0:
		oneone = p.UserIDs
	case len(group) == 0 && a.sess.UID != "":
		oneone = []string{a.sess.UID}
	}
	data, err := a.get(ctx, op, "chat", "/api/preloadconvers/get-last-seen",
		map[string]any{"param": jsonString(map[string]any{"group": group, "oneone": oneone})})
	if err != nil {
		return nil, err
	}
	var outer map[string]json.RawMessage
	var s string
	if json.Unmarshal(data, &outer) != nil || json.Unmarshal(outer["data"], &s) != nil || !json.Valid([]byte(s)) {
		return data, nil
	}
	var inner map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &inner) == nil {
		if v := chatRaw(inner["data"]); v != nil {
			return Raw(v.(json.RawMessage)), nil
		}
	}
	return Raw(s), nil
}

type GetLastSeenReactionParams struct {
	GroupIDs []string `json:"groupIds"`
	UserIDs  []string `json:"userIds"`
}

// GetLastSeenReaction ports zca-js chat.getLastSeenReaction.
// GET {reaction}/api/react/gLastSn (cmd 12450)
func (a *API) GetLastSeenReaction(ctx context.Context, p GetLastSeenReactionParams) (Raw, error) {
	oneone := p.UserIDs
	if oneone == nil {
		oneone = []string{}
	}
	return a.get(ctx, "getLastSeenReaction", "reaction", "/api/react/gLastSn",
		map[string]any{"group": chatStripGAll(p.GroupIDs), "oneone": oneone})
}

type GetMuteParams struct{}

// GetMute ports zca-js chat.getMute.
// GET {profile}/api/social/profile/getmute
func (a *API) GetMute(ctx context.Context, _ GetMuteParams) (Raw, error) {
	const op = "getMute"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "profile", "/api/social/profile/getmute", map[string]any{"imei": a.sess.IMEI})
}

type GetPinConversationsParams struct{}

// GetPinConversations ports zca-js chat.getPinConversations.
// GET {conversation}/api/pinconvers/list
func (a *API) GetPinConversations(ctx context.Context, _ GetPinConversationsParams) (Raw, error) {
	const op = "getPinConversations"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "conversation", "/api/pinconvers/list", map[string]any{"imei": a.sess.IMEI})
}

type GetRecentSearchListParams struct {
	Version int `json:"version"`
}

// GetRecentSearchList ports zca-js chat.getRecentSearchList.
// GET {recent_search}/api/recentsearch/list (cmd 12125)
func (a *API) GetRecentSearchList(ctx context.Context, p GetRecentSearchListParams) (Raw, error) {
	const op = "getRecentSearchList"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "recent_search", "/api/recentsearch/list",
		map[string]any{"version": p.Version, "imei": a.sess.IMEI})
}

type GetSuggestedConversationsParams struct {
	Language string `json:"language"`
}

// chatLanguage resolves `explicit ?? ctx.language ?? "vi"`.
func (a *API) chatLanguage(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if a != nil && a.sess != nil && a.sess.Language != "" {
		return a.sess.Language
	}
	return "vi"
}

// GetSuggestedConversations ports zca-js chat.getSuggestedConversations.
// GET {conversation}/api/suggestconvers/list (cmd 11233)
func (a *API) GetSuggestedConversations(ctx context.Context, p GetSuggestedConversationsParams) (Raw, error) {
	return a.get(ctx, "getSuggestedConversations", "conversation", "/api/suggestconvers/list",
		map[string]any{"language": a.chatLanguage(p.Language)})
}

type GetTranslateSettingParams struct{}

// GetTranslateSetting ports zca-js chat.getTranslateSetting.
// GET {ai_features}/api/aifeatures/translate/v1/setting (cmd 13395), no params
// Like zca-js, error code 212 is turned into {"info":[],"version":0}.
func (a *API) GetTranslateSetting(ctx context.Context, _ GetTranslateSettingParams) (Raw, error) {
	data, err := a.chatAI(ctx, "getTranslateSetting", http.MethodGet, "/api/aifeatures/translate/v1/setting", nil, true)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code == 212 {
		return Raw(`{"info":[],"version":0}`), nil
	}
	return data, err
}

// MarkSubTabSeenParams: Seens is the list of sub-tab seen entries, passed
// through unchanged.
type MarkSubTabSeenParams struct {
	Seens json.RawMessage `json:"seens"`
}

// MarkSubTabSeen ports zca-js chat.markSubTabSeen.
// POST {chat}/api/subtab/seen (cmd 16214)
func (a *API) MarkSubTabSeen(ctx context.Context, p MarkSubTabSeenParams) (Raw, error) {
	const op = "markSubTabSeen"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.post(ctx, op, "chat", "/api/subtab/seen", map[string]any{
		"msgInfos": jsonString(compact(map[string]any{"seens": chatRaw(p.Seens)})),
		"imei":     a.sess.IMEI,
	})
}

type ParseLinkParams struct {
	Link string `json:"link"`
}

// ParseLink ports zca-js chat.parseLink.
// GET {file}/api/message/parselink
func (a *API) ParseLink(ctx context.Context, p ParseLinkParams) (Raw, error) {
	const op = "parseLink"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "file", "/api/message/parselink",
		map[string]any{"link": p.Link, "version": 1, "imei": a.sess.IMEI})
}

// PreloadConversationsParams: ThreadIDLocalMsgID is an optional
// {threadId: lastLocalMsgId} object.
type PreloadConversationsParams struct {
	ThreadIDLocalMsgID json.RawMessage `json:"threadIdLocalMsgId"`
}

// PreloadConversations ports zca-js chat.preloadConversations.
// GET {conversation}/api/preloadconvers/get-last-msgs
// The response is returned as is (msgs / pageMsgs / groupMsgs / allmsgs /
// clearUnreads); zca-js additionally wraps those into Message objects under
// `messages`, `pageMessages` and `unreadCleared`, which is not replicated.
func (a *API) PreloadConversations(ctx context.Context, p PreloadConversationsParams) (Raw, error) {
	const op = "preloadConversations"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "conversation", "/api/preloadconvers/get-last-msgs", map[string]any{
		"threadIdLocalMsgId": chatCompactJSON(chatRawOr(p.ThreadIDLocalMsgID, "{}")),
		"imei":               a.sess.IMEI,
	})
}

// RenewMessageLinkParams: MsgType and MsgInfo are passed through; ClientID
// defaults to the current time in milliseconds.
type RenewMessageLinkParams struct {
	ToID     string          `json:"toId"`
	MsgType  json.RawMessage `json:"msgType"`
	MsgInfo  json.RawMessage `json:"msgInfo"`
	ClientID json.RawMessage `json:"clientId"`
	IsGroup  bool            `json:"isGroup"`
}

// RenewMessageLink ports zca-js chat.renewMessageLink.
// POST {file}/api/message/renewlink (cmd 12094)
func (a *API) RenewMessageLink(ctx context.Context, p RenewMessageLinkParams) (Raw, error) {
	const op = "renewMessageLink"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"toId":     chatStripG(p.ToID),
		"msgType":  chatRaw(p.MsgType),
		"clientId": chatRaw(p.ClientID),
		"imei":     a.sess.IMEI,
		"isGroup":  chatBoolInt(p.IsGroup),
	}
	if v := chatRaw(p.MsgInfo); v != nil {
		payload["msgInfo"] = chatCompactJSON(v.(json.RawMessage))
	}
	if payload["clientId"] == nil {
		payload["clientId"] = time.Now().UnixMilli()
	}
	return a.post(ctx, op, "file", "/api/message/renewlink", payload)
}

type ResetHiddenConversPinParams struct{}

// ResetHiddenConversPin ports zca-js chat.resetHiddenConversPin.
// GET {conversation}/api/hiddenconvers/reset
func (a *API) ResetHiddenConversPin(ctx context.Context, _ ResetHiddenConversPinParams) (Raw, error) {
	return a.get(ctx, "resetHiddenConversPin", "conversation", "/api/hiddenconvers/reset", map[string]any{})
}

// ---------------------------------------------------------------------------
// cards, links, stickers, media by URL
// ---------------------------------------------------------------------------

// SendBankCardPayload: BinBank is the bank BIN (zca-js BinBankCard value).
type SendBankCardPayload struct {
	BinBank     any    `json:"binBank"`
	NumAccBank  string `json:"numAccBank"`
	NameAccBank string `json:"nameAccBank"`
}

type SendBankCardParams struct {
	Payload  SendBankCardPayload `json:"payload"`
	ThreadID string              `json:"threadId"`
	Type     ThreadType          `json:"type"`
}

// SendBankCard ports zca-js chat.sendBankCard.
// POST {zimsg}/api/transfer/card
func (a *API) SendBankCard(ctx context.Context, p SendBankCardParams) (Raw, error) {
	now := time.Now().UnixMilli()
	name := strings.ToUpper(p.Payload.NameAccBank)
	if name == "" {
		name = "---"
	}
	return a.post(ctx, "sendBankCard", "zimsg", "/api/transfer/card", map[string]any{
		"binBank":     p.Payload.BinBank,
		"numAccBank":  p.Payload.NumAccBank,
		"nameAccBank": name,
		"cliMsgId":    strconv.FormatInt(now, 10),
		"tsMsg":       now,
		"destUid":     p.ThreadID,
		"destType":    chatBoolInt(isGroupThread(p.Type)),
	})
}

type SendCardOptions struct {
	UserID      string `json:"userId"`
	PhoneNumber string `json:"phoneNumber"`
	TTL         int    `json:"ttl"`
}

type SendCardParams struct {
	Options  SendCardOptions `json:"options"`
	ThreadID string          `json:"threadId"`
	Type     ThreadType      `json:"type"`
}

// SendCard ports zca-js chat.sendCard.
// POST {file}/api/message/forward | {file}/api/group/forward (msgType 6)
// Like zca-js it first fetches the contact's QR code URL
// (POST {friend}/api/friend/mget-qr).
func (a *API) SendCard(ctx context.Context, p SendCardParams) (Raw, error) {
	const op = "sendCard"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	qr, err := a.post(ctx, op, "friend", "/api/friend/mget-qr", map[string]any{"fids": []string{p.Options.UserID}})
	if err != nil {
		return nil, err
	}
	var qrMap map[string]json.RawMessage
	_ = json.Unmarshal(qr, &qrMap)

	msgInfo := map[string]any{
		"contactUid": p.Options.UserID,
		"qrCodeUrl":  chatRaw(qrMap[p.Options.UserID]),
	}
	if p.Options.PhoneNumber != "" {
		msgInfo["phone"] = p.Options.PhoneNumber
	}
	payload := map[string]any{
		"ttl":      p.Options.TTL,
		"msgType":  6,
		"clientId": strconv.FormatInt(time.Now().UnixMilli(), 10),
		"msgInfo":  jsonString(compact(msgInfo)),
	}
	path := "/api/message/forward"
	if isGroupThread(p.Type) {
		path = "/api/group/forward"
		payload["visibility"] = 0
		payload["grid"] = p.ThreadID
	} else {
		payload["toId"] = p.ThreadID
		payload["imei"] = a.sess.IMEI
	}
	return a.post(ctx, op, "file", path, payload)
}

type SendLinkOptions struct {
	Msg  string `json:"msg"`
	Link string `json:"link"`
	TTL  int    `json:"ttl"`
}

type SendLinkParams struct {
	Options  SendLinkOptions `json:"options"`
	ThreadID string          `json:"threadId"`
	Type     ThreadType      `json:"type"`
}

// SendLink ports zca-js chat.sendLink.
// POST {chat}/api/message/link | {group}/api/group/sendlink (nretry=0)
// Like zca-js it first resolves the link preview through parseLink.
func (a *API) SendLink(ctx context.Context, p SendLinkParams) (Raw, error) {
	const op = "sendLink"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	parsed, err := a.ParseLink(ctx, ParseLinkParams{Link: p.Options.Link})
	if err != nil {
		return nil, err
	}
	var outer struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if json.Unmarshal(parsed, &outer) != nil || outer.Data == nil {
		return nil, fmt.Errorf("zalo_personal: %s: parseLink returned no link data", op)
	}
	d := outer.Data

	msg := p.Options.Link
	if strings.TrimSpace(p.Options.Msg) != "" {
		msg = p.Options.Msg
		if !strings.Contains(msg, p.Options.Link) {
			msg += " " + p.Options.Link
		}
	}
	payload := map[string]any{
		"msg":      msg,
		"href":     chatRaw(d["href"]),
		"src":      chatRaw(d["src"]),
		"title":    chatRaw(d["title"]),
		"desc":     chatRaw(d["desc"]),
		"thumb":    chatRaw(d["thumb"]),
		"type":     2,
		"ttl":      p.Options.TTL,
		"clientId": time.Now().UnixMilli(),
	}
	if media := bytes.TrimSpace(d["media"]); len(media) > 0 {
		payload["media"] = chatCompactJSON(media) // JSON.stringify(res.data.media)
	}
	service, path := "chat", "/api/message/link"
	if isGroupThread(p.Type) {
		service, path = "group", "/api/group/sendlink"
		payload["grid"] = p.ThreadID
		payload["imei"] = a.sess.IMEI
	} else {
		payload["toId"] = p.ThreadID
		payload["mentionInfo"] = ""
	}
	return a.do(ctx, req{Op: op, Service: service, Path: path, Method: http.MethodPost,
		Payload: payload, Query: map[string]any{"nretry": 0}})
}

// SendStickerSticker is the sticker to send (id, cateId and type come from
// the sticker APIs).
type SendStickerSticker struct {
	ID     int  `json:"id"`
	CateID *int `json:"cateId"`
	Type   int  `json:"type"`
}

type SendStickerParams struct {
	Sticker  *SendStickerSticker `json:"sticker"`
	ThreadID string              `json:"threadId"`
	Type     ThreadType          `json:"type"`
}

// SendSticker ports zca-js chat.sendSticker.
// POST {chat}/api/message/sticker | {group}/api/group/sticker (nretry=0)
func (a *API) SendSticker(ctx context.Context, p SendStickerParams) (Raw, error) {
	const op = "sendSticker"
	switch {
	case p.Sticker == nil:
		return nil, fmt.Errorf("zalo_personal: %s: missing sticker", op)
	case p.ThreadID == "":
		return nil, fmt.Errorf("zalo_personal: %s: missing threadId", op)
	case p.Sticker.ID == 0:
		return nil, fmt.Errorf("zalo_personal: %s: missing sticker id", op)
	case p.Sticker.CateID == nil:
		return nil, fmt.Errorf("zalo_personal: %s: missing sticker cateId", op)
	case p.Sticker.Type == 0:
		return nil, fmt.Errorf("zalo_personal: %s: missing sticker type", op)
	}
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"stickerId": p.Sticker.ID,
		"cateId":    *p.Sticker.CateID,
		"type":      p.Sticker.Type,
		"clientId":  time.Now().UnixMilli(),
		"imei":      a.sess.IMEI,
		"zsource":   101,
	}
	service, path := "chat", "/api/message/sticker"
	if isGroupThread(p.Type) {
		service, path = "group", "/api/group/sticker"
		payload["grid"] = p.ThreadID
	} else {
		payload["toid"] = p.ThreadID
	}
	return a.do(ctx, req{Op: op, Service: service, Path: path, Method: http.MethodPost,
		Payload: payload, Query: map[string]any{"nretry": "0"}})
}

// SendVideoOptions: Duration defaults to 0, Width to 1280, Height to 720.
type SendVideoOptions struct {
	Msg          string `json:"msg"`
	VideoURL     string `json:"videoUrl"`
	ThumbnailURL string `json:"thumbnailUrl"`
	Duration     *int   `json:"duration"`
	Width        *int   `json:"width"`
	Height       *int   `json:"height"`
	TTL          int    `json:"ttl"`
}

type SendVideoParams struct {
	Options  SendVideoOptions `json:"options"`
	ThreadID string           `json:"threadId"`
	Type     ThreadType       `json:"type"`
}

// SendVideo ports zca-js chat.sendVideo.
// POST {file}/api/message/forward | {file}/api/group/forward (msgType 5)
// Like zca-js it first sends a HEAD request to the video URL for its size.
func (a *API) SendVideo(ctx context.Context, p SendVideoParams) (Raw, error) {
	const op = "sendVideo"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	clientID := time.Now().UnixMilli()
	size, err := a.chatHeadSize(ctx, op, "video", p.Options.VideoURL)
	if err != nil {
		return nil, err
	}
	var thumb any
	if p.Options.ThumbnailURL != "" {
		thumb = p.Options.ThumbnailURL
	}
	payload := map[string]any{
		"clientId": strconv.FormatInt(clientID, 10),
		"ttl":      p.Options.TTL,
		"zsource":  704,
		"msgType":  5,
		"msgInfo": jsonString(compact(map[string]any{
			"videoUrl": p.Options.VideoURL,
			"thumbUrl": thumb,
			"duration": chatIntOr(p.Options.Duration, 0),
			"width":    chatIntOr(p.Options.Width, 1280),
			"height":   chatIntOr(p.Options.Height, 720),
			"fileSize": size,
			"properties": map[string]any{
				"color": -1, "size": -1, "type": 1003, "subType": 0,
				"ext": map[string]any{"sSrcType": -1, "sSrcStr": "", "msg_warning_type": 0},
			},
			"title": p.Options.Msg,
		})),
		"imei": a.sess.IMEI,
	}
	path := "/api/message/forward"
	if isGroupThread(p.Type) {
		path = "/api/group/forward"
		payload["grid"] = p.ThreadID
		payload["visibility"] = 0
	} else {
		payload["toId"] = p.ThreadID
	}
	return a.post(ctx, op, "file", path, payload)
}

type SendVoiceOptions struct {
	VoiceURL string `json:"voiceUrl"`
	TTL      int    `json:"ttl"`
}

type SendVoiceParams struct {
	Options  SendVoiceOptions `json:"options"`
	ThreadID string           `json:"threadId"`
	Type     ThreadType       `json:"type"`
}

// SendVoice ports zca-js chat.sendVoice.
// POST {file}/api/message/forward | {file}/api/group/forward (msgType 3)
// Like zca-js it first sends a HEAD request to the voice URL for its size.
func (a *API) SendVoice(ctx context.Context, p SendVoiceParams) (Raw, error) {
	const op = "sendVoice"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	clientID := strconv.FormatInt(time.Now().UnixMilli(), 10)
	size, err := a.chatHeadSize(ctx, op, "voice", p.Options.VoiceURL)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"ttl":      p.Options.TTL,
		"zsource":  -1,
		"msgType":  3,
		"clientId": clientID,
		"msgInfo": jsonString(map[string]any{
			"voiceUrl": p.Options.VoiceURL,
			"m4aUrl":   p.Options.VoiceURL,
			"fileSize": size,
		}),
		"imei": a.sess.IMEI,
	}
	path := "/api/message/forward"
	if isGroupThread(p.Type) {
		path = "/api/group/forward"
		payload["grid"] = p.ThreadID
		payload["visibility"] = 0
	} else {
		payload["toId"] = p.ThreadID
	}
	return a.post(ctx, op, "file", path, payload)
}

// SendReportOptions: Reason is 1 Sensitive, 2 Annoy, 3 Fraud, 0 Other
// (Content is only sent for Other).
type SendReportOptions struct {
	Reason  int     `json:"reason"`
	Content *string `json:"content"`
}

type SendReportParams struct {
	Options  SendReportOptions `json:"options"`
	ThreadID string            `json:"threadId"`
	Type     ThreadType        `json:"type"`
}

// SendReport ports zca-js chat.sendReport.
// POST {profile}/api/report/abuse-v2 | {profile}/api/social/profile/reportabuse
func (a *API) SendReport(ctx context.Context, p SendReportParams) (Raw, error) {
	const op = "sendReport"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	var content any
	if p.Options.Reason == 0 && p.Options.Content != nil {
		content = *p.Options.Content
	}
	if !isGroupThread(p.Type) {
		return a.post(ctx, op, "profile", "/api/report/abuse-v2", map[string]any{
			"idTo":    p.ThreadID,
			"objId":   "person.profile",
			"reason":  strconv.Itoa(p.Options.Reason),
			"content": content,
		})
	}
	if p.Options.Reason != 0 {
		content = ""
	}
	return a.post(ctx, op, "profile", "/api/social/profile/reportabuse", map[string]any{
		"uidTo":   p.ThreadID,
		"type":    14,
		"reason":  p.Options.Reason,
		"content": content,
		"imei":    a.sess.IMEI,
	})
}

// ---------------------------------------------------------------------------
// events
// ---------------------------------------------------------------------------

type SendDeliveredEventParams struct {
	IsSeen   bool            `json:"isSeen"`
	Messages ChatMessageList `json:"messages"`
	Type     ThreadType      `json:"type"`
}

// SendDeliveredEvent ports zca-js chat.sendDeliveredEvent (wraps the package
// function SendDeliveredEvent).
// POST {chat}/api/message/deliveredv2 | {group}/api/group/deliveredv2
// The wrapped function reports only success, so the result is `{}`.
func (a *API) SendDeliveredEvent(ctx context.Context, p SendDeliveredEventParams) (Raw, error) {
	const op = "sendDeliveredEvent"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	if err := SendDeliveredEvent(ctx, a.sess, p.Type, p.Messages, p.IsSeen); err != nil {
		return nil, err
	}
	return chatEmptyResult, nil
}

type SendSeenEventParams struct {
	Messages ChatMessageList `json:"messages"`
	Type     ThreadType      `json:"type"`
}

// SendSeenEvent ports zca-js chat.sendSeenEvent (wraps the package function
// SendSeenEvent).
// POST {chat}/api/message/seenv2 | {group}/api/group/seenv2 (nretry=0)
// The wrapped function reports only success, so the result is `{}`.
func (a *API) SendSeenEvent(ctx context.Context, p SendSeenEventParams) (Raw, error) {
	const op = "sendSeenEvent"
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	if err := SendSeenEvent(ctx, a.sess, p.Type, p.Messages); err != nil {
		return nil, err
	}
	return chatEmptyResult, nil
}

// SendTypingEventParams: DestType is zca-js DestType (1 Group, 3 User, 5
// Page), used for user threads only and defaulting to 3.
type SendTypingEventParams struct {
	ThreadID string     `json:"threadId"`
	Type     ThreadType `json:"type"`
	DestType *int       `json:"destType"`
}

// SendTypingEvent ports zca-js chat.sendTypingEvent (wraps the package
// function SendTypingEvent for the default destType).
// POST {chat}/api/message/typing | {group}/api/group/typing
// The wrapped function reports only success, so the result is `{}` then.
func (a *API) SendTypingEvent(ctx context.Context, p SendTypingEventParams) (Raw, error) {
	const op = "sendTypingEvent"
	if p.ThreadID == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing threadId", op)
	}
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	if !isGroupThread(p.Type) && p.DestType != nil && *p.DestType != 3 {
		return a.post(ctx, op, "chat", "/api/message/typing", map[string]any{
			"toid": p.ThreadID, "destType": *p.DestType, "imei": a.sess.IMEI,
		})
	}
	if err := SendTypingEvent(ctx, a.sess, p.ThreadID, p.Type); err != nil {
		return nil, err
	}
	return chatEmptyResult, nil
}

// ---------------------------------------------------------------------------
// conversation settings
// ---------------------------------------------------------------------------

type SetHiddenConversationsParams struct {
	Hidden   bool       `json:"hidden"`
	ThreadID ChatIDList `json:"threadId"`
	Type     ThreadType `json:"type"`
}

// SetHiddenConversations ports zca-js chat.setHiddenConversations.
// POST {conversation}/api/hiddenconvers/add-remove
func (a *API) SetHiddenConversations(ctx context.Context, p SetHiddenConversationsParams) (Raw, error) {
	const op = "setHiddenConversations"
	if len(p.ThreadID) == 0 {
		return nil, fmt.Errorf("zalo_personal: %s: threadId is required", op)
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	isGroup := chatBoolInt(isGroupThread(p.Type))
	threads := make([]map[string]any, 0, len(p.ThreadID))
	for _, id := range p.ThreadID {
		threads = append(threads, map[string]any{"thread_id": id, "is_group": isGroup})
	}
	payload := map[string]any{"imei": a.sess.IMEI}
	if p.Hidden {
		payload["add_threads"], payload["del_threads"] = jsonString(threads), "[]"
	} else {
		payload["del_threads"], payload["add_threads"] = jsonString(threads), "[]"
	}
	return a.post(ctx, op, "conversation", "/api/hiddenconvers/add-remove", payload)
}

// SetMuteOptions: Duration is a number of seconds (3600, 14400, -1 forever)
// or the string "until8AM"; default -1. Action is 1 mute (default) or 3 unmute.
type SetMuteOptions struct {
	Duration json.RawMessage `json:"duration"`
	Action   *int            `json:"action"`
}

type SetMuteParams struct {
	Params   SetMuteOptions `json:"params"`
	ThreadID string         `json:"threadID"`
	Type     ThreadType     `json:"type"`
}

// SetMute ports zca-js chat.setMute.
// POST {profile}/api/social/profile/setmute
func (a *API) SetMute(ctx context.Context, p SetMuteParams) (Raw, error) {
	const op = "setMute"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	action := chatIntOr(p.Params.Action, 1)
	var duration any = -1
	if d := chatRaw(p.Params.Duration); d != nil && action != 3 {
		raw := d.(json.RawMessage)
		var s string
		switch {
		case json.Unmarshal(raw, &s) == nil:
			if s != "until8AM" {
				return nil, fmt.Errorf("zalo_personal: %s: invalid duration %q", op, s)
			}
			now := time.Now()
			next := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location())
			if now.Hour() >= 8 {
				next = next.AddDate(0, 0, 1)
			}
			duration = int64(next.Sub(now) / time.Second)
		default:
			duration = raw
		}
	}
	muteType := 1
	if isGroupThread(p.Type) {
		muteType = 2
	}
	return a.post(ctx, op, "profile", "/api/social/profile/setmute", map[string]any{
		"toid":      p.ThreadID,
		"duration":  duration,
		"action":    action,
		"startTime": time.Now().Unix(),
		"muteType":  muteType,
		"imei":      a.sess.IMEI,
	})
}

type SetPinnedConversationsParams struct {
	Pinned   bool       `json:"pinned"`
	ThreadID ChatIDList `json:"threadId"`
	Type     ThreadType `json:"type"`
}

// SetPinnedConversations ports zca-js chat.setPinnedConversations.
// POST {conversation}/api/pinconvers/updatev2
func (a *API) SetPinnedConversations(ctx context.Context, p SetPinnedConversationsParams) (Raw, error) {
	prefix := "u"
	if isGroupThread(p.Type) {
		prefix = "g"
	}
	convs := make([]string, 0, len(p.ThreadID))
	for _, id := range p.ThreadID {
		convs = append(convs, prefix+id)
	}
	actionType := 2
	if p.Pinned {
		actionType = 1
	}
	return a.post(ctx, "setPinnedConversations", "conversation", "/api/pinconvers/updatev2",
		map[string]any{"actionType": actionType, "conversations": convs})
}

// UpdatePinConversationsParams: with ActionType set the v2 endpoint is used
// ({actionType, conversations, tab}); otherwise v1 ({version, conversations}).
type UpdatePinConversationsParams struct {
	ActionType    *int            `json:"actionType"`
	Conversations []string        `json:"conversations"`
	Tab           json.RawMessage `json:"tab"`
	Version       *int            `json:"version"`
}

// UpdatePinConversations ports zca-js chat.updatePinConversations.
// POST {conversation}/api/pinconvers/update | {conversation}/api/pinconvers/updatev2
func (a *API) UpdatePinConversations(ctx context.Context, p UpdatePinConversationsParams) (Raw, error) {
	const op = "updatePinConversations"
	if p.Conversations == nil {
		return nil, fmt.Errorf("zalo_personal: %s: missing conversations", op)
	}
	if p.ActionType != nil {
		return a.post(ctx, op, "conversation", "/api/pinconvers/updatev2", map[string]any{
			"actionType": *p.ActionType, "conversations": p.Conversations, "tab": chatRaw(p.Tab),
		})
	}
	return a.post(ctx, op, "conversation", "/api/pinconvers/update", map[string]any{
		"version": chatIntOr(p.Version, 0), "conversations": p.Conversations,
	})
}

// UpdateArchivedChatListParams: Conversations is one {id, type} object or an
// array of them, passed through as `ids`.
type UpdateArchivedChatListParams struct {
	IsArchived    bool            `json:"isArchived"`
	Conversations json.RawMessage `json:"conversations"`
}

// UpdateArchivedChatList ports zca-js chat.updateArchivedChatList.
// POST {label}/api/archivedchat/update
func (a *API) UpdateArchivedChatList(ctx context.Context, p UpdateArchivedChatListParams) (Raw, error) {
	const op = "updateArchivedChatList"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	var ids any
	if c := chatRaw(p.Conversations); c != nil {
		raw := c.(json.RawMessage)
		if raw[0] == '[' {
			ids = raw
		} else {
			ids = []json.RawMessage{raw}
		}
	} else {
		ids = []any{nil} // JS wraps a missing value as [undefined] -> [null]
	}
	actionType := 1
	if p.IsArchived {
		actionType = 0
	}
	return a.post(ctx, op, "label", "/api/archivedchat/update", map[string]any{
		"actionType": actionType,
		"ids":        ids,
		"imei":       a.sess.IMEI,
		"version":    time.Now().UnixMilli(),
	})
}

// UpdateAutoDeleteChatParams: TTL is in milliseconds (0 off, 86400000 one
// day, 604800000 seven days, 1209600000 fourteen days).
type UpdateAutoDeleteChatParams struct {
	TTL      int64      `json:"ttl"`
	ThreadID string     `json:"threadId"`
	Type     ThreadType `json:"type"`
}

// UpdateAutoDeleteChat ports zca-js chat.updateAutoDeleteChat.
// POST {conversation}/api/conv/autodelete/updateConvers
func (a *API) UpdateAutoDeleteChat(ctx context.Context, p UpdateAutoDeleteChatParams) (Raw, error) {
	const op = "updateAutoDeleteChat"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.post(ctx, op, "conversation", "/api/conv/autodelete/updateConvers", map[string]any{
		"threadId":   p.ThreadID,
		"isGroup":    chatBoolInt(isGroupThread(p.Type)),
		"ttl":        p.TTL,
		"clientLang": a.sess.Language,
	})
}

// UpdateBlockSharingConversationParams: IsEnabled is passed through as given.
type UpdateBlockSharingConversationParams struct {
	ThreadID   string          `json:"threadId"`
	IsGroup    bool            `json:"isGroup"`
	IsEnabled  json.RawMessage `json:"isEnabled"`
	ClientLang string          `json:"clientLang"`
}

// UpdateBlockSharingConversation ports zca-js chat.updateBlockSharingConversation.
// POST {conversation}/api/conv/blocksharing/updateConvers
func (a *API) UpdateBlockSharingConversation(ctx context.Context, p UpdateBlockSharingConversationParams) (Raw, error) {
	return a.post(ctx, "updateBlockSharingConversation", "conversation", "/api/conv/blocksharing/updateConvers", map[string]any{
		"threadId":   p.ThreadID,
		"isGroup":    chatBoolInt(p.IsGroup),
		"isEnabled":  chatRaw(p.IsEnabled),
		"clientLang": a.chatLanguage(p.ClientLang),
	})
}

type UpdateHiddenConversPinParams struct {
	Pin string `json:"pin"`
}

var chatPinRegex = regexp.MustCompile(`^\d{4}$`)

// UpdateHiddenConversPin ports zca-js chat.updateHiddenConversPin.
// GET {conversation}/api/hiddenconvers/update-pin
// The pin is sent as its MD5 hex digest (zca-js encryptPin).
func (a *API) UpdateHiddenConversPin(ctx context.Context, p UpdateHiddenConversPinParams) (Raw, error) {
	const op = "updateHiddenConversPin"
	if !chatPinRegex.MatchString(p.Pin) {
		return nil, fmt.Errorf("zalo_personal: %s: pin must be a 4-digit number between 0000-9999", op)
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	return a.get(ctx, op, "conversation", "/api/hiddenconvers/update-pin",
		map[string]any{"new_pin": md5Hash([]byte(p.Pin)), "imei": a.sess.IMEI})
}

// UpdateRecentSearchParams: without Version the current one is fetched with
// getRecentSearchList first (0 when that fails).
type UpdateRecentSearchParams struct {
	Version     *int64          `json:"version"`
	ListRecent  json.RawMessage `json:"listRecent"`
	ListKeyword json.RawMessage `json:"listKeyword"`
}

// UpdateRecentSearch ports zca-js chat.updateRecentSearch.
// POST {recent_search}/api/recentsearch/update
func (a *API) UpdateRecentSearch(ctx context.Context, p UpdateRecentSearchParams) (Raw, error) {
	const op = "updateRecentSearch"
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	var version any = 0
	if p.Version != nil {
		version = *p.Version
	} else if cur, err := a.GetRecentSearchList(ctx, GetRecentSearchListParams{}); err == nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal(cur, &obj) == nil {
			if v := chatRaw(obj["version"]); v != nil {
				version = v
			}
		}
	}
	return a.post(ctx, op, "recent_search", "/api/recentsearch/update", map[string]any{
		"list_recent":  chatRawOr(p.ListRecent, "[]"),
		"version":      version,
		"list_keyword": chatRawOr(p.ListKeyword, "[]"),
		"imei":         a.sess.IMEI,
	})
}

// ---------------------------------------------------------------------------
// translation (Zalo AI)
// ---------------------------------------------------------------------------

// chatReqID is `options.reqId ?? "pcw_" + Date.now()`.
func chatReqID(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return "pcw_" + strconv.FormatInt(time.Now().UnixMilli(), 10)
}

type TranslateMessageParams struct {
	ReqID          string          `json:"reqId"`
	MsgID          json.RawMessage `json:"msgId"`
	ThreadID       string          `json:"threadId"`
	Type           ThreadType      `json:"type"`
	SrcLang        json.RawMessage `json:"srcLang"`
	DesLang        json.RawMessage `json:"desLang"`
	Text           string          `json:"text"`
	ImmutableItems json.RawMessage `json:"immutableItems"`
}

// TranslateMessage ports zca-js chat.translateMessage.
// POST {ai_features}/api/aifeatures/translate/v1/manual
func (a *API) TranslateMessage(ctx context.Context, p TranslateMessageParams) (Raw, error) {
	return a.chatAI(ctx, "translateMessage", http.MethodPost, "/api/aifeatures/translate/v1/manual", map[string]any{
		"reqId":    chatReqID(p.ReqID),
		"msgId":    chatRaw(p.MsgID),
		"threadId": p.ThreadID,
		"type":     int(p.Type),
		"srcLang":  chatRaw(p.SrcLang),
		"desLang":  chatRaw(p.DesLang),
		"msg": map[string]any{
			"text":     p.Text,
			"metadata": map[string]any{"immutableItems": chatRawOr(p.ImmutableItems, "[]")},
		},
	}, false)
}

type TranslateMessageAutoItem struct {
	Text     string `json:"text"`
	Metadata struct {
		Cmi            json.RawMessage `json:"cmi"`
		Gmi            json.RawMessage `json:"gmi"`
		ImmutableItems json.RawMessage `json:"immutableItems"`
	} `json:"metadata"`
}

type TranslateMessageAutoParams struct {
	ReqID    string                     `json:"reqId"`
	ThreadID string                     `json:"threadId"`
	Type     ThreadType                 `json:"type"`
	SrcLang  json.RawMessage            `json:"srcLang"`
	DesLang  json.RawMessage            `json:"desLang"`
	Msgs     []TranslateMessageAutoItem `json:"msgs"`
}

// TranslateMessageAuto ports zca-js chat.translateMessageAuto.
// POST {ai_features}/api/aifeatures/translate/v1/auto
func (a *API) TranslateMessageAuto(ctx context.Context, p TranslateMessageAutoParams) (Raw, error) {
	msgs := make([]map[string]any, 0, len(p.Msgs))
	for _, m := range p.Msgs {
		msgs = append(msgs, map[string]any{
			"text": m.Text,
			"metadata": compact(map[string]any{
				"cmi":            chatRaw(m.Metadata.Cmi),
				"gmi":            chatRaw(m.Metadata.Gmi),
				"immutableItems": chatRawOr(m.Metadata.ImmutableItems, "[]"),
			}),
		})
	}
	return a.chatAI(ctx, "translateMessageAuto", http.MethodPost, "/api/aifeatures/translate/v1/auto", map[string]any{
		"reqId":    chatReqID(p.ReqID),
		"threadId": p.ThreadID,
		"type":     int(p.Type),
		"srcLang":  chatRaw(p.SrcLang),
		"desLang":  chatRaw(p.DesLang),
		"msgs":     msgs,
	}, false)
}

type TranslateMessageSuggestParams struct {
	ReqID          string          `json:"reqId"`
	ThreadID       string          `json:"threadId"`
	Type           ThreadType      `json:"type"`
	SrcLang        json.RawMessage `json:"srcLang"`
	DesLang        json.RawMessage `json:"desLang"`
	Text           string          `json:"text"`
	ImmutableItems json.RawMessage `json:"immutableItems"`
}

// TranslateMessageSuggest ports zca-js chat.translateMessageSuggest.
// POST {ai_features}/api/aifeatures/translate/v1/suggest
func (a *API) TranslateMessageSuggest(ctx context.Context, p TranslateMessageSuggestParams) (Raw, error) {
	return a.chatAI(ctx, "translateMessageSuggest", http.MethodPost, "/api/aifeatures/translate/v1/suggest", map[string]any{
		"reqId":    chatReqID(p.ReqID),
		"threadId": p.ThreadID,
		"type":     int(p.Type),
		"srcLang":  chatRaw(p.SrcLang),
		"desLang":  chatRaw(p.DesLang),
		"msg": map[string]any{
			"text":     p.Text,
			"metadata": map[string]any{"immutableItems": chatRawOr(p.ImmutableItems, "[]")},
		},
	}, false)
}

// UpdateTranslateSettingParams is the settings object, sent unchanged as the
// request params (zca-js encrypts `options` as is).
type UpdateTranslateSettingParams map[string]json.RawMessage

// UpdateTranslateSetting ports zca-js chat.updateTranslateSetting.
// POST {ai_features}/api/aifeatures/translate/v1/setting
func (a *API) UpdateTranslateSetting(ctx context.Context, p UpdateTranslateSettingParams) (Raw, error) {
	payload := make(map[string]any, len(p))
	for k, v := range p {
		payload[k] = v // null values are kept, as JSON.stringify keeps them
	}
	return a.chatAI(ctx, "updateTranslateSetting", http.MethodPost, "/api/aifeatures/translate/v1/setting", payload, false)
}

// ---------------------------------------------------------------------------
// sendMessage
// ---------------------------------------------------------------------------

// SendMessageMention is one @mention of an outgoing group message. Pos / Len
// are UTF-16 offsets into the text; UID "-1" mentions everyone.
type SendMessageMention struct {
	Pos int    `json:"pos"`
	UID string `json:"uid"`
	Len int    `json:"len"`
}

// SendMessageContent is the zca-js MessageContent object.
//
//   - Styles: [{start, len, st, indentSize?}] with st one of the zca-js
//     TextStyle values (b, i, u, s, c_db342e, c_f27806, c_f7b503, c_15a85f,
//     f_13, f_18, lst_1, lst_2, ind_$).
//   - Urgency: 0 default, 1 important, 2 urgent.
//   - Quote: the TMessage being replied to.
//   - Attachments: local file paths (one path or an array).
type SendMessageContent struct {
	Msg         string               `json:"msg"`
	Styles      []map[string]any     `json:"styles"`
	Urgency     int                  `json:"urgency"`
	Quote       *TMessage            `json:"quote"`
	Mentions    []SendMessageMention `json:"mentions"`
	Attachments ChatIDList           `json:"attachments"`
	TTL         int                  `json:"ttl"`
}

// UnmarshalJSON accepts a bare string as shorthand for {"msg": "..."}.
func (c *SendMessageContent) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		*c = SendMessageContent{}
		return json.Unmarshal(data, &c.Msg)
	}
	type plain SendMessageContent
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*c = SendMessageContent(v)
	return nil
}

type SendMessageParams struct {
	Message  *SendMessageContent `json:"message"`
	ThreadID string              `json:"threadId"`
	Type     ThreadType          `json:"type"`
}

func (c *SendMessageContent) chatUrgent() bool { return c.Urgency == 1 || c.Urgency == 2 }

func chatFileExt(path string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
}

// chatMentions ports handleMentions: it filters the mentions, enforces the
// total-length guard and returns the mentionInfo string ("" when none).
func chatMentions(op string, t ThreadType, msg string, mentions []SendMessageMention) (string, []OutMention, error) {
	if !isGroupThread(t) {
		return "", nil, nil
	}
	total := 0
	out := make([]OutMention, 0, len(mentions))
	for _, m := range mentions {
		if m.Pos < 0 || m.UID == "" || m.Len <= 0 {
			continue
		}
		total += m.Len
		out = append(out, OutMention{UID: m.UID, Pos: m.Pos, Len: m.Len})
	}
	if total > utf16Len(msg) {
		return "", nil, fmt.Errorf("zalo_personal: %s: invalid mentions: total mention characters exceed message length", op)
	}
	info, _ := buildMentionInfo(msg, out)
	return info, out, nil
}

// chatTextProperties ports handleStyles.
func chatTextProperties(styles []map[string]any) string {
	out := make([]map[string]any, 0, len(styles))
	for _, s := range styles {
		item := make(map[string]any, len(s))
		for k, v := range s {
			if k != "indentSize" && v != nil {
				item[k] = v
			}
		}
		if st, _ := s["st"].(string); st == "ind_$" {
			indent := "1"
			switch v := s["indentSize"].(type) {
			case float64:
				indent = strconv.FormatFloat(v, 'f', -1, 64)
			case int:
				indent = strconv.Itoa(v)
			}
			item["st"] = "ind_" + indent + "0"
		}
		out = append(out, item)
	}
	return jsonString(map[string]any{"styles": out, "ver": 0})
}

// chatSendText ports handleMessage + send. The plain case (no styles, no
// urgency, no ttl) is delegated to SendText.
func (a *API) chatSendText(ctx context.Context, m *SendMessageContent, threadID string, t ThreadType) (string, error) {
	const op = "sendMessage"
	if m.Msg == "" {
		return "", fmt.Errorf("zalo_personal: %s: missing message content", op)
	}
	isGroup := isGroupThread(t)
	mentionInfo, mentions, err := chatMentions(op, t, m.Msg, m.Mentions)
	if err != nil {
		return "", err
	}
	if q := m.Quote; q != nil {
		if q.Content.String == nil && q.MsgType == "webchat" {
			return "", fmt.Errorf("zalo_personal: %s: this kind of `webchat` quote type is not available", op)
		}
		if q.MsgType == "group.poll" {
			return "", fmt.Errorf("zalo_personal: %s: the `group.poll` quote type is not available", op)
		}
	}
	if len(m.Styles) == 0 && !m.chatUrgent() && m.TTL == 0 {
		return SendText(ctx, a.sess, threadID, t, m.Msg, SendOptions{Quote: m.Quote, Mentions: mentions})
	}

	payload := map[string]any{
		"message":  m.Msg,
		"clientId": time.Now().UnixMilli(),
		"ttl":      m.TTL,
	}
	service, base := "chat", "/api/message"
	if isGroup {
		service, base = "group", "/api/group"
		payload["grid"] = threadID
		payload["visibility"] = 0
		if mentionInfo != "" {
			payload["mentionInfo"] = mentionInfo
		}
	} else {
		payload["toid"] = threadID
		payload["imei"] = a.sess.IMEI
	}
	var path string
	switch {
	case m.Quote != nil:
		applyQuote(payload, m.Quote, isGroup)
		path = base + "/quote"
	case isGroup && mentionInfo != "":
		path = base + "/mention"
	case isGroup:
		path = base + "/sendmsg"
	default:
		path = base + "/sms"
	}
	if len(m.Styles) > 0 {
		payload["textProperties"] = chatTextProperties(m.Styles)
	}
	if m.chatUrgent() {
		payload["metaData"] = map[string]any{"urgency": m.Urgency}
	}
	data, err := a.do(ctx, req{Op: op, Service: service, Path: path, Method: http.MethodPost,
		Payload: payload, Query: map[string]any{"nretry": 0}})
	if err != nil {
		return "", err
	}
	return parseMsgID(data, op)
}

// chatSendGIF ports the gif branch of handleAttachment: the gif is uploaded
// as its own thumbnail ({file}/api/message/upthumb) and then posted as a
// multipart body to {file}/api/{message|group}/gif with the params in the
// query string.
func (a *API) chatSendGIF(ctx context.Context, m *SendMessageContent, msg, path, threadID string, t ThreadType) (string, error) {
	const op = "sendMessage"
	if err := checkFileSize(a.sess, path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("zalo_personal: %s: read gif: %w", op, err)
	}
	width, height := imageDimensions(data)
	thumbRes, err := a.doUpload(ctx, upload{
		Op: op, Service: "file", Path: "/api/message/upthumb",
		Payload:   map[string]any{"clientId": time.Now().UnixMilli(), "imei": a.sess.IMEI},
		FieldName: "fileContent", FileName: "blob", MimeType: "image/png", Data: data,
	})
	if err != nil {
		return "", err
	}
	var thumb struct {
		URL *string `json:"url"`
	}
	_ = json.Unmarshal(thumbRes, &thumb)

	payload := map[string]any{
		"clientId":   strconv.FormatInt(time.Now().UnixMilli(), 10),
		"fileName":   filepath.Base(path),
		"totalSize":  len(data),
		"width":      width,
		"height":     height,
		"msg":        msg,
		"type":       1,
		"ttl":        m.TTL,
		"checksum":   md5Hash(data),
		"totalChunk": 1,
		"chunkId":    1,
	}
	if thumb.URL != nil {
		payload["thumb"] = *thumb.URL
	}
	prefix := "/api/message/"
	if isGroupThread(t) {
		prefix = "/api/group/"
		payload["visibility"] = 0
		payload["grid"] = threadID
	} else {
		payload["toid"] = threadID
	}
	if m.chatUrgent() {
		payload["metaData"] = map[string]any{"urgency": m.Urgency}
	}
	res, err := a.doUpload(ctx, upload{
		Op: op, Service: "file", Path: prefix + "gif", Payload: payload,
		Query:     map[string]any{"type": "1", "nretry": "0"},
		FieldName: "chunkContent", FileName: filepath.Base(path), Data: data,
	})
	if err != nil {
		return "", err
	}
	return parseMsgID(res, op)
}

// chatSendAttachments ports handleAttachment + send. Non-gif files are
// uploaded first (images through UploadImage, everything else through
// UploadFile), then sent in order; gifs go last. A single image or file
// without ttl / urgency / mentions goes through SendImage / SendFile; albums
// (2+ files) and the optional fields are sent here with the zca-js payload.
func (a *API) chatSendAttachments(ctx context.Context, m *SendMessageContent, msg string, mentions []SendMessageMention, threadID string, t ThreadType) ([]string, error) {
	const op = "sendMessage"
	isGroup := isGroupThread(t)
	all := []string(m.Attachments)
	canBeDesc := len(all) == 1 && IsImageFile(all[0])

	var gifs, files []string
	for _, p := range all {
		if chatFileExt(p) == "gif" {
			gifs = append(gifs, p)
		} else {
			files = append(files, p)
		}
	}

	type uploaded struct {
		img  *ImageUploadResult
		file *FileUploadResult
	}
	ups := make([]uploaded, 0, len(files))
	for _, p := range files {
		if IsImageFile(p) {
			res, err := UploadImage(ctx, a.sess, threadID, t, p)
			if err != nil {
				return nil, err
			}
			ups = append(ups, uploaded{img: res})
			continue
		}
		res, err := UploadFile(ctx, a.sess, a.ln, threadID, t, p)
		if err != nil {
			return nil, err
		}
		ups = append(ups, uploaded{file: res})
	}

	mentionInfo, _, err := chatMentions(op, t, msg, mentions)
	if err != nil {
		return nil, err
	}
	if !(len(files) == 1 && canBeDesc && m.Quote == nil) {
		mentionInfo = ""
	}
	isMulti := len(files) > 1
	urgent := m.chatUrgent()
	simple := !isMulti && m.TTL == 0 && !urgent && mentionInfo == ""

	clientID := time.Now().UnixMilli()
	groupLayoutID := strconv.FormatInt(clientID, 10)
	indexInGroup := 0
	prefix := "/api/message/"
	if isGroup {
		prefix = "/api/group/"
	}
	send := func(path string, payload map[string]any) (string, error) {
		if isGroup {
			payload["grid"] = threadID
		} else {
			payload["toid"] = threadID
		}
		if urgent {
			payload["metaData"] = map[string]any{"urgency": m.Urgency}
		}
		data, err := a.do(ctx, req{Op: op, Service: "file", Path: prefix + path, Method: http.MethodPost,
			Payload: payload, Query: map[string]any{"nretry": "0"}})
		if err != nil {
			return "", err
		}
		return parseMsgID(data, op)
	}

	ids := make([]string, 0, len(all))
	for _, u := range ups {
		var (
			id  string
			err error
		)
		switch {
		case u.img != nil && simple:
			id, err = SendImage(ctx, a.sess, threadID, t, u.img, msg)
		case u.img != nil:
			payload := map[string]any{
				"photoId":  u.img.PhotoID,
				"clientId": strconv.FormatInt(clientID, 10),
				"desc":     msg,
				"width":    u.img.Width,
				"height":   u.img.Height,
				"rawUrl":   u.img.NormalURL,
				"hdUrl":    u.img.HDUrl,
				"thumbUrl": u.img.ThumbURL,
				"hdSize":   strconv.Itoa(u.img.TotalSize),
				"zsource":  -1,
				"ttl":      m.TTL,
				"jcp":      `{"convertible":"jxl"}`,
			}
			clientID++
			if isGroup {
				payload["oriUrl"] = u.img.NormalURL
			} else {
				payload["normalUrl"] = u.img.NormalURL
			}
			if isMulti {
				payload["groupLayoutId"] = groupLayoutID
				payload["isGroupLayout"] = 1
				payload["idInGroup"] = indexInGroup
				payload["totalItemInGroup"] = len(ups)
				payload["extMsgProp"] = `{"groupMediaMsg":{"groupLayoutId":"` + groupLayoutID + `"}}`
				indexInGroup++
			}
			if mentionInfo != "" {
				payload["mentionInfo"] = mentionInfo
			}
			id, err = send("photo_original/send", payload)
		case simple:
			id, err = SendFile(ctx, a.sess, threadID, t, u.file)
		default:
			id, err = send("asyncfile/msg", map[string]any{
				"fileId":      u.file.FileID,
				"checksum":    u.file.Checksum,
				"checksumSha": "",
				"extention":   strings.TrimPrefix(filepath.Ext(u.file.FileName), "."),
				"totalSize":   u.file.TotalSize,
				"fileName":    u.file.FileName,
				"clientId":    u.file.ClientFileID.String(),
				"fType":       1,
				"fileCount":   0,
				"fdata":       "{}",
				"fileUrl":     u.file.FileURL,
				"zsource":     -1,
				"ttl":         m.TTL,
			})
		}
		if err != nil {
			return ids, err
		}
		ids = append(ids, id)
	}
	for _, g := range gifs {
		id, err := a.chatSendGIF(ctx, m, msg, g, threadID, t)
		if err != nil {
			return ids, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// SendMessage ports zca-js chat.sendMessage.
// POST {chat}/api/message/{sms|quote} | {group}/api/group/{sendmsg|mention|quote} (nretry=0)
// attachments: POST {file}/api/{message|group}/{photo_original/send|asyncfile/msg|gif} (nretry=0)
//
// Plain text (with optional quote and mentions) is delegated to SendText; a
// single image / file to UploadImage+SendImage / UploadFile+SendFile. Styles,
// urgency, ttl, photo albums (2+ files share one groupLayoutId) and gifs are
// built here with the zca-js payloads. Attachments are sent one after the
// other (zca-js fires them in parallel).
//
// The result is {"message": {"msgId": "..."} | null, "attachment":
// [{"msgId": "..."}, ...]}, the shape zca-js resolves with (msgId only).
func (a *API) SendMessage(ctx context.Context, p SendMessageParams) (Raw, error) {
	const op = "sendMessage"
	if p.Message == nil {
		return nil, fmt.Errorf("zalo_personal: %s: missing message content", op)
	}
	if p.ThreadID == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing threadId", op)
	}
	if err := chatCheckType(op, p.Type); err != nil {
		return nil, err
	}
	if err := a.chatSession(op); err != nil {
		return nil, err
	}
	m := p.Message
	atts := []string(m.Attachments)
	if m.Msg == "" && len(atts) == 0 {
		return nil, fmt.Errorf("zalo_personal: %s: missing message content", op)
	}
	if a.sess.Settings != nil {
		if limit := a.sess.Settings.Features.Sharefile.MaxFile; limit > 0 && len(atts) > limit {
			return nil, fmt.Errorf("zalo_personal: %s: exceed maximum file of %d", op, limit)
		}
	}
	for _, f := range atts {
		if !IsImageFile(f) && chatFileExt(f) != "gif" && a.ln == nil {
			return nil, fmt.Errorf("zalo_personal: %s: sending the file %q needs a connected listener (the file URL arrives over the socket)", op, filepath.Base(f))
		}
	}

	type sent struct {
		MsgID string `json:"msgId"`
	}
	result := struct {
		Message    *sent  `json:"message"`
		Attachment []sent `json:"attachment"`
	}{Attachment: []sent{}}

	msg, mentions := m.Msg, m.Mentions
	if len(atts) > 0 {
		canBeDesc := len(atts) == 1 && IsImageFile(atts[0])
		if (!canBeDesc && msg != "") || (msg != "" && m.Quote != nil) {
			// zca-js sends the text and the attachments separately here.
			id, err := a.chatSendText(ctx, m, p.ThreadID, p.Type)
			if err != nil {
				return nil, err
			}
			result.Message = &sent{MsgID: id}
			msg, mentions = "", nil
		}
		ids, err := a.chatSendAttachments(ctx, m, msg, mentions, p.ThreadID, p.Type)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			result.Attachment = append(result.Attachment, sent{MsgID: id})
		}
		msg = ""
	}
	if msg != "" {
		id, err := a.chatSendText(ctx, m, p.ThreadID, p.Type)
		if err != nil {
			return nil, err
		}
		result.Message = &sent{MsgID: id}
	}
	return json.Marshal(result)
}
