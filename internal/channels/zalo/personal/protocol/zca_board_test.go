package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func boardI64(v int64) *int64 { return &v }

// boardObjectData decodes the stringified objectData payload field.
func boardObjectData(t *testing.T, c fakeCall) map[string]any {
	t.Helper()
	s, ok := c.Params["objectData"].(string)
	if !ok {
		t.Fatalf("objectData is not a string: %v", c.Params)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("objectData is not JSON: %v", err)
	}
	return out
}

func TestBoardAPIs_WireFormat(t *testing.T) {
	topic := map[string]any{"id": "t1", "type": float64(2)}
	cases := []struct {
		name   string
		call   func(ctx context.Context, a *API) (Raw, error)
		method string
		path   string
		want   map[string]any // exact decrypted params
	}{
		{"ackDingTodo", func(ctx context.Context, a *API) (Raw, error) {
			return a.AckDingTodo(ctx, AckDingTodoParams{TaskIDs: BoardIDList{"t1", "t2"}})
		}, "GET", "/api/board/personal/todo/dingack", map[string]any{"taskIds": []any{"t1", "t2"}}},

		{"addPollOptions", func(ctx context.Context, a *API) (Raw, error) {
			return a.AddPollOptions(ctx, AddPollOptionsParams{
				PollID:         "55",
				Options:        []AddPollOptionsOption{{Voted: true, Content: "c"}},
				VotedOptionIDs: BoardIDList{"7"},
			})
		}, "GET", "/api/poll/option/add", map[string]any{
			"poll_id": float64(55), "new_options": `[{"voted":true,"content":"c"}]`, "voted_option_ids": []any{float64(7)},
		}},

		{"createNote", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateNote(ctx, CreateNoteParams{Title: "hi", PinAct: true, GroupID: "g1"})
		}, "POST", "/api/board/topic/createv2", map[string]any{
			"grid": "g1", "type": float64(0), "color": float64(-16777216), "emoji": "", "startTime": float64(-1),
			"duration": float64(-1), "params": `{"title":"hi"}`, "repeat": float64(0), "src": float64(1),
			"imei": "imei-test", "pinAct": float64(1),
		}},

		{"createOneOneBoardTopic", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateOneOneBoardTopic(ctx, CreateOneOneBoardTopicParams{ObjectData: map[string]any{"toUid": "2000"}})
		}, "POST", "/api/board/oneone/create", map[string]any{"objectData": `{"toUid":"2000"}`, "imei": "imei-test"}},

		{"createPoll", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreatePoll(ctx, CreatePollParams{Question: "q", Options: []string{"a", "b"}, AllowMultiChoices: true, GroupID: "g1"})
		}, "POST", "/api/poll/create", map[string]any{
			"group_id": "g1", "question": "q", "options": []any{"a", "b"}, "expired_time": float64(0), "pinAct": false,
			"allow_multi_choices": true, "allow_add_new_option": false, "is_hide_vote_preview": false,
			"is_anonymous": false, "poll_type": float64(0), "src": float64(1), "imei": "imei-test",
		}},

		{"createReminder group", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateReminder(ctx, CreateReminderParams{Title: "r", StartTime: boardI64(1700), Repeat: boardI64(2), ThreadID: "g1", Type: ThreadTypeGroup})
		}, "POST", "/api/board/topic/createv2", map[string]any{
			"grid": "g1", "type": float64(0), "color": float64(-16245706), "emoji": "⏰", "startTime": float64(1700),
			"duration": float64(-1), "params": `{"title":"r"}`, "repeat": float64(2), "src": float64(1),
			"imei": "imei-test", "pinAct": float64(0),
		}},

		{"createTodo", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateTodo(ctx, CreateTodoParams{Options: map[string]any{"title": "t", "assignees": []string{"1"}}})
		}, "POST", "/api/board/personal/todo/create", map[string]any{
			"title": "t", "assignees": []any{"1"}, "src": float64(-1), "imei": "imei-test",
		}},

		{"deleteTodo", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteTodo(ctx, DeleteTodoParams{TodoID: "td1"})
		}, "GET", "/api/board/personal/delete", map[string]any{"id": "td1"}},

		{"dingTodo", func(ctx context.Context, a *API) (Raw, error) {
			return a.DingTodo(ctx, DingTodoParams{TaskIDs: BoardIDList{"t1"}})
		}, "GET", "/api/board/personal/todo/ding", map[string]any{"taskIds": []any{"t1"}}},

		{"editNote", func(ctx context.Context, a *API) (Raw, error) {
			return a.EditNote(ctx, EditNoteParams{Title: "hi", TopicID: "tp1", GroupID: "g1"})
		}, "POST", "/api/board/topic/updatev2", map[string]any{
			"grid": "g1", "type": float64(0), "color": float64(-16777216), "emoji": "", "startTime": float64(-1),
			"duration": float64(-1), "params": `{"title":"hi"}`, "topicId": "tp1", "repeat": float64(0),
			"imei": "imei-test", "pinAct": float64(2),
		}},

		{"editReminder group", func(ctx context.Context, a *API) (Raw, error) {
			return a.EditReminder(ctx, EditReminderParams{Title: "r", TopicID: "tp1", StartTime: boardI64(1700), ThreadID: "g1", Type: ThreadTypeGroup})
		}, "POST", "/api/board/topic/updatev2", map[string]any{
			"grid": "g1", "type": float64(0), "color": float64(-16777216), "emoji": "", "startTime": float64(1700),
			"duration": float64(-1), "params": `{"title":"r"}`, "topicId": "tp1", "repeat": float64(0),
			"imei": "imei-test", "pinAct": float64(2),
		}},

		{"getListBoard", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListBoard(ctx, GetListBoardParams{GroupID: "g1", Page: boardI64(3)})
		}, "GET", "/api/board/list", map[string]any{
			"group_id": "g1", "board_type": float64(0), "page": float64(3), "count": float64(20),
			"last_id": float64(0), "last_type": float64(0), "imei": "imei-test",
		}},

		{"getListPinTopics", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListPinTopics(ctx, GetListPinTopicsParams{GroupID: "g1"})
		}, "GET", "/api/board/pin/list", map[string]any{"groupId": "g1", "boardVersion": float64(0), "imei": "imei-test"}},

		{"getPollDetail", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetPollDetail(ctx, GetPollDetailParams{PollID: "55"})
		}, "POST", "/api/poll/detail", map[string]any{"poll_id": float64(55), "imei": "imei-test"}},

		{"getReminder", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetReminder(ctx, GetReminderParams{ReminderID: "r1"})
		}, "GET", "/api/board/topic/getReminder", map[string]any{"eventId": "r1", "imei": "imei-test"}},

		{"getReminderResponses", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetReminderResponses(ctx, GetReminderResponsesParams{ReminderID: "r1"})
		}, "GET", "/api/board/topic/listResponseEvent", map[string]any{"eventId": "r1"}},

		{"getTodoDetail", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetTodoDetail(ctx, GetTodoDetailParams{TodoID: "td1"})
		}, "GET", "/api/board/personal/get", map[string]any{"id": "td1", "imei": "imei-test"}},

		{"getTodoList defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetTodoList(ctx, GetTodoListParams{})
		}, "GET", "/api/board/personal/list", map[string]any{
			"scrollId": "", "offset": float64(0), "limit": float64(20), "type": float64(1),
			"queries": `{"creator":"1000","role":"creator","status":{"lt":3}}`,
		}},

		{"lockPoll", func(ctx context.Context, a *API) (Raw, error) {
			return a.LockPoll(ctx, LockPollParams{PollID: "55"})
		}, "POST", "/api/poll/end", map[string]any{"poll_id": float64(55), "imei": "imei-test"}},

		{"multiUnpinBoardTopics", func(ctx context.Context, a *API) (Raw, error) {
			return a.MultiUnpinBoardTopics(ctx, MultiUnpinBoardTopicsParams{GroupID: "g123", Topics: []any{topic}, BoardVersion: 4})
		}, "GET", "/api/board/multi_unpin", map[string]any{"grid": "123", "topics": []any{topic}, "boardVersion": float64(4)}},

		{"pinBoardTopic", func(ctx context.Context, a *API) (Raw, error) {
			return a.PinBoardTopic(ctx, PinBoardTopicParams{GroupID: "g123", TopicID: "tp1", Type: boardI64(1)})
		}, "GET", "/api/board/pinv2", map[string]any{"grid": "123", "topicId": "tp1", "type": float64(1)}},

		{"pinFriendMessage", func(ctx context.Context, a *API) (Raw, error) {
			return a.PinFriendMessage(ctx, PinFriendMessageParams{ConversationID: "2000", Topic: topic})
		}, "GET", "/api/friendboard/create", map[string]any{"conversationId": "2000", "topic": topic, "version": float64(0), "lang": "vi"}},

		{"removeBoardTopic", func(ctx context.Context, a *API) (Raw, error) {
			return a.RemoveBoardTopic(ctx, RemoveBoardTopicParams{GroupID: "g123", TopicID: "tp1"})
		}, "POST", "/api/board/topic/remove", map[string]any{"grid": "123", "topicId": "tp1", "imei": "imei-test"}},

		{"removeOneOneBoardTopic", func(ctx context.Context, a *API) (Raw, error) {
			return a.RemoveOneOneBoardTopic(ctx, RemoveOneOneBoardTopicParams{UID: "2000", ReminderID: "r1"})
		}, "POST", "/api/board/oneone/remove", map[string]any{"uid": "2000", "reminderId": "r1"}},

		{"removeReminder user", func(ctx context.Context, a *API) (Raw, error) {
			return a.RemoveReminder(ctx, RemoveReminderParams{ReminderID: "r1", ThreadID: "2000"})
		}, "POST", "/api/board/oneone/remove", map[string]any{"uid": "2000", "reminderId": "r1"}},

		{"removeReminder group", func(ctx context.Context, a *API) (Raw, error) {
			return a.RemoveReminder(ctx, RemoveReminderParams{ReminderID: "r1", ThreadID: "g1", Type: ThreadTypeGroup})
		}, "POST", "/api/board/topic/remove", map[string]any{"grid": "g1", "topicId": "r1", "imei": "imei-test"}},

		{"reorderFriendBoard", func(ctx context.Context, a *API) (Raw, error) {
			return a.ReorderFriendBoard(ctx, ReorderFriendBoardParams{ConversationID: "2000", Topics: []any{topic}, Version: 2})
		}, "GET", "/api/friendboard/reorder", map[string]any{"conversationId": "2000", "topics": []any{topic}, "version": float64(2), "lang": "vi"}},

		{"reorderPinTopics", func(ctx context.Context, a *API) (Raw, error) {
			return a.ReorderPinTopics(ctx, ReorderPinTopicsParams{GroupID: "g123", Topics: []any{topic}})
		}, "POST", "/api/board/pin/update", map[string]any{"groupId": "123", "topics": []any{topic}, "boardVersion": float64(0)}},

		{"respondReminder", func(ctx context.Context, a *API) (Raw, error) {
			return a.RespondReminder(ctx, RespondReminderParams{GroupID: "g123", EventID: "e1", Type: boardI64(2)})
		}, "POST", "/api/board/topic/updateEventResponse", map[string]any{"grid": "123", "type": float64(2), "eventId": "e1", "imei": "imei-test"}},

		{"sharePoll", func(ctx context.Context, a *API) (Raw, error) {
			return a.SharePoll(ctx, SharePollParams{PollID: "55"})
		}, "POST", "/api/poll/share", map[string]any{"poll_id": float64(55), "imei": "imei-test"}},

		{"unpinBoardTopic", func(ctx context.Context, a *API) (Raw, error) {
			return a.UnpinBoardTopic(ctx, UnpinBoardTopicParams{GroupID: "g123", Topic: topic, BoardVersion: 9})
		}, "GET", "/api/board/unpinv2", map[string]any{"grid": "123", "topic": topic, "boardVersion": float64(9), "imei": "imei-test"}},

		{"unpinFriendMessages", func(ctx context.Context, a *API) (Raw, error) {
			return a.UnpinFriendMessages(ctx, UnpinFriendMessagesParams{ConversationID: "2000", Topics: []any{topic}})
		}, "GET", "/api/friendboard/multi_unpin", map[string]any{"conversationId": "2000", "topics": []any{topic}, "version": float64(0), "lang": "vi"}},

		{"updateOneOneBoardTopic", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateOneOneBoardTopic(ctx, UpdateOneOneBoardTopicParams{ObjectData: map[string]any{"reminderId": "r1"}})
		}, "POST", "/api/board/oneone/update", map[string]any{"objectData": `{"reminderId":"r1"}`}},

		{"updateTodo", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateTodo(ctx, UpdateTodoParams{Options: map[string]any{"id": "td1", "title": "new"}})
		}, "POST", "/api/board/personal/todo/update", map[string]any{"id": "td1", "title": "new"}},

		{"updateTodoStatus", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateTodoStatus(ctx, UpdateTodoStatusParams{TodoID: "td1", Status: boardI64(3)})
		}, "GET", "/api/board/personal/todo/status", map[string]any{"id": "td1", "status": float64(3), "imei": "imei-test"}},

		{"verifyTodo", func(ctx context.Context, a *API) (Raw, error) {
			return a.VerifyTodo(ctx, VerifyTodoParams{})
		}, "GET", "/api/board/personal/todo/verify", map[string]any{"scrollId": "", "lastUpdatedTime": float64(0), "imei": "imei-test"}},

		{"votePoll", func(ctx context.Context, a *API) (Raw, error) {
			return a.VotePoll(ctx, VotePollParams{PollID: "55", OptionID: BoardIDList{"7", "8"}})
		}, "GET", "/api/poll/vote", map[string]any{"poll_id": float64(55), "option_ids": []any{float64(7), float64(8)}, "imei": "imei-test"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, tc.call)
			if c.Method != tc.method || c.Path != tc.path {
				t.Errorf("request = %s %s, want %s %s", c.Method, c.Path, tc.method, tc.path)
			}
			if !reflect.DeepEqual(c.Params, tc.want) {
				t.Errorf("params mismatch\n got: %s\nwant: %s", paramsJSON(t, c), jsonString(tc.want))
			}
		})
	}
}

