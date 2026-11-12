package protocol

import (
	"encoding/json"
	"strings"
)

// EventKind identifies a non-message listener event.
type EventKind string

const (
	EventUndo     EventKind = "undo"         // a message was recalled
	EventReaction EventKind = "reaction"     // someone reacted to a message
	EventTyping   EventKind = "typing"       // someone is typing
	EventGroup    EventKind = "group_event"  // membership / settings change in a group
	EventFriend   EventKind = "friend_event" // friend request, accept, block, ...

	EventSeen         EventKind = "seen_messages"      // read receipts (cmd 502 / 522); Data = raw list
	EventDelivered    EventKind = "delivered_messages" // delivery receipts (cmd 502 / 522); Data = raw list
	EventOldMessages  EventKind = "old_messages"       // reply to RequestOldMessages (cmd 510 / 511); Data = raw message list
	EventOldReactions EventKind = "old_reactions"      // reply to RequestOldReactions (cmd 610 / 611); Data = raw reaction list

	// EventRaw carries every other decrypted frame (OA messages, call
	// signalling, sync, zcloud, ...) so callers can handle commands this
	// package does not model. Cmd / SubCmd identify the frame; Data is the
	// decrypted payload.
	EventRaw EventKind = "raw"
)

// Event is a listener event other than a new chat message. Fields that do not
// apply to a kind are left empty.
type Event struct {
	Kind       EventKind
	ThreadType ThreadType
	ThreadID   string // user UID (DM) or group ID
	ActorID    string // who triggered it, when known
	IsSelf     bool   // triggered by this account

	// Undo / Reaction: the message the event refers to.
	MsgID    string
	CliMsgID string

	// Reaction icon, e.g. "/-heart"; empty when a reaction was removed.
	Icon string

	// Group / friend events: Zalo's raw `act` (join, leave, remove_member,
	// update_setting, req_v2, add, remove, ...) and the raw event payload.
	Act  string
	Data json.RawMessage

	// Frame identity, set for EventRaw (and the receipt / history events).
	Cmd    uint16
	SubCmd uint8
}

// undoContent is the content object of a recalled-message frame.
type undoContent struct {
	GlobalMsgID json.RawMessage `json:"globalMsgId"`
	CliMsgID    json.RawMessage `json:"cliMsgId"`
	DeleteMsg   json.RawMessage `json:"deleteMsg"`
}

// parseUndo reports whether a raw message is a recall notice ("deleteMsg" in
// its content object) and, if so, returns the IDs of the recalled message.
func parseUndo(content Content) (msgID, cliMsgID string, ok bool) {
	if len(content.Raw) == 0 {
		return "", "", false
	}
	var uc undoContent
	if json.Unmarshal(content.Raw, &uc) != nil || len(uc.DeleteMsg) == 0 {
		return "", "", false
	}
	return rawJSONToDecimalString(uc.GlobalMsgID), rawJSONToDecimalString(uc.CliMsgID), true
}

// reactionFrame is one entry of a cmd-612 frame.
type reactionFrame struct {
	UIDFrom string          `json:"uidFrom"`
	IDTo    string          `json:"idTo"`
	Content json.RawMessage `json:"content"` // JSON string holding a JSON object
}

type reactionContent struct {
	RIcon string `json:"rIcon"`
	RMsg  []struct {
		GMsgID json.RawMessage `json:"gMsgID"`
		CMsgID json.RawMessage `json:"cMsgID"`
	} `json:"rMsg"`
}

// toReactionEvent converts a reaction frame entry into an Event.
func (r reactionFrame) toEvent(selfUID string, isGroup bool) (Event, bool) {
	raw := r.Content
	var encoded string
	if json.Unmarshal(raw, &encoded) == nil {
		raw = json.RawMessage(encoded)
	}
	var rc reactionContent
	if json.Unmarshal(raw, &rc) != nil {
		return Event{}, false
	}
	ev := Event{Kind: EventReaction, Icon: rc.RIcon, ActorID: r.UIDFrom}
	ev.IsSelf = r.UIDFrom == DefaultUIDSelf
	if ev.IsSelf {
		ev.ActorID = selfUID
	}
	switch {
	case isGroup:
		ev.ThreadType = ThreadTypeGroup
		ev.ThreadID = r.IDTo
	case ev.IsSelf:
		ev.ThreadID = r.IDTo
	default:
		ev.ThreadID = r.UIDFrom
	}
	if len(rc.RMsg) > 0 {
		ev.MsgID = rawJSONToDecimalString(rc.RMsg[0].GMsgID)
		ev.CliMsgID = rawJSONToDecimalString(rc.RMsg[0].CMsgID)
	}
	return ev, true
}

// groupEventIsSelf mirrors zca-js initializeGroupEvent's default branch:
// the event concerns this account when it is listed in updateMembers or is
// the source of the action.
func groupEventIsSelf(selfUID string, data json.RawMessage) (threadID string, isSelf bool, actor string) {
	var d struct {
		GroupID       json.RawMessage   `json:"groupId"`
		GroupIDSnake  json.RawMessage   `json:"group_id"`
		SourceID      json.RawMessage   `json:"sourceId"`
		ActorID       json.RawMessage   `json:"actorId"`
		CreatorID     json.RawMessage   `json:"creatorId"`
		UpdateMembers []json.RawMessage `json:"updateMembers"`
	}
	if json.Unmarshal(data, &d) != nil {
		return "", false, ""
	}
	threadID = rawJSONToDecimalString(d.GroupIDSnake)
	if threadID == "" {
		threadID = rawJSONToDecimalString(d.GroupID)
	}
	actor = rawJSONToDecimalString(d.SourceID)
	if actor == "" {
		actor = rawJSONToDecimalString(d.ActorID)
	}
	if actor != "" && actor == selfUID {
		isSelf = true
	}
	for _, raw := range d.UpdateMembers {
		// Entries are either {"id": "..."} objects or bare IDs.
		var obj struct {
			ID json.RawMessage `json:"id"`
		}
		id := ""
		if json.Unmarshal(raw, &obj) == nil && len(obj.ID) > 0 {
			id = rawJSONToDecimalString(obj.ID)
		} else {
			id = rawJSONToDecimalString(raw)
		}
		if id != "" && id == selfUID {
			isSelf = true
		}
	}
	return threadID, isSelf, actor
}

// unwrapJSONString returns the object inside a JSON string, or raw unchanged
// when it is already an object. Zalo sends control `data` in both shapes.
func unwrapJSONString(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return raw
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return raw
	}
	if json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	return raw
}
