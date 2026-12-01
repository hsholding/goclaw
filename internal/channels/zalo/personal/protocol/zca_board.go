package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Board domain of zca-js (softty 2.3.12, dist/apis/board): notes, polls,
// reminders, pinned topics (group board and one-to-one friend board) and the
// personal To-Do list.
//
// Conventions of this file:
//   - a JS call `fn(options, threadId, type)` becomes one flat params struct:
//     the fields of `options` sit next to the positional arguments, each under
//     its JS name. Open-ended JS objects (`[key: string]: unknown`) stay a
//     map under the JS argument name (`options`, `objectData`).
//   - the fork (zca-js 3.0.1) has the same wire format for every API it
//     shares with softty in this domain (only transpiler differences), so
//     there is nothing to choose between.

func init() {
	register("ackDingTodo", "board", (*API).AckDingTodo)
	register("addPollOptions", "board", (*API).AddPollOptions)
	register("createNote", "board", (*API).CreateNote)
	register("createOneOneBoardTopic", "board", (*API).CreateOneOneBoardTopic)
	register("createPoll", "board", (*API).CreatePoll)
	register("createReminder", "board", (*API).CreateReminder)
	register("createTodo", "board", (*API).CreateTodo)
	register("deleteTodo", "board", (*API).DeleteTodo)
	register("dingTodo", "board", (*API).DingTodo)
	register("editNote", "board", (*API).EditNote)
	register("editReminder", "board", (*API).EditReminder)
	register("getListBoard", "board", (*API).GetListBoard)
	register("getListOneOneBoard", "board", (*API).GetListOneOneBoard)
	register("getListPinTopics", "board", (*API).GetListPinTopics)
	register("getListReminder", "board", (*API).GetListReminder)
	register("getPollDetail", "board", (*API).GetPollDetail)
	register("getReminder", "board", (*API).GetReminder)
	register("getReminderResponses", "board", (*API).GetReminderResponses)
	register("getTodoDetail", "board", (*API).GetTodoDetail)
	register("getTodoList", "board", (*API).GetTodoList)
	register("lockPoll", "board", (*API).LockPoll)
	register("multiUnpinBoardTopics", "board", (*API).MultiUnpinBoardTopics)
	register("pinBoardTopic", "board", (*API).PinBoardTopic)
	register("pinFriendMessage", "board", (*API).PinFriendMessage)
	register("removeBoardTopic", "board", (*API).RemoveBoardTopic)
	register("removeOneOneBoardTopic", "board", (*API).RemoveOneOneBoardTopic)
	register("removeReminder", "board", (*API).RemoveReminder)
	register("reorderFriendBoard", "board", (*API).ReorderFriendBoard)
	register("reorderPinTopics", "board", (*API).ReorderPinTopics)
	register("respondReminder", "board", (*API).RespondReminder)
	register("sharePoll", "board", (*API).SharePoll)
	register("unpinBoardTopic", "board", (*API).UnpinBoardTopic)
	register("unpinFriendMessages", "board", (*API).UnpinFriendMessages)
	register("updateOneOneBoardTopic", "board", (*API).UpdateOneOneBoardTopic)
	register("updateTodo", "board", (*API).UpdateTodo)
	register("updateTodoStatus", "board", (*API).UpdateTodoStatus)
	register("verifyTodo", "board", (*API).VerifyTodo)
	register("votePoll", "board", (*API).VotePoll)
}

// --- helpers (all prefixed "board" to stay clear of other domain files) ---

// BoardID is an ID held as a string that also decodes from a JSON number, for
// the IDs zca-js types as `number` (poll and poll-option IDs).
type BoardID string

// UnmarshalJSON accepts "123", 123 or null.
func (b *BoardID) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*b = ""
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*b = BoardID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("id must be a string or a number")
	}
	*b = BoardID(n.String())
	return nil
}

// BoardIDList is a list of IDs that decodes from either one ID or an array,
// the Go counterpart of JS arguments typed `T | T[]`.
type BoardIDList []BoardID

// UnmarshalJSON accepts a single ID, an array of IDs or null.
func (l *BoardIDList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*l = nil
		return nil
	}
	if data[0] == '[' {
		var ids []BoardID
		if err := json.Unmarshal(data, &ids); err != nil {
			return err
		}
		if ids == nil {
			ids = []BoardID{}
		}
		*l = ids
		return nil
	}
	var id BoardID
	if err := json.Unmarshal(data, &id); err != nil {
		return err
	}
	*l = BoardIDList{id}
	return nil
}

// boardNum renders an ID the way JS sends a `number`: a JSON number when the
// ID is an integer literal, the string itself otherwise, nil when empty.
func boardNum(id BoardID) any {
	s := string(id)
	if s == "" {
		return nil
	}
	digits := strings.TrimPrefix(s, "-")
	if digits == "" {
		return s
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return s
		}
	}
	return json.Number(s)
}

// boardNums renders a list of numeric IDs; never nil, so it encodes as [].
func boardNums(ids BoardIDList) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, boardNum(id))
	}
	return out
}

// boardStrings renders a list of string IDs; never nil, so it encodes as [].
func boardStrings(ids BoardIDList) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(id))
	}
	return out
}

// boardList maps a nil slice to nil so an absent JS array is omitted from
// the payload instead of being sent as null.
func boardList(v []any) any {
	if v == nil {
		return nil
	}
	return v
}

// boardGrid ports `groupId.replace(/^g/, "")`.
func boardGrid(groupID string) string { return strings.TrimPrefix(groupID, "g") }