// The objectData-carrying APIs: user branches of the reminder calls and the
// one-to-one board list.
func TestBoardAPIs_ObjectData(t *testing.T) {
	t.Run("createReminder user", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateReminder(ctx, CreateReminderParams{Title: "r", StartTime: boardI64(1700), ThreadID: "2000"})
		})
		if c.Method != http.MethodPost || c.Path != "/api/board/oneone/create" {
			t.Errorf("request = %s %s", c.Method, c.Path)
		}
		if c.Params["imei"] != "imei-test" || len(c.Params) != 2 {
			t.Errorf("params = %v", c.Params)
		}
		want := map[string]any{
			"toUid": "2000", "type": float64(0), "color": float64(-16245706), "emoji": "⏰", "startTime": float64(1700),
			"duration": float64(-1), "params": map[string]any{"title": "r"}, "needPin": false, "repeat": float64(0),
			"creatorUid": "1000", "src": float64(1),
		}
		if got := boardObjectData(t, c); !reflect.DeepEqual(got, want) {
			t.Errorf("objectData = %v", got)
		}
	})

	t.Run("createReminder default start time is now", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateReminder(ctx, CreateReminderParams{Title: "r", ThreadID: "g1", Type: ThreadTypeGroup})
		})
		if st, _ := c.Params["startTime"].(float64); st < 1.6e12 {
			t.Errorf("startTime = %v, want a current ms timestamp", c.Params["startTime"])
		}
	})

	t.Run("editReminder user", func(t *testing.T) {
		emoji := "x"
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.EditReminder(ctx, EditReminderParams{Title: "r", TopicID: "tp1", Emoji: &emoji, StartTime: boardI64(1700), Repeat: boardI64(1), ThreadID: "2000"})
		})
		if c.Method != http.MethodPost || c.Path != "/api/board/oneone/update" {
			t.Errorf("request = %s %s", c.Method, c.Path)
		}
		if len(c.Params) != 1 {
			t.Errorf("user branch must carry only objectData, got %v", c.Params)
		}
		want := map[string]any{
			"toUid": "2000", "type": float64(0), "color": float64(-16777216), "emoji": "x", "startTime": float64(1700),
			"duration": float64(-1), "params": map[string]any{"title": "r"}, "needPin": false, "reminderId": "tp1",
			"repeat": float64(1),
		}
		if got := boardObjectData(t, c); !reflect.DeepEqual(got, want) {
			t.Errorf("objectData = %v", got)
		}
	})

	t.Run("getListReminder user", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListReminder(ctx, GetListReminderParams{ThreadID: "2000"})
		})
		if c.Method != http.MethodGet || c.Path != "/api/board/oneone/list" || len(c.Params) != 1 {
			t.Errorf("request = %s %s %v", c.Method, c.Path, c.Params)
		}
		want := map[string]any{"uid": "2000", "board_type": float64(1), "page": float64(1), "count": float64(20),
			"last_id": float64(0), "last_type": float64(0)}
		if got := boardObjectData(t, c); !reflect.DeepEqual(got, want) {
			t.Errorf("objectData = %v", got)
		}
	})

	t.Run("getListReminder group", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListReminder(ctx, GetListReminderParams{ThreadID: "g1", Type: ThreadTypeGroup, Page: boardI64(2), Count: boardI64(5)})
		})
		if c.Method != http.MethodGet || c.Path != "/api/board/listReminder" || c.Params["imei"] != "imei-test" {
			t.Errorf("request = %s %s %v", c.Method, c.Path, c.Params)
		}
		want := map[string]any{"group_id": "g1", "board_type": float64(1), "page": float64(2), "count": float64(5),
			"last_id": float64(0), "last_type": float64(0)}
		if got := boardObjectData(t, c); !reflect.DeepEqual(got, want) {
			t.Errorf("objectData = %v", got)
		}
	})

	t.Run("getListOneOneBoard", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListOneOneBoard(ctx, GetListOneOneBoardParams{ConversationID: "2000", LastID: boardI64(9)})
		})
		if c.Method != http.MethodGet || c.Path != "/api/board/oneone/list" || len(c.Params) != 1 {
			t.Errorf("request = %s %s %v", c.Method, c.Path, c.Params)
		}
		want := map[string]any{"uid": "2000", "board_type": float64(1), "page": float64(1), "count": float64(20),
			"last_id": float64(9), "last_type": float64(0)}
		if got := boardObjectData(t, c); !reflect.DeepEqual(got, want) {
			t.Errorf("objectData = %v", got)
		}
	})
}

