package protocol

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// OutMention is an @mention placed in an outgoing group message.
// Pos/Len are offsets into the message text (UTF-16 code units, as the Zalo
// clients count them). UID "-1" mentions everyone.
type OutMention struct {
	UID string
	Pos int
	Len int
}

// Text style codes (zca-js TextStyle). A style applies to a range of the
// message text; ranges may overlap (e.g. bold + red on the same words).
const (
	StyleBold          = "b"
	StyleItalic        = "i"
	StyleUnderline     = "u"
	StyleStrikeThrough = "s"
	StyleRed           = "c_db342e"
	StyleOrange        = "c_f27806"
	StyleYellow        = "c_f7b503"
	StyleGreen         = "c_15a85f"
	StyleSmall         = "f_13"
	StyleBig           = "f_18"
)

// TextStyle formats Len UTF-16 code units of the message starting at Start
// (the same units JavaScript string indices use, which is what Zalo counts).
type TextStyle struct {
	Start int    `json:"start"`
	Len   int    `json:"len"`
	St    string `json:"st"`
}

// Urgency labels a whole message (zca-js Urgency).
const (
	UrgencyDefault   = 0
	UrgencyImportant = 1
	UrgencyUrgent    = 2
)

// SendOptions carries the optional parts of an outgoing text message.
type SendOptions struct {
	// Quote makes the message a reply to this (previously received) message.
	Quote *TMessage
	// Mentions are applied to group messages only; ignored for DMs.
	Mentions []OutMention
	// Styles formats ranges of the text (bold, italic, colour, size...).
	Styles []TextStyle
	// Urgency marks the message "Important" (1) or "Urgent" (2).
	Urgency int
}

// buildTextProperties returns the `textProperties` JSON for the given styles
// (zca-js handleStyles), dropping ranges that fall outside the text. ok is
// false when nothing valid remains.
func buildTextProperties(text string, styles []TextStyle) (string, bool) {
	textLen := utf16Len(text)
	valid := make([]TextStyle, 0, len(styles))
	for _, st := range styles {
		if st.St == "" || st.Len <= 0 || st.Start < 0 || st.Start+st.Len > textLen {
			continue
		}
		valid = append(valid, st)
	}
	if len(valid) == 0 {
		return "", false
	}
	blob, err := json.Marshal(map[string]any{"styles": valid, "ver": 0})
	if err != nil {
		return "", false
	}
	return string(blob), true
}

// SendMessage sends a plain text message to a user or group.
// threadID: user UID (DM) or group ID (group).
func SendMessage(ctx context.Context, sess *Session, threadID string, threadType ThreadType, text string) (string, error) {
	return SendText(ctx, sess, threadID, threadType, text, SendOptions{})
}

// SendText sends a text message, optionally as a quoted reply and/or with
// @mentions. Endpoints and payloads follow zca-js sendMessage:
//
//	DM:    /api/message/sms            (quote: /api/message/quote)
//	group: /api/group/sendmsg | /api/group/mention (quote: /api/group/quote)
func SendText(ctx context.Context, sess *Session, threadID string, threadType ThreadType, text string, opts SendOptions) (string, error) {
	if text == "" {
		return "", fmt.Errorf("zalo_personal: message text cannot be empty")
	}
	isGroup := threadType == ThreadTypeGroup

	serviceKey := "chat"
	basePath := "/api/message"
	if isGroup {
		serviceKey = "group"
		basePath = "/api/group"
	}

	payload := map[string]any{
		"message":  text,
		"clientId": time.Now().UnixMilli(),
		"ttl":      0,
	}
	if isGroup {
		payload["grid"] = threadID
		payload["visibility"] = 0
	} else {
		payload["toid"] = threadID
		payload["imei"] = sess.IMEI
	}

	hasMentions := false
	if isGroup {
		if mentionInfo, ok := buildMentionInfo(text, opts.Mentions); ok {
			payload["mentionInfo"] = mentionInfo
			hasMentions = true
		}
	}

	if props, ok := buildTextProperties(text, opts.Styles); ok {
		payload["textProperties"] = props
	}
	if opts.Urgency == UrgencyImportant || opts.Urgency == UrgencyUrgent {
		payload["metaData"] = map[string]any{"urgency": opts.Urgency}
	}

	var apiPath string
	switch {
	case opts.Quote != nil:
		applyQuote(payload, opts.Quote, isGroup)
		apiPath = basePath + "/quote"
	case isGroup && hasMentions:
		apiPath = basePath + "/mention"
	case isGroup:
		apiPath = basePath + "/sendmsg"
	default:
		apiPath = basePath + "/sms"
	}

	data, err := callAPI(ctx, sess, apiCall{
		Op:      "send message",
		Service: serviceKey,
		Path:    apiPath,
		Method:  http.MethodPost,
		Payload: payload,
		Query:   map[string]any{"nretry": 0},
	})
	if err != nil {
		return "", err
	}
	return parseMsgID(data, "send message")
}