func boardInt(v *int64, def int64) int64 {
	if v != nil {
		return *v
	}
	return def
}

func boardStr(v *string, def string) string {
	if v != nil {
		return *v
	}
	return def
}

// boardOpt maps a nil pointer to nil (JS undefined, key omitted).
func boardOpt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func boardBit(b bool, yes, no int) int {
	if b {
		return yes
	}
	return no
}

func (a *API) boardLang() string {
	if a != nil && a.sess != nil && a.sess.Language != "" {
		return a.sess.Language
	}
	return "vi"
}

// boardInlineJSON returns the JSON document held in raw when raw is a JSON
// string whose content is itself an object or array; ok is false otherwise.
func boardInlineJSON(raw json.RawMessage) (json.RawMessage, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return nil, false
	}
	var s string
	if err := json.Unmarshal(t, &s); err != nil {
		return nil, false
	}
	inner := strings.TrimSpace(s)
	if inner == "" || (inner[0] != '{' && inner[0] != '[') || !json.Valid([]byte(inner)) {
		return nil, false
	}
	return json.RawMessage(inner), true
}

// boardParseParamsField ports the zca-js callback of createNote / editNote:
// when the response object has a string `params`, replace it by the parsed
// JSON. Anything unexpected is returned untouched.
func boardParseParamsField(raw Raw) Raw {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return raw
	}
	parsed, ok := boardInlineJSON(obj["params"])
	if !ok {
		return raw
	}
	obj["params"] = parsed
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

// boardPollType is zca-js BoardType.Poll.
const boardPollType = 3

// boardParseListItems ports the zca-js callback of getListBoard: for every
// item that is not a poll, a string `data.params` becomes parsed JSON.
func boardParseListItems(raw Raw) Raw {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return raw
	}
	var items []json.RawMessage
	if err := json.Unmarshal(obj["items"], &items); err != nil || len(items) == 0 {
		return raw
	}
	changed := false
	for i, it := range items {
		var item map[string]json.RawMessage
		if err := json.Unmarshal(it, &item); err != nil || item == nil {
			continue
		}
		var bt json.Number
		if json.Unmarshal(item["boardType"], &bt) == nil && bt.String() == fmt.Sprint(boardPollType) {
			continue
		}
		data := boardParseParamsField(item["data"])
		if bytes.Equal(data, item["data"]) {
			continue
		}
		item["data"] = data
		b, err := json.Marshal(item)
		if err != nil {
			continue
		}
		items[i] = b
		changed = true
	}
	if !changed {
		return raw
	}
	b, err := json.Marshal(items)
	if err != nil {
		return raw
	}
	obj["items"] = b
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

// boardFallback ports the zca-js `catch` blocks that turn a specific
// ZaloApiError message into an empty result.
func boardFallback(raw Raw, err error, fallback string, messages ...string) (Raw, error) {
	if err == nil {
		return raw, nil
	}
	var ae *APIError
	if errors.As(err, &ae) {
		for _, m := range messages {
			if ae.Message == m {
				return Raw(fallback), nil
			}
		}
	}
	return raw, err
}

// --- notes ---

// CreateNoteParams are the arguments of createNote(options, groupId).
type CreateNoteParams struct {
	Title   string `json:"title"`
	PinAct  bool   `json:"pinAct"`
	GroupID string `json:"groupId"`
}

// CreateNote ports zca-js board.createNote.
// POST {group_board}/api/board/topic/createv2
// Like zca-js, a string `params` in the response is returned parsed.
func (a *API) CreateNote(ctx context.Context, p CreateNoteParams) (Raw, error) {
	raw, err := a.post(ctx, "createNote", "group_board", "/api/board/topic/createv2", map[string]any{
		"grid":      p.GroupID,
		"type":      0,
		"color":     -16777216,
		"emoji":     "",
		"startTime": -1,
		"duration":  -1,
		"params":    jsonString(map[string]any{"title": p.Title}),
		"repeat":    0,
		"src":       1,
		"imei":      a.sess.IMEI,
		"pinAct":    boardBit(p.PinAct, 1, 0),
	})
	if err != nil {
		return raw, err
	}
	return boardParseParamsField(raw), nil
}

// EditNoteParams are the arguments of editNote(options, groupId).
type EditNoteParams struct {
	Title   string `json:"title"`
	TopicID string `json:"topicId"`
	PinAct  bool   `json:"pinAct"`
	GroupID string `json:"groupId"`
}

// EditNote ports zca-js board.editNote.
// POST {group_board}/api/board/topic/updatev2
// pinAct is 1 (pin) or 2 (unpin). Like zca-js, a string `params` in the
// response is returned parsed.
func (a *API) EditNote(ctx context.Context, p EditNoteParams) (Raw, error) {
	var topicID any
	if p.TopicID != "" {
		topicID = p.TopicID
	}
	raw, err := a.post(ctx, "editNote", "group_board", "/api/board/topic/updatev2", map[string]any{
		"grid":      p.GroupID,
		"type":      0,
		"color":     -16777216,
		"emoji":     "",
		"startTime": -1,
		"duration":  -1,
		"params":    jsonString(map[string]any{"title": p.Title}),
		"topicId":   topicID,
		"repeat":    0,
		"imei":      a.sess.IMEI,
		"pinAct":    boardBit(p.PinAct, 1, 2),
	})
	if err != nil {
		return raw, err
	}
	return boardParseParamsField(raw), nil
}

// GetListBoardParams are the arguments of getListBoard(options, groupId).
type GetListBoardParams struct {
	Page    *int64 `json:"page"`  // default 1
	Count   *int64 `json:"count"` // default 20
	GroupID string `json:"groupId"`
}