func TestBoardAPIs_DefaultsAndOmissions(t *testing.T) {
	t.Run("votePoll without options unvotes", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.VotePoll(ctx, VotePollParams{PollID: "55"})
		})
		if ids, ok := c.Params["option_ids"].([]any); !ok || len(ids) != 0 {
			t.Errorf("option_ids = %#v, want []", c.Params["option_ids"])
		}
	})

	t.Run("absent optional keys are omitted", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.PinBoardTopic(ctx, PinBoardTopicParams{GroupID: "1", TopicID: "tp"})
		})
		if _, has := c.Params["type"]; has {
			t.Errorf("type must be omitted: %v", c.Params)
		}
		c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.MultiUnpinBoardTopics(ctx, MultiUnpinBoardTopicsParams{GroupID: "1"})
		})
		if _, has := c.Params["topics"]; has {
			t.Errorf("topics must be omitted: %v", c.Params)
		}
		c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.AddPollOptions(ctx, AddPollOptionsParams{PollID: "1"})
		})
		if len(c.Params) != 1 {
			t.Errorf("only poll_id expected: %v", c.Params)
		}
	})

	t.Run("createTodo keeps caller src", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateTodo(ctx, CreateTodoParams{Options: map[string]any{"src": 5}})
		})
		if c.Params["src"] != float64(5) {
			t.Errorf("src = %v", c.Params["src"])
		}
	})

	t.Run("getTodoList queries string and object", func(t *testing.T) {
		c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.GetTodoList(ctx, GetTodoListParams{Queries: `{"x":1}`, ScrollID: "s", Type: boardI64(2)})
		})
		if c.Params["queries"] != `{"x":1}` || c.Params["scrollId"] != "s" || c.Params["type"] != float64(2) {
			t.Errorf("params = %v", c.Params)
		}
		c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
			return a.GetTodoList(ctx, GetTodoListParams{Queries: map[string]any{"role": "assignee"}})
		})
		if c.Params["queries"] != `{"role":"assignee"}` {
			t.Errorf("queries = %v", c.Params["queries"])
		}
	})

	t.Run("language falls back to vi", func(t *testing.T) {
		f, sess := newFakeZalo(t)
		sess.LoginInfo.ZpwServiceMapV3.All["friend_board"] = []string{f.srv.URL}
		sess.Language = ""
		if _, err := NewAPI(sess, nil).PinFriendMessage(context.Background(), PinFriendMessageParams{ConversationID: "1"}); err != nil {
			t.Fatal(err)
		}
		if got := f.last().Params["lang"]; got != "vi" {
			t.Errorf("lang = %v", got)
		}
	})

	t.Run("getPollDetail requires poll id", func(t *testing.T) {
		_, err := NewAPI(NewSession(), nil).GetPollDetail(context.Background(), GetPollDetailParams{})
		if err == nil || !strings.Contains(err.Error(), "getPollDetail") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestBoardAPIs_DynamicCall(t *testing.T) {
	// votePoll(pollId, optionId): numbers and a single option id are accepted.
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "votePoll", json.RawMessage(`{"pollId":55,"optionId":7}`))
	})
	if c.Params["poll_id"] != float64(55) || !reflect.DeepEqual(c.Params["option_ids"], []any{float64(7)}) {
		t.Errorf("params = %v", c.Params)
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "votePoll", json.RawMessage(`{"pollId":"55","optionId":["7",8]}`))
	})
	if !reflect.DeepEqual(c.Params["option_ids"], []any{float64(7), float64(8)}) {
		t.Errorf("params = %v", c.Params)
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "dingTodo", json.RawMessage(`{"taskIds":"t1"}`))
	})
	if !reflect.DeepEqual(c.Params["taskIds"], []any{"t1"}) {
		t.Errorf("params = %v", c.Params)
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "createTodo", json.RawMessage(`{"options":{"title":"t","dueDate":1700000000000}}`))
	})
	if c.Params["title"] != "t" || c.Params["dueDate"] != float64(1700000000000) || c.Params["src"] != float64(-1) {
		t.Errorf("params = %v", c.Params)
	}
}

