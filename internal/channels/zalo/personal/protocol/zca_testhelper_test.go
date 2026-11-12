package protocol

import (
	"context"
	"encoding/json"
	"testing"
)

// callAndCapture runs fn against a fake Zalo server and returns the single
// request it made. Domain tests use it to assert endpoint, verb and payload.
func callAndCapture(t *testing.T, fn func(ctx context.Context, a *API) (Raw, error)) fakeCall {
	t.Helper()
	f, sess := newFakeZalo(t)
	for _, k := range []string{"group", "profile", "voice_call", "friend", "sticker", "group_board", "file",
		"conversation", "chat", "catalog", "boards", "label", "zimsg", "ai_features", "group_cloud_message",
		"quick_message", "friend_board", "auto_reply", "alias", "reaction", "media_store_send", "media_store",
		"recent_search", "emoji_stt", "sync_action", "group_poll", "backuppcmobile", "aext"} {
		sess.LoginInfo.ZpwServiceMapV3.All[k] = []string{f.srv.URL}
	}
	if _, err := fn(context.Background(), NewAPI(sess, nil)); err != nil {
		t.Fatalf("API call failed: %v", err)
	}
	return f.last()
}

// paramsJSON renders captured params as canonical JSON for comparisons.
func paramsJSON(t *testing.T, c fakeCall) string {
	t.Helper()
	b, err := json.Marshal(c.Params)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