// GetListBoard ports zca-js board.getListBoard.
// GET {group_board}/api/board/list
// Like zca-js, a string `data.params` of every non-poll item is returned parsed.
func (a *API) GetListBoard(ctx context.Context, p GetListBoardParams) (Raw, error) {
	raw, err := a.get(ctx, "getListBoard", "group_board", "/api/board/list", map[string]any{
		"group_id":   p.GroupID,
		"board_type": 0,
		"page":       boardInt(p.Page, 1),
		"count":      boardInt(p.Count, 20),
		"last_id":    0,
		"last_type":  0,
		"imei":       a.sess.IMEI,
	})
	if err != nil {
		return raw, err
	}
	return boardParseListItems(raw), nil
}

// --- polls ---

// AddPollOptionsOption is one new option of addPollOptions.
type AddPollOptionsOption struct {
	Voted   bool   `json:"voted"`
	Content string `json:"content"`
}

// AddPollOptionsParams is the payload argument of addPollOptions(payload).
type AddPollOptionsParams struct {
	PollID         BoardID                `json:"pollId"`
	Options        []AddPollOptionsOption `json:"options"`
	VotedOptionIDs BoardIDList            `json:"votedOptionIds"`
}

// AddPollOptions ports zca-js board.addPollOptions.
// GET {group}/api/poll/option/add
func (a *API) AddPollOptions(ctx context.Context, p AddPollOptionsParams) (Raw, error) {
	payload := map[string]any{
		"poll_id":     boardNum(p.PollID),
		"new_options": jsonString(p.Options),
	}
	if p.Options == nil {
		payload["new_options"] = nil // JSON.stringify(undefined) is undefined
	}
	if p.VotedOptionIDs != nil {
		payload["voted_option_ids"] = boardNums(p.VotedOptionIDs)
	}
	return a.get(ctx, "addPollOptions", "group", "/api/poll/option/add", payload)
}

// CreatePollParams are the arguments of createPoll(options, groupId).
type CreatePollParams struct {
	Question          string   `json:"question"`
	Options           []string `json:"options"`
	ExpiredTime       int64    `json:"expiredTime"` // ms, 0 = never
	AllowMultiChoices bool     `json:"allowMultiChoices"`
	AllowAddNewOption bool     `json:"allowAddNewOption"`
	HideVotePreview   bool     `json:"hideVotePreview"`
	IsAnonymous       bool     `json:"isAnonymous"`
	GroupID           string   `json:"groupId"`
}

// CreatePoll ports zca-js board.createPoll.
// POST {group}/api/poll/create
func (a *API) CreatePoll(ctx context.Context, p CreatePollParams) (Raw, error) {
	var options any
	if p.Options != nil {
		options = p.Options
	}
	return a.post(ctx, "createPoll", "group", "/api/poll/create", map[string]any{
		"group_id":             p.GroupID,
		"question":             p.Question,
		"options":              options,
		"expired_time":         p.ExpiredTime,
		"pinAct":               false,
		"allow_multi_choices":  p.AllowMultiChoices,
		"allow_add_new_option": p.AllowAddNewOption,
		"is_hide_vote_preview": p.HideVotePreview,
		"is_anonymous":         p.IsAnonymous,
		"poll_type":            0,
		"src":                  1,
		"imei":                 a.sess.IMEI,
	})
}

// GetPollDetailParams is the argument of getPollDetail(pollId).
type GetPollDetailParams struct {
	PollID BoardID `json:"pollId"`
}

// GetPollDetail ports zca-js board.getPollDetail.
// POST {group}/api/poll/detail
func (a *API) GetPollDetail(ctx context.Context, p GetPollDetailParams) (Raw, error) {
	if p.PollID == "" || p.PollID == "0" {
		return nil, fmt.Errorf("zalo_personal: getPollDetail: missing poll id")
	}
	return a.post(ctx, "getPollDetail", "group", "/api/poll/detail", map[string]any{
		"poll_id": boardNum(p.PollID),
		"imei":    a.sess.IMEI,
	})
}

// LockPollParams is the argument of lockPoll(pollId).
type LockPollParams struct {
	PollID BoardID `json:"pollId"`
}

// LockPoll ports zca-js board.lockPoll.
// POST {group}/api/poll/end
func (a *API) LockPoll(ctx context.Context, p LockPollParams) (Raw, error) {
	return a.post(ctx, "lockPoll", "group", "/api/poll/end", map[string]any{
		"poll_id": boardNum(p.PollID),
		"imei":    a.sess.IMEI,
	})
}

// SharePollParams is the argument of sharePoll(pollId).
type SharePollParams struct {
	PollID BoardID `json:"pollId"`
}

// SharePoll ports zca-js board.sharePoll.
// POST {group}/api/poll/share
func (a *API) SharePoll(ctx context.Context, p SharePollParams) (Raw, error) {
	return a.post(ctx, "sharePoll", "group", "/api/poll/share", map[string]any{
		"poll_id": boardNum(p.PollID),
		"imei":    a.sess.IMEI,
	})
}

// VotePollParams are the arguments of votePoll(pollId, optionId). OptionID is
// one option ID or a list of them; an empty list removes the vote.
type VotePollParams struct {
	PollID   BoardID     `json:"pollId"`
	OptionID BoardIDList `json:"optionId"`
}

