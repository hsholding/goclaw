package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
	"unicode/utf16"
)

// Reaction icons (zca-js Reactions enum). ReactionNone removes a reaction.
const (
	ReactionHeart  = "/-heart"
	ReactionLike   = "/-strong"
	ReactionHaha   = ":>"
	ReactionWow    = ":o"
	ReactionCry    = ":-(("
	ReactionAngry  = ":-h"
	ReactionOK     = "/-ok"
	ReactionThanks = "/-thanks"
	ReactionNone   = ""
)

// reactionTypes maps an icon to Zalo's numeric rType — the complete table of
// zca-js addReaction (54 icons). Icons not listed are sent with rType -1,
// which is also how a reaction is removed.
var reactionTypes = map[string]int{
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

// Unicode-emoji reactions used by Ant CRM on top of the zca-js enum. Zalo
// accepts any emoji character as rIcon: the recipient's client renders rIcon
// directly, and rType is only an ID the sender's client uses for its built-in
// artwork. They are sent with a stable rType derived from the emoji (see
// CustomReactionType), never with -1.
const (
	ReactionPinkHeart = "💗"
	ReactionEyes      = "👀"
	ReactionCoconut   = "🥥"
	ReactionLobster   = "🦞"
)

// customReactions lists the Unicode-emoji reactions offered in settings.
var customReactions = map[string]struct{}{
	ReactionPinkHeart: {},
	ReactionEyes:      {},
	ReactionCoconut:   {},
	ReactionLobster:   {},
}

// IsKnownReaction reports whether icon is a supported reaction: one of the 54
// zca-js icons or one of the Unicode-emoji reactions above.
func IsKnownReaction(icon string) bool {
	if _, ok := reactionTypes[icon]; ok {
		return true
	}
	_, ok := customReactions[icon]
	return ok
}

// CustomReactionType returns the rType for an emoji that is not in the zca-js
// table. It is the same hash Ant CRM uses in production (DJB2 over UTF-16
// code units with 32-bit wrap-around): the same emoji always yields the same
// rType — Zalo groups reaction counts by rType — and the result is always
// above 133, clear of Zalo's built-in reaction IDs (0…133).
//
// An unknown icon must never be sent with rType -1: a negative rType is the
// signal that REMOVES a reaction.
func CustomReactionType(emoji string) int {
	var hash int32
	for _, unit := range utf16.Encode([]rune(emoji)) {
		hash = (hash << 5) - hash + int32(unit)
	}
	t := int64(hash)
	if t < 0 {
		t = -t
	}
	if t > 133 {
		return int(t)
	}
	return int(t) + 1000
}

// ReactionType resolves the rType to send for icon: the zca-js table value,
// -1 for ReactionNone (remove), or the custom hash for any other emoji.
func ReactionType(icon string) int {
	if t, ok := reactionTypes[icon]; ok {
		return t
	}
	if icon == ReactionNone {
		return -1
	}
	return CustomReactionType(icon)
}

// AddReaction reacts to a message. Pass ReactionNone to clear the reaction.
// msgID / cliMsgID identify the target message as received from the listener.
func AddReaction(ctx context.Context, sess *Session, threadID string, threadType ThreadType, msgID, cliMsgID, icon string) error {
	if !isNumericID(msgID) || !isNumericID(cliMsgID) {
		return fmt.Errorf("zalo_personal: reaction needs numeric msgId and cliMsgId")
	}
	rType := ReactionType(icon)
	message, err := json.Marshal(map[string]any{
		"rMsg": []map[string]any{{
			"gMsgID":  json.Number(msgID),
			"cMsgID":  json.Number(cliMsgID),
			"msgType": 1,
		}},
		"rIcon":  icon,
		"rType":  rType,
		"source": 6,
	})
	if err != nil {
		return fmt.Errorf("zalo_personal: build reaction: %w", err)
	}
	payload := map[string]any{
		"react_list": []map[string]any{{
			"message":  string(message),
			"clientId": time.Now().UnixMilli(),
		}},
	}
	path := "/api/message/reaction"
	if threadType == ThreadTypeGroup {
		path = "/api/group/reaction"
		payload["grid"] = threadID
		payload["imei"] = sess.IMEI
	} else {
		payload["toid"] = threadID
	}
	_, err = callAPI(ctx, sess, apiCall{
		Op: "reaction", Service: "reaction", Path: path, Method: http.MethodPost, Payload: payload,
	})
	return err
}

// UndoMessage recalls a message this account sent (zca-js undo).
func UndoMessage(ctx context.Context, sess *Session, threadID string, threadType ThreadType, msgID, cliMsgID string) error {
	payload := map[string]any{
		"msgId":        msgID,
		"clientId":     time.Now().UnixMilli(),
		"cliMsgIdUndo": cliMsgID,
	}
	service, path := "chat", "/api/message/undo"
	if threadType == ThreadTypeGroup {
		service, path = "group", "/api/group/undomsg"
		payload["grid"] = threadID
		payload["visibility"] = 0
		payload["imei"] = sess.IMEI
	} else {
		payload["toid"] = threadID
	}
	_, err := callAPI(ctx, sess, apiCall{
		Op: "undo", Service: service, Path: path, Method: http.MethodPost, Payload: payload,
	})
	return err
}

// maxMessagesPerReceipt mirrors zca-js MAX_MESSAGES_PER_SEND.
const maxMessagesPerReceipt = 50

// receiptInfo builds one entry of msgInfos.data for seen/delivered receipts.
// zca-js sends 0 for st/at/cmd/ts whenever the field is present, which it
// always is for messages received from the listener.
func receiptInfo(sess *Session, m TMessage) map[string]any {
	di := m.IDTo
	if di == sess.UID {
		di = DefaultUIDSelf
	}
	return map[string]any{
		"cmi": m.CliMsgID,
		"gmi": m.MsgID,
		"si":  m.UIDFrom,
		"di":  di,
		"mt":  m.MsgType,
		"st":  0,
		"at":  0,
		"cmd": 0,
		"ts":  0,
	}
}

// SendSeenEvent marks received messages as seen (zca-js sendSeenEvent).
// All messages must belong to the same thread; at most 50 per call.
func SendSeenEvent(ctx context.Context, sess *Session, threadType ThreadType, msgs []TMessage) error {
	if len(msgs) == 0 || len(msgs) > maxMessagesPerReceipt {
		return fmt.Errorf("zalo_personal: seen event needs 1-%d messages", maxMessagesPerReceipt)
	}
	isGroup := threadType == ThreadTypeGroup
	threadID := msgs[0].UIDFrom
	if isGroup {
		threadID = msgs[0].IDTo
	}
	data := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		cur := m.UIDFrom
		if isGroup {
			cur = m.IDTo
		}
		if cur != threadID {
			return fmt.Errorf("zalo_personal: seen event messages must share one thread")
		}
		data = append(data, receiptInfo(sess, m))
	}
	infos := map[string]any{"data": data}
	payload := map[string]any{}
	service, path := "chat", "/api/message/seenv2"
	if isGroup {
		service, path = "group", "/api/group/seenv2"
		infos["grid"] = threadID
		payload["imei"] = sess.IMEI
	} else {
		infos["senderId"] = threadID
	}
	blob, err := json.Marshal(infos)
	if err != nil {
		return err
	}
	payload["msgInfos"] = string(blob)
	_, err = callAPI(ctx, sess, apiCall{
		Op: "seen event", Service: service, Path: path, Method: http.MethodPost,
		Payload: payload, Query: map[string]any{"nretry": 0},
	})
	return err
}

