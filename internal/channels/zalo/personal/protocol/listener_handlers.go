package protocol

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"
)

// --- Message handlers ---

func (ln *Listener) handleUserMessages(ctx context.Context, data string, encType uint) {
	ln.mu.RLock()
	ck := ln.cipherKey
	ln.mu.RUnlock()

	payload, err := ln.decryptEventData(data, encType, ck)
	if err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: decrypt user msg: %w", err))
		return
	}

	var envelope struct {
		Data struct {
			Msgs []json.RawMessage `json:"msgs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: parse user msgs: %w", err))
		return
	}

	for _, raw := range envelope.Data.Msgs {
		var msg TMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msgID, cliMsgID, ok := parseUndo(msg.Content); ok {
			ln.emitUndo(ctx, msg, msgID, cliMsgID, false)
			continue
		}
		um := NewUserMessage(ln.sess.UID, msg)
		if um.IsSelf() {
			continue // skip self-sent messages
		}
		emit(ctx, ln.messageCh, Message(um))
	}
}

func (ln *Listener) handleGroupMessages(ctx context.Context, data string, encType uint) {
	ln.mu.RLock()
	ck := ln.cipherKey
	ln.mu.RUnlock()

	payload, err := ln.decryptEventData(data, encType, ck)
	if err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: decrypt group msg: %w", err))
		return
	}

	var envelope struct {
		Data struct {
			GroupMsgs []json.RawMessage `json:"groupMsgs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: parse group msgs: %w", err))
		return
	}

	for _, raw := range envelope.Data.GroupMsgs {
		var msg TGroupMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msgID, cliMsgID, ok := parseUndo(msg.Content); ok {
			ln.emitUndo(ctx, msg.TMessage, msgID, cliMsgID, true)
			continue
		}
		gm := NewGroupMessage(ln.sess.UID, msg)
		if gm.IsSelf() {
			continue
		}
		emit(ctx, ln.messageCh, Message(gm))
	}
}

// --- Control events (cmd=601) ---