// VotePoll ports zca-js board.votePoll.
// GET {group}/api/poll/vote
// An absent optionId is sent as an empty list (unvote); zca-js would send
// [null] in that case.
func (a *API) VotePoll(ctx context.Context, p VotePollParams) (Raw, error) {
	return a.get(ctx, "votePoll", "group", "/api/poll/vote", map[string]any{
		"poll_id":    boardNum(p.PollID),
		"option_ids": boardNums(p.OptionID),
		"imei":       a.sess.IMEI,
	})
}

// --- reminders ---

// CreateReminderParams are the arguments of createReminder(options, threadId, type).
type CreateReminderParams struct {
	Title     string     `json:"title"`
	Emoji     *string    `json:"emoji"`     // default "⏰"
	StartTime *int64     `json:"startTime"` // ms, default now
	Repeat    *int64     `json:"repeat"`    // 0 none (default), 1 daily, 2 weekly, 3 monthly
	ThreadID  string     `json:"threadId"`
	Type      ThreadType `json:"type"` // default user
}

// CreateReminder ports zca-js board.createReminder.
// POST {group_board}/api/board/oneone/create (user) | {group_board}/api/board/topic/createv2 (group)
func (a *API) CreateReminder(ctx context.Context, p CreateReminderParams) (Raw, error) {
	emoji := boardStr(p.Emoji, "⏰")
	start := boardInt(p.StartTime, time.Now().UnixMilli())
	repeat := boardInt(p.Repeat, 0)
	if isGroupThread(p.Type) {
		return a.post(ctx, "createReminder", "group_board", "/api/board/topic/createv2", map[string]any{
			"grid":      p.ThreadID,
			"type":      0,
			"color":     -16245706,
			"emoji":     emoji,
			"startTime": start,
			"duration":  -1,
			"params":    jsonString(map[string]any{"title": p.Title}),
			"repeat":    repeat,
			"src":       1,
			"imei":      a.sess.IMEI,
			"pinAct":    0,
		})
	}
	return a.post(ctx, "createReminder", "group_board", "/api/board/oneone/create", map[string]any{
		"objectData": jsonString(map[string]any{
			"toUid":      p.ThreadID,
			"type":       0,
			"color":      -16245706,
			"emoji":      emoji,
			"startTime":  start,
			"duration":   -1,
			"params":     map[string]any{"title": p.Title},
			"needPin":    false,
			"repeat":     repeat,
			"creatorUid": a.sess.UID,
			"src":        1,
		}),
		"imei": a.sess.IMEI,
	})
}

// EditReminderParams are the arguments of editReminder(options, threadId, type).
type EditReminderParams struct {
	Title     string     `json:"title"`
	TopicID   string     `json:"topicId"`
	Emoji     *string    `json:"emoji"`     // default ""
	StartTime *int64     `json:"startTime"` // ms, default now
	Repeat    *int64     `json:"repeat"`    // default 0
	ThreadID  string     `json:"threadId"`
	Type      ThreadType `json:"type"` // default user
}

// EditReminder ports zca-js board.editReminder.
// POST {group_board}/api/board/oneone/update (user) | {group_board}/api/board/topic/updatev2 (group)
func (a *API) EditReminder(ctx context.Context, p EditReminderParams) (Raw, error) {
	emoji := boardStr(p.Emoji, "")
	start := boardInt(p.StartTime, time.Now().UnixMilli())
	repeat := boardInt(p.Repeat, 0)
	var topicID any
	if p.TopicID != "" {
		topicID = p.TopicID
	}
	if isGroupThread(p.Type) {
		return a.post(ctx, "editReminder", "group_board", "/api/board/topic/updatev2", map[string]any{
			"grid":      p.ThreadID,
			"type":      0,
			"color":     -16777216,
			"emoji":     emoji,
			"startTime": start,
			"duration":  -1,
			"params":    jsonString(map[string]any{"title": p.Title}),
			"topicId":   topicID,
			"repeat":    repeat,
			"imei":      a.sess.IMEI,
			"pinAct":    2,
		})
	}
	// The one-to-one branch carries no imei in zca-js.
	return a.post(ctx, "editReminder", "group_board", "/api/board/oneone/update", map[string]any{
		"objectData": jsonString(compact(map[string]any{
			"toUid":      p.ThreadID,
			"type":       0,
			"color":      -16777216,
			"emoji":      emoji,
			"startTime":  start,
			"duration":   -1,
			"params":     map[string]any{"title": p.Title},
			"needPin":    false,
			"reminderId": topicID,
			"repeat":     repeat,
		})),
	})
}

// GetListReminderParams are the arguments of getListReminder(options, threadId, type).
type GetListReminderParams struct {
	Page     *int64     `json:"page"`  // default 1
	Count    *int64     `json:"count"` // default 20
	ThreadID string     `json:"threadId"`
	Type     ThreadType `json:"type"` // default user
}

// GetListReminder ports zca-js board.getListReminder.
// GET {group_board}/api/board/oneone/list (user) | {group_board}/api/board/listReminder (group)
// Zalo answers with a JSON document inside a string; like zca-js
// (JSON.parse(result.data)) the parsed document is returned.
func (a *API) GetListReminder(ctx context.Context, p GetListReminderParams) (Raw, error) {
	object := map[string]any{
		"board_type": 1,
		"page":       boardInt(p.Page, 1),
		"count":      boardInt(p.Count, 20),
		"last_id":    0,
		"last_type":  0,
	}
	path := "/api/board/oneone/list"
	payload := map[string]any{}
	if isGroupThread(p.Type) {
		path = "/api/board/listReminder"
		object["group_id"] = p.ThreadID
		payload["imei"] = a.sess.IMEI
	} else {
		object["uid"] = p.ThreadID
	}
	payload["objectData"] = jsonString(object)
	raw, err := a.get(ctx, "getListReminder", "group_board", path, payload)
	if err != nil {
		return raw, err
	}
	if parsed, ok := boardInlineJSON(raw); ok {
		return parsed, nil
	}
	return raw, nil
}