// parseMsgID reads {"msgId": ...} from a decrypted send response.
//
// Zalo sometimes answers with a bare JSON string instead. A string that
// holds the object itself is a success sent double-encoded; any other string
// is a refusal (see RefusedError), reported with Zalo's own words so that
// nobody has to guess why the message did not go.
func parseMsgID(data json.RawMessage, op string) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	var result struct {
		MsgID json.Number `json:"msgId"`
	}
	err := json.Unmarshal(data, &result)
	if err == nil {
		return result.MsgID.String(), nil
	}
	var text string
	if json.Unmarshal(data, &text) != nil {
		return "", fmt.Errorf("zalo_personal: parse %s result: %w", op, err)
	}
	if json.Unmarshal([]byte(text), &result) == nil && result.MsgID != "" {
		return result.MsgID.String(), nil
	}
	return "", &RefusedError{Op: op, Reply: shortReply(text)}
}

// shortReply keeps a server answer short enough for a log line or an error.
func shortReply(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// buildMentionInfo validates mentions and returns the JSON string Zalo expects.
// Returns ok=false when there is nothing valid to send.
func buildMentionInfo(text string, mentions []OutMention) (string, bool) {
	type wireMention struct {
		Pos  int    `json:"pos"`
		UID  string `json:"uid"`
		Len  int    `json:"len"`
		Type int    `json:"type"`
	}
	textLen := utf16Len(text)
	total := 0
	out := make([]wireMention, 0, len(mentions))
	for _, m := range mentions {
		if m.UID == "" || m.Pos < 0 || m.Len <= 0 || m.Pos+m.Len > textLen {
			continue
		}
		typ := 0
		if m.UID == MentionAllUID {
			typ = 1
		}
		total += m.Len
		out = append(out, wireMention{Pos: m.Pos, UID: m.UID, Len: m.Len, Type: typ})
	}
	if len(out) == 0 || total > textLen {
		return "", false
	}
	blob, err := json.Marshal(out)
	if err != nil {
		return "", false
	}
	return string(blob), true
}

// utf16Len counts UTF-16 code units, matching JavaScript's String.length,
// which is what Zalo clients use for mention offsets.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// applyQuote adds the qmsg* fields for a quoted reply (zca-js handleMessage).
func applyQuote(payload map[string]any, q *TMessage, isGroup bool) {
	payload["qmsgOwner"] = q.UIDFrom
	payload["qmsgId"] = q.MsgID
	payload["qmsgCliId"] = q.CliMsgID
	payload["qmsgType"] = clientMessageType(q.MsgType)
	payload["qmsgTs"] = q.TS
	payload["qmsg"] = q.Content.Text() // empty for non-text quotes, as in zca-js
	payload["qmsgTTL"] = q.TTL
	if isGroup {
		if attach := quoteAttach(q); attach != "" {
			payload["qmsgAttach"] = attach
		}
	}
}

// quoteAttach builds qmsgAttach for group quotes: the original propertyExt for
// text messages, or the attachment object with normalised URL fields.
func quoteAttach(q *TMessage) string {
	if q.Content.String != nil {
		if len(q.PropertyExt) == 0 {
			return ""
		}
		return string(q.PropertyExt)
	}
	if len(q.Content.Raw) == 0 {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(q.Content.Raw, &obj) != nil {
		return ""
	}
	if v, ok := obj["thumb"]; ok {
		obj["thumbUrl"] = v
	}
	if v, ok := obj["href"]; ok {
		obj["oriUrl"] = v
		obj["normalUrl"] = v
	}
	blob, err := json.Marshal(obj)
	if err != nil {
		return ""
	}
	return string(blob)
}

// clientMessageType maps a Zalo msgType to the numeric client type used in
// quote payloads (zca-js getClientMessageType).
func clientMessageType(msgType string) int {
	switch msgType {
	case "chat.voice":
		return 31
	case "chat.photo":
		return 32
	case "chat.sticker":
		return 36
	case "chat.doodle":
		return 37
	case "chat.recommended", "chat.link":
		return 38
	case "chat.location.new":
		return 43
	case "chat.video.msg":
		return 44
	case "share.file":
		return 46
	case "chat.gif":
		return 49
	default: // "webchat" and unknown
		return 1
	}
}

// CanQuote reports whether a received message can be used as a quote target.
// zca-js refuses polls and non-text "webchat" payloads.
func CanQuote(q *TMessage) bool {
	if q == nil || q.MsgID == "" || q.CliMsgID == "" {
		return false
	}
	if q.MsgType == "group.poll" {
		return false
	}
	if q.MsgType == "webchat" && q.Content.String == nil {
		return false
	}
	return true
}

// SendTypingEvent sends a typing indicator to a user or group.
// Zalo typing lasts ~5s server-side; callers should re-send every 3-4s.
func SendTypingEvent(ctx context.Context, sess *Session, threadID string, threadType ThreadType) error {
	serviceKey := "chat"
	apiPath := "/api/message/typing"
	if threadType == ThreadTypeGroup {
		serviceKey = "group"
		apiPath = "/api/group/typing"
	}

	baseURL := getServiceURL(sess, serviceKey)
	if baseURL == "" {
		return fmt.Errorf("zalo_personal: no service URL for %s", serviceKey)
	}

	payload := map[string]any{"imei": sess.IMEI}
	if threadType == ThreadTypeGroup {
		payload["grid"] = threadID
	} else {
		payload["toid"] = threadID
		payload["destType"] = 3 // DestTypeUser
	}

	encData, err := encryptPayload(sess, payload)
	if err != nil {
		return fmt.Errorf("zalo_personal: encrypt typing payload: %w", err)
	}

	typingURL := makeURL(sess, baseURL+apiPath, nil, true)
	form := buildFormBody(map[string]string{"params": encData})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, typingURL, form)
	if err != nil {
		return err
	}
	setDefaultHeaders(req, sess)

	resp, err := sess.Client.Do(req)
	if err != nil {
		return fmt.Errorf("zalo_personal: send typing: %w", err)
	}
	defer resp.Body.Close()

	var envelope Response[any]
	if err := readJSON(resp, &envelope); err != nil {
		return fmt.Errorf("zalo_personal: parse typing response: %w", err)
	}
	if envelope.ErrorCode != 0 {
		return &APIError{Op: "typing", Code: envelope.ErrorCode, Message: envelope.ErrorMessage}
	}
	return nil
}

// getServiceURL extracts a service base URL from LoginInfo. Accepts any key
// of zpw_service_map_v3 (chat, group, file, profile, group_poll, reaction, ...).
func getServiceURL(sess *Session, service string) string {
	if sess == nil || sess.LoginInfo == nil {
		return ""
	}
	return sess.LoginInfo.ZpwServiceMapV3.Service(service)
}

// encryptPayload encrypts a JSON payload with the session's secret key via AES-CBC.
func encryptPayload(sess *Session, payload map[string]any) (string, error) {
	blob, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	key, err := base64.StdEncoding.DecodeString(sess.SecretKey)
	if err != nil {
		return "", fmt.Errorf("decode secret key: %w", err)
	}
	return EncodeAESCBC(key, string(blob), false)
}