func (ln *Listener) handleControlEvents(ctx context.Context, data string, encType uint) {
	ln.mu.RLock()
	ck := ln.cipherKey
	ln.mu.RUnlock()

	payload, err := ln.decryptEventData(data, encType, ck)
	if err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: decrypt control event: %w", err))
		return
	}

	var envelope struct {
		Data struct {
			Controls []struct {
				Content struct {
					ActType string          `json:"act_type"`
					Act     string          `json:"act"`
					FileID  any             `json:"fileId"` // can be string or number
					Data    json.RawMessage `json:"data"`   // can be object {"url":"..."} or string
				} `json:"content"`
			} `json:"controls"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: parse control event: %w", err))
		return
	}

	for _, ctrl := range envelope.Data.Controls {
		switch ctrl.Content.ActType {
		case "file_done":
			// handled below
		case "group":
			ln.emitGroupEvent(ctx, ctrl.Content.Act, ctrl.Content.Data)
			continue
		case "fr":
			ln.emitFriendEvent(ctx, ctrl.Content.Act, ctrl.Content.Data)
			continue
		default:
			continue
		}
		if ctrl.Content.FileID == nil {
			continue
		}
		// FileID can be string or number (float64 from JSON).
		// fmt.Sprint on large float64 produces scientific notation (3.15e+11),
		// but callbacks are registered with the plain decimal string.
		fileID := anyToDecimalString(ctrl.Content.FileID)
		// Data can be an object {"url":"..."} or a plain string; extract URL from either.
		var fileURL string
		if len(ctrl.Content.Data) > 0 {
			if ctrl.Content.Data[0] == '{' {
				var dataObj struct {
					URL string `json:"url"`
				}
				if json.Unmarshal(ctrl.Content.Data, &dataObj) == nil {
					fileURL = dataObj.URL
				}
			} else {
				json.Unmarshal(ctrl.Content.Data, &fileURL)
			}
		}

		slog.Debug("zalo_personal file upload completed", "file_id", fileID, "url_len", len(fileURL))

		if val, ok := ln.uploadCallbacks.LoadAndDelete(fileID); ok {
			ch := val.(chan string)
			select {
			case ch <- fileURL:
			default:
			}
		}
	}
}

// --- Non-message events ---

// emitUndo publishes a recall notice. The frame is a regular message frame
// whose content object carries "deleteMsg"; it must never reach the message
// channel, where it would look like an empty attachment.
func (ln *Listener) emitUndo(ctx context.Context, msg TMessage, msgID, cliMsgID string, isGroup bool) {
	ev := Event{Kind: EventUndo, MsgID: msgID, CliMsgID: cliMsgID, ActorID: msg.UIDFrom}
	ev.IsSelf = msg.UIDFrom == DefaultUIDSelf
	if ev.IsSelf {
		ev.ActorID = ln.sess.UID
	}
	switch {
	case isGroup:
		ev.ThreadType = ThreadTypeGroup
		ev.ThreadID = msg.IDTo
	case ev.IsSelf:
		ev.ThreadID = msg.IDTo
	default:
		ev.ThreadID = msg.UIDFrom
	}
	emit(ctx, ln.eventCh, ev)
}

// emitGroupEvent publishes a group control event (join, leave, remove_member,
// update_setting, ...). Like zca-js, "join_reject" is ignored: Zalo sends it
// alongside "join" when an admin approves a request.
func (ln *Listener) emitGroupEvent(ctx context.Context, act string, data json.RawMessage) {
	if act == "join_reject" {
		return
	}
	data = unwrapJSONString(data)
	threadID, isSelf, actor := groupEventIsSelf(ln.sess.UID, data)
	emit(ctx, ln.eventCh, Event{
		Kind: EventGroup, ThreadType: ThreadTypeGroup, ThreadID: threadID,
		ActorID: actor, IsSelf: isSelf, Act: act, Data: data,
	})
}

// emitFriendEvent publishes a friend control event. Like zca-js, the legacy
// "req" act is ignored because Zalo also sends "req_v2" for the same request.
func (ln *Listener) emitFriendEvent(ctx context.Context, act string, data json.RawMessage) {
	if act == "req" {
		return
	}
	emit(ctx, ln.eventCh, Event{Kind: EventFriend, Act: act, Data: unwrapJSONString(data)})
}

// handleReactions processes cmd 612 frames.
func (ln *Listener) handleReactions(ctx context.Context, data string, encType uint) {
	ln.mu.RLock()
	ck := ln.cipherKey
	ln.mu.RUnlock()

	payload, err := ln.decryptEventData(data, encType, ck)
	if err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: decrypt reaction: %w", err))
		return
	}
	var envelope struct {
		Data struct {
			Reacts      []reactionFrame `json:"reacts"`
			ReactGroups []reactionFrame `json:"reactGroups"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: parse reaction: %w", err))
		return
	}
	for _, r := range envelope.Data.Reacts {
		if ev, ok := r.toEvent(ln.sess.UID, false); ok {
			emit(ctx, ln.eventCh, ev)
		}
	}
	for _, r := range envelope.Data.ReactGroups {
		if ev, ok := r.toEvent(ln.sess.UID, true); ok {
			emit(ctx, ln.eventCh, ev)
		}
	}
}