// GetReminderParams is the argument of getReminder(reminderId).
type GetReminderParams struct {
	ReminderID string `json:"reminderId"`
}

// GetReminder ports zca-js board.getReminder.
// GET {group_board}/api/board/topic/getReminder
func (a *API) GetReminder(ctx context.Context, p GetReminderParams) (Raw, error) {
	return a.get(ctx, "getReminder", "group_board", "/api/board/topic/getReminder", map[string]any{
		"eventId": p.ReminderID,
		"imei":    a.sess.IMEI,
	})
}

// GetReminderResponsesParams is the argument of getReminderResponses(reminderId).
type GetReminderResponsesParams struct {
	ReminderID string `json:"reminderId"`
}

// GetReminderResponses ports zca-js board.getReminderResponses.
// GET {group_board}/api/board/topic/listResponseEvent
func (a *API) GetReminderResponses(ctx context.Context, p GetReminderResponsesParams) (Raw, error) {
	return a.get(ctx, "getReminderResponses", "group_board", "/api/board/topic/listResponseEvent", map[string]any{
		"eventId": p.ReminderID,
	})
}

// RemoveReminderParams are the arguments of removeReminder(reminderId, threadId, type).
type RemoveReminderParams struct {
	ReminderID string     `json:"reminderId"`
	ThreadID   string     `json:"threadId"`
	Type       ThreadType `json:"type"` // default user
}

// RemoveReminder ports zca-js board.removeReminder.
// POST {group_board}/api/board/oneone/remove (user) | {group_board}/api/board/topic/remove (group)
func (a *API) RemoveReminder(ctx context.Context, p RemoveReminderParams) (Raw, error) {
	if isGroupThread(p.Type) {
		return a.post(ctx, "removeReminder", "group_board", "/api/board/topic/remove", map[string]any{
			"grid":    p.ThreadID,
			"topicId": p.ReminderID,
			"imei":    a.sess.IMEI,
		})
	}
	return a.post(ctx, "removeReminder", "group_board", "/api/board/oneone/remove", map[string]any{
		"uid":        p.ThreadID,
		"reminderId": p.ReminderID,
	})
}

// RespondReminderParams are the arguments of respondReminder(groupId, eventId, type).
type RespondReminderParams struct {
	GroupID string `json:"groupId"`
	EventID string `json:"eventId"`
	Type    *int64 `json:"type"` // 1 = join, 2 = decline
}

// RespondReminder ports zca-js board.respondReminder (Zalo PC cmd 12087).
// POST {group_board}/api/board/topic/updateEventResponse
func (a *API) RespondReminder(ctx context.Context, p RespondReminderParams) (Raw, error) {
	return a.post(ctx, "respondReminder", "group_board", "/api/board/topic/updateEventResponse", map[string]any{
		"grid":    boardGrid(p.GroupID),
		"type":    boardOpt(p.Type),
		"eventId": p.EventID,
		"imei":    a.sess.IMEI,
	})
}

// --- one-to-one board topics ---

// CreateOneOneBoardTopicParams is the argument of createOneOneBoardTopic(objectData).
// ObjectData is sent as given (zca-js fields: toUid, title, emoji, startTime,
// repeat, color, plus any other key).
type CreateOneOneBoardTopicParams struct {
	ObjectData map[string]any `json:"objectData"`
}

// CreateOneOneBoardTopic ports zca-js board.createOneOneBoardTopic (Zalo PC cmd 12429).
// POST {group_board}/api/board/oneone/create
func (a *API) CreateOneOneBoardTopic(ctx context.Context, p CreateOneOneBoardTopicParams) (Raw, error) {
	var objectData any
	if p.ObjectData != nil {
		objectData = jsonString(p.ObjectData)
	}
	return a.post(ctx, "createOneOneBoardTopic", "group_board", "/api/board/oneone/create", map[string]any{
		"objectData": objectData,
		"imei":       a.sess.IMEI,
	})
}

// UpdateOneOneBoardTopicParams is the argument of updateOneOneBoardTopic(objectData).
// ObjectData is sent as given (zca-js fields: toUid, reminderId, title, emoji,
// startTime, repeat, color, plus any other key).
type UpdateOneOneBoardTopicParams struct {
	ObjectData map[string]any `json:"objectData"`
}

// UpdateOneOneBoardTopic ports zca-js board.updateOneOneBoardTopic (Zalo PC cmd 12430).
// POST {group_board}/api/board/oneone/update
func (a *API) UpdateOneOneBoardTopic(ctx context.Context, p UpdateOneOneBoardTopicParams) (Raw, error) {
	var objectData any
	if p.ObjectData != nil {
		objectData = jsonString(p.ObjectData)
	}
	return a.post(ctx, "updateOneOneBoardTopic", "group_board", "/api/board/oneone/update", map[string]any{
		"objectData": objectData,
	})
}

// RemoveOneOneBoardTopicParams are the arguments of removeOneOneBoardTopic(uid, reminderId).
type RemoveOneOneBoardTopicParams struct {
	UID        string `json:"uid"`
	ReminderID string `json:"reminderId"`
}

// RemoveOneOneBoardTopic ports zca-js board.removeOneOneBoardTopic (Zalo PC cmd 12431).
// POST {group_board}/api/board/oneone/remove
func (a *API) RemoveOneOneBoardTopic(ctx context.Context, p RemoveOneOneBoardTopicParams) (Raw, error) {
	return a.post(ctx, "removeOneOneBoardTopic", "group_board", "/api/board/oneone/remove", map[string]any{
		"uid":        p.UID,
		"reminderId": p.ReminderID,
	})
}