// SendDeliveredEvent acknowledges receipt of messages (zca-js sendDeliveredEvent).
func SendDeliveredEvent(ctx context.Context, sess *Session, threadType ThreadType, msgs []TMessage, seen bool) error {
	if len(msgs) == 0 || len(msgs) > maxMessagesPerReceipt {
		return fmt.Errorf("zalo_personal: delivered event needs 1-%d messages", maxMessagesPerReceipt)
	}
	isGroup := threadType == ThreadTypeGroup
	data := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		if isGroup && m.IDTo != msgs[0].IDTo {
			return fmt.Errorf("zalo_personal: delivered event messages must share one group")
		}
		data = append(data, receiptInfo(sess, m))
	}
	seenFlag := 0
	if seen {
		seenFlag = 1
	}
	infos := map[string]any{"seen": seenFlag, "data": data}
	payload := map[string]any{}
	service, path := "chat", "/api/message/deliveredv2"
	if isGroup {
		service, path = "group", "/api/group/deliveredv2"
		infos["grid"] = msgs[0].IDTo
		payload["imei"] = sess.IMEI
	}
	blob, err := json.Marshal(infos)
	if err != nil {
		return err
	}
	payload["msgInfos"] = string(blob)
	_, err = callAPI(ctx, sess, apiCall{
		Op: "delivered event", Service: service, Path: path, Method: http.MethodPost, Payload: payload,
	})
	return err
}

// isNumericID guards IDs that are written as JSON numbers.
func isNumericID(s string) bool {
	if s == "" {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}