func TestBoardAPIs_ResponseShaping(t *testing.T) {
	newAPI := func(t *testing.T, data any, code int) *API {
		f, sess := newFakeZalo(t)
		for _, k := range []string{"group_board", "boards"} {
			sess.LoginInfo.ZpwServiceMapV3.All[k] = []string{f.srv.URL}
		}
		f.handle = func(string, map[string]any) (any, int) { return data, code }
		return NewAPI(sess, nil)
	}
	ctx := context.Background()

	t.Run("getListReminder parses the stringified list", func(t *testing.T) {
		raw, err := newAPI(t, `[{"id":"r1"}]`, 0).GetListReminder(ctx, GetListReminderParams{ThreadID: "1"})
		if err != nil || string(raw) != `[{"id":"r1"}]` {
			t.Errorf("raw = %s, err = %v", raw, err)
		}
	})

	t.Run("createNote parses params", func(t *testing.T) {
		raw, err := newAPI(t, map[string]any{"id": "n1", "params": `{"title":"hi"}`}, 0).CreateNote(ctx, CreateNoteParams{GroupID: "1"})
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			ID     string `json:"id"`
			Params struct {
				Title string `json:"title"`
			} `json:"params"`
		}
		if err := json.Unmarshal(raw, &got); err != nil || got.ID != "n1" || got.Params.Title != "hi" {
			t.Errorf("raw = %s, err = %v", raw, err)
		}
	})

	t.Run("getListBoard parses params of non-poll items", func(t *testing.T) {
		data := map[string]any{"count": 2, "items": []any{
			map[string]any{"boardType": 1, "data": map[string]any{"params": `{"title":"note"}`}},
			map[string]any{"boardType": 3, "data": map[string]any{"params": `{"title":"poll"}`}},
		}}
		raw, err := newAPI(t, data, 0).GetListBoard(ctx, GetListBoardParams{GroupID: "1"})
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Items []struct {
				Data struct {
					Params any `json:"params"`
				} `json:"data"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &got); err != nil || len(got.Items) != 2 {
			t.Fatalf("raw = %s, err = %v", raw, err)
		}
		if m, ok := got.Items[0].Data.Params.(map[string]any); !ok || m["title"] != "note" {
			t.Errorf("note params not parsed: %s", raw)
		}
		if _, ok := got.Items[1].Data.Params.(string); !ok {
			t.Errorf("poll params must stay a string: %s", raw)
		}
	})

	t.Run("errors pass through", func(t *testing.T) {
		_, err := newAPI(t, nil, 114).GetTodoList(ctx, GetTodoListParams{})
		if ErrorCode(err) != 114 {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("fallback on known error messages", func(t *testing.T) {
		raw, err := boardFallback(nil, &APIError{Op: "getTodoList", Code: 1, Message: "Stop retry."}, `{"todos":[]}`, "Stop retry.")
		if err != nil || string(raw) != `{"todos":[]}` {
			t.Errorf("raw = %s, err = %v", raw, err)
		}
		raw, err = boardFallback(nil, &APIError{Code: 1, Message: "[]"}, `[]`, "null", "[]")
		if err != nil || string(raw) != `[]` {
			t.Errorf("raw = %s, err = %v", raw, err)
		}
		other := errors.New("boom")
		if _, err = boardFallback(nil, other, `[]`, "null"); err != other {
			t.Errorf("unrelated error must pass through, got %v", err)
		}
		if raw, err = boardFallback(Raw(`1`), nil, `[]`, "null"); err != nil || string(raw) != `1` {
			t.Errorf("success must pass through, got %s %v", raw, err)
		}
	})
}

func TestBoardAPIs_Registered(t *testing.T) {
	want := []string{
		"ackDingTodo", "addPollOptions", "createNote", "createOneOneBoardTopic", "createPoll", "createReminder",
		"createTodo", "deleteTodo", "dingTodo", "editNote", "editReminder", "getListBoard", "getListOneOneBoard",
		"getListPinTopics", "getListReminder", "getPollDetail", "getReminder", "getReminderResponses",
		"getTodoDetail", "getTodoList", "lockPoll", "multiUnpinBoardTopics", "pinBoardTopic", "pinFriendMessage",
		"removeBoardTopic", "removeOneOneBoardTopic", "removeReminder", "reorderFriendBoard", "reorderPinTopics",
		"respondReminder", "sharePoll", "unpinBoardTopic", "unpinFriendMessages", "updateOneOneBoardTopic",
		"updateTodo", "updateTodoStatus", "verifyTodo", "votePoll",
	}
	if len(want) != 38 {
		t.Fatalf("expected list has %d names, want 38", len(want))
	}
	if got := APIDomains()["board"]; !reflect.DeepEqual(got, want) {
		t.Errorf("board domain = %v\nwant %v", got, want)
	}
}