// GetListOneOneBoardParams is the options argument of getListOneOneBoard(options).
type GetListOneOneBoardParams struct {
	UID            string `json:"uid"`
	ConversationID string `json:"conversationId"` // used when uid is absent
	BoardType      *int64 `json:"boardType"`      // default 1
	Page           *int64 `json:"page"`           // default 1
	Count          *int64 `json:"count"`          // default 20
	LastID         *int64 `json:"lastId"`         // default 0
	LastType       *int64 `json:"lastType"`       // default 0
}

// GetListOneOneBoard ports zca-js board.getListOneOneBoard (Zalo PC cmd 12432).
// GET {group_board}/api/board/oneone/list
// Like zca-js, an error whose message is "null" or "[]" yields an empty list.
func (a *API) GetListOneOneBoard(ctx context.Context, p GetListOneOneBoardParams) (Raw, error) {
	uid := p.UID
	if uid == "" {
		uid = p.ConversationID
	}
	raw, err := a.get(ctx, "getListOneOneBoard", "group_board", "/api/board/oneone/list", map[string]any{
		"objectData": jsonString(map[string]any{
			"uid":        uid,
			"board_type": boardInt(p.BoardType, 1),
			"page":       boardInt(p.Page, 1),
			"count":      boardInt(p.Count, 20),
			"last_id":    boardInt(p.LastID, 0),
			"last_type":  boardInt(p.LastType, 0),
		}),
	})
	return boardFallback(raw, err, `[]`, "null", "[]")
}

// --- pinned topics on the group board ---

// GetListPinTopicsParams are the arguments of getListPinTopics(groupId, boardVersion).
type GetListPinTopicsParams struct {
	GroupID      string `json:"groupId"`
	BoardVersion int64  `json:"boardVersion"` // default 0
}

// GetListPinTopics ports zca-js board.getListPinTopics (Zalo PC cmd 12001).
// GET {group_board}/api/board/pin/list
// Unlike the other pin APIs, zca-js sends groupId here without stripping a
// leading "g".
func (a *API) GetListPinTopics(ctx context.Context, p GetListPinTopicsParams) (Raw, error) {
	return a.get(ctx, "getListPinTopics", "group_board", "/api/board/pin/list", map[string]any{
		"groupId":      p.GroupID,
		"boardVersion": p.BoardVersion,
		"imei":         a.sess.IMEI,
	})
}

// PinBoardTopicParams are the arguments of pinBoardTopic(groupId, topicId, type).
type PinBoardTopicParams struct {
	GroupID string `json:"groupId"`
	TopicID string `json:"topicId"`
	Type    *int64 `json:"type"` // topic type (note, poll, reminder, ...)
}

// PinBoardTopic ports zca-js board.pinBoardTopic (Zalo PC cmd 12004).
// GET {group_board}/api/board/pinv2
func (a *API) PinBoardTopic(ctx context.Context, p PinBoardTopicParams) (Raw, error) {
	return a.get(ctx, "pinBoardTopic", "group_board", "/api/board/pinv2", map[string]any{
		"grid":    boardGrid(p.GroupID),
		"topicId": p.TopicID,
		"type":    boardOpt(p.Type),
	})
}

// UnpinBoardTopicParams are the arguments of unpinBoardTopic(groupId, topic, boardVersion).
// Topic is the pinned topic object (or {id, type}), sent as given.
type UnpinBoardTopicParams struct {
	GroupID      string `json:"groupId"`
	Topic        any    `json:"topic"`
	BoardVersion int64  `json:"boardVersion"` // default 0
}

// UnpinBoardTopic ports zca-js board.unpinBoardTopic (Zalo PC cmd 12005).
// GET {group_board}/api/board/unpinv2
func (a *API) UnpinBoardTopic(ctx context.Context, p UnpinBoardTopicParams) (Raw, error) {
	return a.get(ctx, "unpinBoardTopic", "group_board", "/api/board/unpinv2", map[string]any{
		"grid":         boardGrid(p.GroupID),
		"topic":        p.Topic,
		"boardVersion": p.BoardVersion,
		"imei":         a.sess.IMEI,
	})
}

// MultiUnpinBoardTopicsParams are the arguments of multiUnpinBoardTopics(groupId, topics, boardVersion).
type MultiUnpinBoardTopicsParams struct {
	GroupID      string `json:"groupId"`
	Topics       []any  `json:"topics"`
	BoardVersion int64  `json:"boardVersion"` // default 0
}

// MultiUnpinBoardTopics ports zca-js board.multiUnpinBoardTopics (Zalo PC cmd 12010).
// GET {group_board}/api/board/multi_unpin
func (a *API) MultiUnpinBoardTopics(ctx context.Context, p MultiUnpinBoardTopicsParams) (Raw, error) {
	return a.get(ctx, "multiUnpinBoardTopics", "group_board", "/api/board/multi_unpin", map[string]any{
		"grid":         boardGrid(p.GroupID),
		"topics":       boardList(p.Topics),
		"boardVersion": p.BoardVersion,
	})
}

// ReorderPinTopicsParams are the arguments of reorderPinTopics(groupId, topics, boardVersion).
type ReorderPinTopicsParams struct {
	GroupID      string `json:"groupId"`
	Topics       []any  `json:"topics"`
	BoardVersion int64  `json:"boardVersion"` // default 0
}