// handleTypingEvents processes cmd 602 frames (act_type "typing").
func (ln *Listener) handleTypingEvents(ctx context.Context, data string, encType uint) {
	ln.mu.RLock()
	ck := ln.cipherKey
	ln.mu.RUnlock()

	payload, err := ln.decryptEventData(data, encType, ck)
	if err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: decrypt typing: %w", err))
		return
	}
	var envelope struct {
		Data struct {
			Actions []struct {
				ActType string `json:"act_type"`
				Act     string `json:"act"`
				Data    string `json:"data"` // object body without the surrounding braces
			} `json:"actions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: parse typing: %w", err))
		return
	}
	for _, a := range envelope.Data.Actions {
		if a.ActType != "typing" {
			continue
		}
		var d struct {
			UID json.RawMessage `json:"uid"`
			GID json.RawMessage `json:"gid"`
		}
		if json.Unmarshal([]byte("{"+a.Data+"}"), &d) != nil {
			continue
		}
		ev := Event{Kind: EventTyping, ActorID: rawJSONToDecimalString(d.UID)}
		switch a.Act {
		case "typing":
			ev.ThreadID = ev.ActorID
		case "gtyping":
			ev.ThreadType = ThreadTypeGroup
			ev.ThreadID = rawJSONToDecimalString(d.GID)
		default:
			continue
		}
		emit(ctx, ln.eventCh, ev)
	}
}

// decryptFrame decrypts a frame payload with the current cipher key.
func (ln *Listener) decryptFrame(data string, encType uint) ([]byte, error) {
	ln.mu.RLock()
	ck := ln.cipherKey
	ln.mu.RUnlock()
	return ln.decryptEventData(data, encType, ck)
}

// frameData extracts the inner `data` object of a decrypted frame.
func frameData(payload []byte) map[string]json.RawMessage {
	var envelope struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if json.Unmarshal(payload, &envelope) != nil {
		return nil
	}
	return envelope.Data
}

// nonEmptyList reports whether raw is a JSON array with at least one element.
func nonEmptyList(raw json.RawMessage) bool {
	var list []json.RawMessage
	return json.Unmarshal(raw, &list) == nil && len(list) > 0
}

// handleReceipts processes cmd 502 (DM) and 522 (group) frames: delivery and
// read receipts. The receipt lists are passed through as raw JSON.
func (ln *Listener) handleReceipts(ctx context.Context, cmd uint16, subCmd byte, data string, encType uint) {
	payload, err := ln.decryptFrame(data, encType)
	if err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: decrypt receipts: %w", err))
		return
	}
	d := frameData(payload)
	threadType := ThreadTypeUser
	seenKey := "seens"
	if cmd == 522 {
		threadType = ThreadTypeGroup
		seenKey = "groupSeens"
	}
	if raw := d["delivereds"]; nonEmptyList(raw) {
		emit(ctx, ln.eventCh, Event{Kind: EventDelivered, ThreadType: threadType, Data: raw, Cmd: cmd, SubCmd: subCmd})
	}
	if raw := d[seenKey]; nonEmptyList(raw) {
		emit(ctx, ln.eventCh, Event{Kind: EventSeen, ThreadType: threadType, Data: raw, Cmd: cmd, SubCmd: subCmd})
	}
}

// handleHistory processes replies to RequestOldMessages (510 / 511) and
// RequestOldReactions (610 / 611). Odd cmd numbers are group threads.
func (ln *Listener) handleHistory(ctx context.Context, kind EventKind, cmd uint16, subCmd byte, data string, encType uint) {
	payload, err := ln.decryptFrame(data, encType)
	if err != nil {
		emit(ctx, ln.errorCh, fmt.Errorf("zalo_personal: decrypt %s: %w", kind, err))
		return
	}
	d := frameData(payload)
	isGroup := cmd%2 == 1
	key := "msgs"
	if kind == EventOldReactions {
		key = "reacts"
	}
	if isGroup {
		key = "groupMsgs"
		if kind == EventOldReactions {
			key = "reactGroups"
		}
	}
	ev := Event{Kind: kind, Data: d[key], Cmd: cmd, SubCmd: subCmd}
	if isGroup {
		ev.ThreadType = ThreadTypeGroup
	}
	emit(ctx, ln.eventCh, ev)
}

// handleRawFrame surfaces a frame this package does not model.
func (ln *Listener) handleRawFrame(ctx context.Context, cmd uint16, subCmd byte, data string, encType uint) {
	payload, err := ln.decryptFrame(data, encType)
	if err != nil {
		return // unknown frames are best-effort; do not flood the error channel
	}
	emit(ctx, ln.eventCh, Event{Kind: EventRaw, Data: payload, Cmd: cmd, SubCmd: subCmd})
}

// RequestOldMessages asks Zalo for messages older than lastMsgID (empty =
// most recent). The reply arrives as an EventOldMessages event.
func (ln *Listener) RequestOldMessages(ctx context.Context, threadType ThreadType, lastMsgID string) error {
	cmd := uint16(510)
	if threadType == ThreadTypeGroup {
		cmd = 511
	}
	return ln.SendFrame(ctx, cmd, 1, historyRequest(lastMsgID))
}

// RequestOldReactions asks Zalo for reactions older than lastMsgID. The reply
// arrives as an EventOldReactions event.
func (ln *Listener) RequestOldReactions(ctx context.Context, threadType ThreadType, lastMsgID string) error {
	cmd := uint16(610)
	if threadType == ThreadTypeGroup {
		cmd = 611
	}
	return ln.SendFrame(ctx, cmd, 1, historyRequest(lastMsgID))
}

// historyRequest builds the frame body zca-js sends for both history requests.
func historyRequest(lastMsgID string) map[string]any {
	var lastID any
	if lastMsgID != "" {
		lastID = lastMsgID
	}
	return map[string]any{"first": true, "lastId": lastID, "preIds": []any{}}
}

// SendFrame writes a raw frame to the socket (zca-js listener.sendWs):
// [version=1][cmd LE uint16][subCmd][JSON payload].
func (ln *Listener) SendFrame(ctx context.Context, cmd uint16, subCmd byte, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	buf := make([]byte, 4+len(body))
	buf[0] = 1
	binary.LittleEndian.PutUint16(buf[1:3], cmd)
	buf[3] = subCmd
	copy(buf[4:], body)

	ln.mu.RLock()
	client := ln.client
	ln.mu.RUnlock()
	if client == nil {
		return fmt.Errorf("zalo_personal: listener not connected")
	}
	return client.WriteMessage(ctx, buf)
}

// --- Decryption ---

func (ln *Listener) decryptEventData(data string, encType uint, cipherKey string) ([]byte, error) {
	var result []byte
	var err error

	switch encType {
	case 0: // plaintext
		result = []byte(data)
	case 1: // base64 + gzip
		raw, e := base64.StdEncoding.DecodeString(data)
		if e != nil {
			return nil, e
		}
		result, err = decompressGzip(raw)
	case 2: // AES-GCM + gzip
		raw, e := ln.decryptAESGCMPayload(data, cipherKey)
		if e != nil {
			return nil, e
		}
		result, err = decompressGzip(raw)
	case 3: // AES-GCM raw (no gzip)
		result, err = ln.decryptAESGCMPayload(data, cipherKey)
	default:
		return nil, fmt.Errorf("unknown encryption type %d", encType)
	}

	if err != nil {
		return nil, err
	}
	if !utf8.Valid(result) {
		return nil, fmt.Errorf("decrypted payload is not valid UTF-8")
	}
	return result, nil
}

func (ln *Listener) decryptAESGCMPayload(data, cipherKey string) ([]byte, error) {
	if cipherKey == "" {
		return nil, fmt.Errorf("cipher key required for encrypted data")
	}

	unescaped, err := url.PathUnescape(data)
	if err != nil {
		return nil, err
	}
	decoded, err := base64.StdEncoding.DecodeString(unescaped)
	if err != nil {
		return nil, err
	}
	if len(decoded) < minEncDataLen {
		return nil, fmt.Errorf("encrypted data too short (%d bytes)", len(decoded))
	}

	key, err := base64.StdEncoding.DecodeString(cipherKey)
	if err != nil {
		return nil, fmt.Errorf("decode cipher key: %w", err)
	}

	iv := decoded[0:16]
	aad := decoded[16:32]
	ct := decoded[32:]

	return DecodeAESGCM(key, iv, aad, ct)
}

func decompressGzip(data []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("gzip reader: %w", err)
	}
	defer r.Close()
	return io.ReadAll(r)
}

// --- Ping loop ---

func (ln *Listener) pingLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	ln.sendPing(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ln.sendPing(ctx)
		}
	}
}

func (ln *Listener) sendPing(ctx context.Context) {
	data := map[string]any{"eventId": time.Now().UnixMilli()}
	body, _ := json.Marshal(data)

	buf := make([]byte, 4+len(body))
	buf[0] = 1                                 // version
	binary.LittleEndian.PutUint16(buf[1:3], 2) // cmd=2
	buf[3] = 1                                 // subCmd=1
	copy(buf[4:], body)

	ln.mu.RLock()
	client := ln.client
	ln.mu.RUnlock()

	if client != nil {
		if err := client.WriteMessage(ctx, buf); err == nil {
			ln.lastPingAt.Store(time.Now().UnixNano())
		}
	}
}

// --- Reconnect ---
// Two reconnect layers:
// 1. Listener-level (here): retries transient WS disconnects with endpoint rotation.
//    Controlled by server-provided retry config per close code.
// 2. Channel-level (channel.go restartWithBackoff): full re-auth when listener gives up.
//    Triggers when listener emits to closedCh after exhausting retries.
// The stopped flag prevents zombie reconnects after Stop() is called.

const stableThreshold = 60 * time.Second

func (ln *Listener) handleDisconnect(ctx context.Context, ci CloseInfo) {
	// Reset retry counters if connection was stable (>60s uptime)
	if !ln.connectedAt.IsZero() && time.Since(ln.connectedAt) > stableThreshold {
		ln.resetRetryCounters()
	}

	ln.reset()

	select {
	case ln.disconnectedCh <- ci:
	default:
	}

	// Code 3000 = duplicate — let channel-level handle it
	if ci.Code == CloseCodeDuplicate {
		ln.emitClosed(ci)
		return
	}

	delay, ok := ln.canRetry(ci.Code)
	if !ok {
		ln.emitClosed(ci)
		return
	}

	// Store timer so Stop() can cancel it to prevent zombie reconnects.
	ln.mu.Lock()
	ln.reconnTimer = time.AfterFunc(time.Duration(delay)*time.Millisecond, func() {
		ln.mu.RLock()
		stopped := ln.stopped
		ln.mu.RUnlock()
		if stopped || ctx.Err() != nil {
			return
		}
		// Rotate endpoint if applicable
		ln.tryRotateEndpoint(ci.Code)
		if err := ln.Start(ctx); err != nil {
			ln.emitClosed(ci)
		}
	})
	ln.mu.Unlock()
}

func (ln *Listener) reset() {
	ln.mu.Lock()
	defer ln.mu.Unlock()
	if ln.pingCancel != nil {
		ln.pingCancel()
		ln.pingCancel = nil
	}
	ln.client = nil
	ln.cipherKey = ""
	ln.lastPingAt.Store(0)
	ln.pingAnswered.Store(false)
	ln.connectedAt = time.Time{}

	// Drain pending upload callbacks — old connection callbacks won't arrive.
	ln.uploadCallbacks.Range(func(key, val any) bool {
		if ch, ok := val.(chan string); ok {
			select {
			case ch <- "":
			default:
			}
		}
		ln.uploadCallbacks.Delete(key)
		return true
	})
}

func (ln *Listener) resetRetryCounters() {
	ln.mu.Lock()
	defer ln.mu.Unlock()
	for _, st := range ln.retryStates {
		st.count = 0
	}
	ln.rotateCount = 0
	slog.Debug("zalo_personal retry counters reset after stable connection")
}

func (ln *Listener) canRetry(code int) (int, bool) {
	ln.mu.Lock()
	defer ln.mu.Unlock()

	st, ok := ln.retryStates[fmt.Sprint(code)]
	if !ok || st == nil || st.max == 0 || len(st.times) == 0 {
		return 0, false
	}
	if st.count >= st.max {
		return 0, false
	}

	idx := st.count
	st.count++
	delay := st.times[len(st.times)-1]
	if idx < len(st.times) {
		delay = st.times[idx]
	}
	return delay, true
}

// tryRotateEndpoint atomically checks and rotates the WS endpoint.
func (ln *Listener) tryRotateEndpoint(code int) {
	ln.mu.Lock()
	defer ln.mu.Unlock()
	if ln.sess.Settings == nil {
		return
	}
	codes := ln.sess.Settings.Features.Socket.RotateErrorCodes
	if slices.Contains(codes, code) && ln.rotateCount < len(ln.wsURLs)-1 {
		ln.rotateCount++
		ln.wsURL = buildWSURL(ln.sess, ln.wsURLs[ln.rotateCount])
	}
}

func (ln *Listener) emitClosed(ci CloseInfo) {
	select {
	case ln.closedCh <- ci:
	default:
	}
}

// anyToDecimalString converts a value (string, float64, json.Number, etc.) to a
// plain decimal string. Needed because JSON numbers unmarshalled into `any`
// become float64, and fmt.Sprint produces scientific notation for large values.
func anyToDecimalString(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case json.Number:
		return val.String()
	default:
		return fmt.Sprint(v)
	}
}

// --- Helpers ---

func buildWSURL(sess *Session, base string) string {
	return makeURL(sess, base, map[string]any{"t": time.Now().UnixMilli()}, true)
}

func buildListenerRetryStates(settings *Settings) map[string]*retryState {
	states := make(map[string]*retryState, 8)
	if settings == nil {
		return states
	}
	for reason, cfg := range settings.Features.Socket.Retries {
		maxRetries := 0
		if cfg.Max != nil {
			maxRetries = *cfg.Max
		}
		if len(cfg.Times) == 0 {
			continue
		}
		states[reason] = &retryState{count: 0, max: maxRetries, times: cfg.Times}
	}
	return states
}

// emit sends to a buffered channel; drops oldest if full.
func emit[T any](ctx context.Context, ch chan T, val T) {
	select {
	case <-ctx.Done():
		return
	case ch <- val:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- val:
		default:
		}
	}
}