// ReorderPinTopics ports zca-js board.reorderPinTopics (Zalo PC cmd 12002).
// POST {group_board}/api/board/pin/update
func (a *API) ReorderPinTopics(ctx context.Context, p ReorderPinTopicsParams) (Raw, error) {
	return a.post(ctx, "reorderPinTopics", "group_board", "/api/board/pin/update", map[string]any{
		"groupId":      boardGrid(p.GroupID),
		"topics":       boardList(p.Topics),
		"boardVersion": p.BoardVersion,
	})
}

// RemoveBoardTopicParams are the arguments of removeBoardTopic(groupId, topicId).
type RemoveBoardTopicParams struct {
	GroupID string `json:"groupId"`
	TopicID string `json:"topicId"`
}

// RemoveBoardTopic ports zca-js board.removeBoardTopic (Zalo PC cmd 12143).
// POST {group_board}/api/board/topic/remove
func (a *API) RemoveBoardTopic(ctx context.Context, p RemoveBoardTopicParams) (Raw, error) {
	return a.post(ctx, "removeBoardTopic", "group_board", "/api/board/topic/remove", map[string]any{
		"grid":    boardGrid(p.GroupID),
		"topicId": p.TopicID,
		"imei":    a.sess.IMEI,
	})
}

// --- pinned messages on the one-to-one friend board ---

// PinFriendMessageParams are the arguments of pinFriendMessage(conversationId, topic, version).
// Topic is the message / topic object to pin, sent as given.
type PinFriendMessageParams struct {
	ConversationID string `json:"conversationId"`
	Topic          any    `json:"topic"`
	Version        int64  `json:"version"` // default 0
}

// PinFriendMessage ports zca-js board.pinFriendMessage (Zalo PC cmd 12067).
// GET {friend_board}/api/friendboard/create
func (a *API) PinFriendMessage(ctx context.Context, p PinFriendMessageParams) (Raw, error) {
	return a.get(ctx, "pinFriendMessage", "friend_board", "/api/friendboard/create", map[string]any{
		"conversationId": p.ConversationID,
		"topic":          p.Topic,
		"version":        p.Version,
		"lang":           a.boardLang(),
	})
}

// ReorderFriendBoardParams are the arguments of reorderFriendBoard(conversationId, topics, version).
type ReorderFriendBoardParams struct {
	ConversationID string `json:"conversationId"`
	Topics         []any  `json:"topics"`
	Version        int64  `json:"version"` // default 0
}

// ReorderFriendBoard ports zca-js board.reorderFriendBoard (Zalo PC cmd 12068).
// GET {friend_board}/api/friendboard/reorder
func (a *API) ReorderFriendBoard(ctx context.Context, p ReorderFriendBoardParams) (Raw, error) {
	return a.get(ctx, "reorderFriendBoard", "friend_board", "/api/friendboard/reorder", map[string]any{
		"conversationId": p.ConversationID,
		"topics":         boardList(p.Topics),
		"version":        p.Version,
		"lang":           a.boardLang(),
	})
}

// UnpinFriendMessagesParams are the arguments of unpinFriendMessages(conversationId, topics, version).
type UnpinFriendMessagesParams struct {
	ConversationID string `json:"conversationId"`
	Topics         []any  `json:"topics"`
	Version        int64  `json:"version"` // default 0
}

// UnpinFriendMessages ports zca-js board.unpinFriendMessages (Zalo PC cmd 12069).
// GET {friend_board}/api/friendboard/multi_unpin
func (a *API) UnpinFriendMessages(ctx context.Context, p UnpinFriendMessagesParams) (Raw, error) {
	return a.get(ctx, "unpinFriendMessages", "friend_board", "/api/friendboard/multi_unpin", map[string]any{
		"conversationId": p.ConversationID,
		"topics":         boardList(p.Topics),
		"version":        p.Version,
		"lang":           a.boardLang(),
	})
}

// --- personal To-Do ---

// CreateTodoParams is the options argument of createTodo(options). Options is
// spread into the payload as given (zca-js fields: title, content, assignees,
// watchers, dueDate, dateDefaultType, status, schedule, src, plus any other key).
type CreateTodoParams struct {
	Options map[string]any `json:"options"`
}

// CreateTodo ports zca-js board.createTodo (Zalo PC cmd 12413).
// POST {boards}/api/board/personal/todo/create
func (a *API) CreateTodo(ctx context.Context, p CreateTodoParams) (Raw, error) {
	payload := make(map[string]any, len(p.Options)+2)
	for k, v := range p.Options {
		payload[k] = v
	}
	if payload["src"] == nil {
		payload["src"] = -1
	}
	payload["imei"] = a.sess.IMEI
	return a.post(ctx, "createTodo", "boards", "/api/board/personal/todo/create", payload)
}

// UpdateTodoParams is the options argument of updateTodo(options). Options is
// sent as the payload as given (zca-js fields: id, title, content, assignees,
// watchers, dueDate, dateDefaultType, status, schedule, plus any other key).
type UpdateTodoParams struct {
	Options map[string]any `json:"options"`
}

// UpdateTodo ports zca-js board.updateTodo (Zalo PC cmd 12414).
// POST {boards}/api/board/personal/todo/update
func (a *API) UpdateTodo(ctx context.Context, p UpdateTodoParams) (Raw, error) {
	payload := make(map[string]any, len(p.Options))
	for k, v := range p.Options {
		payload[k] = v
	}
	return a.post(ctx, "updateTodo", "boards", "/api/board/personal/todo/update", payload)
}

// DeleteTodoParams is the argument of deleteTodo(todoId).
type DeleteTodoParams struct {
	TodoID string `json:"todoId"`
}

// DeleteTodo ports zca-js board.deleteTodo (Zalo PC cmd 12415).
// GET {boards}/api/board/personal/delete
func (a *API) DeleteTodo(ctx context.Context, p DeleteTodoParams) (Raw, error) {
	return a.get(ctx, "deleteTodo", "boards", "/api/board/personal/delete", map[string]any{
		"id": p.TodoID,
	})
}

// GetTodoDetailParams is the argument of getTodoDetail(todoId).
type GetTodoDetailParams struct {
	TodoID string `json:"todoId"`
}

// GetTodoDetail ports zca-js board.getTodoDetail (Zalo PC cmd 12417).
// GET {boards}/api/board/personal/get
func (a *API) GetTodoDetail(ctx context.Context, p GetTodoDetailParams) (Raw, error) {
	return a.get(ctx, "getTodoDetail", "boards", "/api/board/personal/get", map[string]any{
		"id":   p.TodoID,
		"imei": a.sess.IMEI,
	})
}

// GetTodoListParams is the options argument of getTodoList(options). Queries
// is either a ready-made string or an object that gets stringified; when
// absent it defaults to {role:"creator", status:{lt:3}, creator:<own uid>}.
type GetTodoListParams struct {
	ScrollID string `json:"scrollId"`
	Queries  any    `json:"queries"`
	Offset   *int64 `json:"offset"` // default 0
	Limit    *int64 `json:"limit"`  // default 20
	Type     *int64 `json:"type"`   // default 1
}

// GetTodoList ports zca-js board.getTodoList (Zalo PC cmd 12416).
// GET {boards}/api/board/personal/list
// Like zca-js, a "Stop retry." error yields an empty list object.
func (a *API) GetTodoList(ctx context.Context, p GetTodoListParams) (Raw, error) {
	var queries string
	switch q := p.Queries.(type) {
	case string:
		queries = q
	case nil:
		queries = jsonString(map[string]any{
			"role":    "creator",
			"status":  map[string]any{"lt": 3},
			"creator": a.sess.UID,
		})
	default:
		queries = jsonString(q)
	}
	raw, err := a.get(ctx, "getTodoList", "boards", "/api/board/personal/list", map[string]any{
		"scrollId": p.ScrollID,
		"offset":   boardInt(p.Offset, 0),
		"limit":    boardInt(p.Limit, 20),
		"queries":  queries,
		"type":     boardInt(p.Type, 1),
	})
	return boardFallback(raw, err, `{"todos":[],"scrollId":"","total":0}`, "Stop retry.")
}

// UpdateTodoStatusParams are the arguments of updateTodoStatus(todoId, status).
type UpdateTodoStatusParams struct {
	TodoID string `json:"todoId"`
	Status *int64 `json:"status"`
}

// UpdateTodoStatus ports zca-js board.updateTodoStatus (Zalo PC cmd 12418).
// GET {boards}/api/board/personal/todo/status
func (a *API) UpdateTodoStatus(ctx context.Context, p UpdateTodoStatusParams) (Raw, error) {
	return a.get(ctx, "updateTodoStatus", "boards", "/api/board/personal/todo/status", map[string]any{
		"id":     p.TodoID,
		"status": boardOpt(p.Status),
		"imei":   a.sess.IMEI,
	})
}

// DingTodoParams is the argument of dingTodo(taskIds): one task ID or a list.
type DingTodoParams struct {
	TaskIDs BoardIDList `json:"taskIds"`
}

// DingTodo ports zca-js board.dingTodo (Zalo PC cmd 12426).
// GET {boards}/api/board/personal/todo/ding
func (a *API) DingTodo(ctx context.Context, p DingTodoParams) (Raw, error) {
	return a.get(ctx, "dingTodo", "boards", "/api/board/personal/todo/ding", map[string]any{
		"taskIds": boardStrings(p.TaskIDs),
	})
}

// AckDingTodoParams is the argument of ackDingTodo(taskIds): one task ID or a list.
type AckDingTodoParams struct {
	TaskIDs BoardIDList `json:"taskIds"`
}

// AckDingTodo ports zca-js board.ackDingTodo (Zalo PC cmd 12427).
// GET {boards}/api/board/personal/todo/dingack
func (a *API) AckDingTodo(ctx context.Context, p AckDingTodoParams) (Raw, error) {
	return a.get(ctx, "ackDingTodo", "boards", "/api/board/personal/todo/dingack", map[string]any{
		"taskIds": boardStrings(p.TaskIDs),
	})
}

// VerifyTodoParams are the arguments of verifyTodo(scrollId, lastUpdatedTime).
type VerifyTodoParams struct {
	ScrollID        string `json:"scrollId"`        // default ""
	LastUpdatedTime int64  `json:"lastUpdatedTime"` // default 0
}

// VerifyTodo ports zca-js board.verifyTodo (Zalo PC cmd 12603).
// GET {boards}/api/board/personal/todo/verify
// Like zca-js, a "Stop retry." error yields an empty sync object.
func (a *API) VerifyTodo(ctx context.Context, p VerifyTodoParams) (Raw, error) {
	raw, err := a.get(ctx, "verifyTodo", "boards", "/api/board/personal/todo/verify", map[string]any{
		"scrollId":        p.ScrollID,
		"lastUpdatedTime": p.LastUpdatedTime,
		"imei":            a.sess.IMEI,
	})
	return boardFallback(raw, err, `{"deleted":[],"updated":[],"scrollId":""}`, "Stop retry.")
}
