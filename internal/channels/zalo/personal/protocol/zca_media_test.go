package protocol

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mediaInt(v int) *int { return &v }

// mediaCapture is callAndCapture plus the media_store_send2me service key,
// which the shared helper does not register.
func mediaCapture(t *testing.T, fn func(ctx context.Context, a *API) (Raw, error)) fakeCall {
	t.Helper()
	f, sess := newFakeZalo(t)
	for _, k := range []string{"media_store", "media_store_send2me", "ai_features"} {
		sess.LoginInfo.ZpwServiceMapV3.All[k] = []string{f.srv.URL}
	}
	if _, err := fn(context.Background(), NewAPI(sess, nil)); err != nil {
		t.Fatalf("API call failed: %v", err)
	}
	return f.last()
}

func TestMediaAPIs_WireFormat(t *testing.T) {
	lastFetch := int64(99)
	tests := []struct {
		name    string
		call    func(ctx context.Context, a *API) (Raw, error)
		method  string
		path    string
		params  string
		inQuery bool // encrypted params travel in the query string
	}{
		{"getConversationMedia default", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetConversationMedia(ctx, GetConversationMediaParams{GroupID: "g123"})
		}, http.MethodGet, "/api/mediastore/list",
			`{"group_id":"123","imei":"imei-test","limit":20,"media_type":"media"}`, true},
		{"getConversationMedia paging", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetConversationMedia(ctx, GetConversationMediaParams{ThreadID: "456", MediaType: "file",
				Limit: mediaInt(5), LastID: json.RawMessage(`"abc"`), LastFetchID: &lastFetch})
		}, http.MethodGet, "/api/mediastore/list",
			`{"group_id":"456","imei":"imei-test","lastFetchId":99,"last_id":"abc","limit":5,"media_type":"file"}`, true},
		{"getMediaStorePreview", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetMediaStorePreview(ctx, GetMediaStorePreviewParams{GroupID: "g123"})
		}, http.MethodPost, "/api/mediastore/preview",
			`{"group_id":"123","imei":"imei-test","limit":50}`, true},
		{"getPersonalMedia default", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetPersonalMedia(ctx, GetPersonalMediaParams{})
		}, http.MethodGet, "/api/media/oneone/list", `{"limit":20,"media_type":"media"}`, true},
		{"getPersonalMedia paging", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetPersonalMedia(ctx, GetPersonalMediaParams{MediaType: "link", LastID: json.RawMessage(`7`), LastFetchID: &lastFetch})
		}, http.MethodGet, "/api/media/oneone/list",
			`{"lastFetchId":99,"last_id":7,"limit":20,"media_type":"link"}`, true},
		{"getPersonalMediaPreview", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetPersonalMediaPreview(ctx, GetPersonalMediaPreviewParams{})
		}, http.MethodPost, "/api/media/oneone/preview", `{"limit":50}`, true},
		{"removeConversationMedia", func(ctx context.Context, a *API) (Raw, error) {
			return a.RemoveConversationMedia(ctx, RemoveConversationMediaParams{GroupID: "g123", MediaType: "media",
				MediaID: json.RawMessage(`[1,"2"]`)})
		}, http.MethodPost, "/api/mediastore/remove",
			`{"group_id":"123","media_id":[1,"2"],"media_type":"media"}`, true},
		{"removePersonalMedia", func(ctx context.Context, a *API) (Raw, error) {
			return a.RemovePersonalMedia(ctx, RemovePersonalMediaParams{MediaType: "file", MediaID: json.RawMessage(`42`)})
		}, http.MethodPost, "/api/media/oneone/remove", `{"media_id":42,"media_type":"file"}`, true},
		{"voiceToText", func(ctx context.Context, a *API) (Raw, error) {
			return a.VoiceToText(ctx, VoiceToTextParams{VoiceURL: "https://v/x.aac"})
		}, http.MethodPost, "/api/aifeatures/voice2text", `{"url":"https://v/x.aac"}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := mediaCapture(t, tc.call)
			if c.Method != tc.method {
				t.Errorf("method = %s, want %s", c.Method, tc.method)
			}
			if c.Path != tc.path {
				t.Errorf("path = %s, want %s", c.Path, tc.path)
			}
			if got := paramsJSON(t, c); got != tc.params {
				t.Errorf("params = %s, want %s", got, tc.params)
			}
			if got := c.Query.Has("params"); got != tc.inQuery {
				t.Errorf("params in query = %v, want %v", got, tc.inQuery)
			}
		})
	}
}

func TestMediaValidation(t *testing.T) {
	a := NewAPI(NewSession(), nil)
	ctx := context.Background()
	check := func(name, want string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", name, err, want)
		}
	}
	_, err := a.GetConversationMedia(ctx, GetConversationMediaParams{})
	check("getConversationMedia", "missing groupId", err)
	_, err = a.GetMediaStorePreview(ctx, GetMediaStorePreviewParams{})
	check("getMediaStorePreview", "missing groupId", err)
	_, err = a.RemoveConversationMedia(ctx, RemoveConversationMediaParams{})
	check("removeConversationMedia", "missing groupId", err)
	_, err = a.RemovePersonalMedia(ctx, RemovePersonalMediaParams{MediaType: "file"})
	check("removePersonalMedia", "missing mediaType or mediaId", err)
	_, err = a.RemovePersonalMedia(ctx, RemovePersonalMediaParams{MediaID: json.RawMessage(`1`)})
	check("removePersonalMedia", "missing mediaType or mediaId", err)
	_, err = a.VoiceToText(ctx, VoiceToTextParams{})
	check("voiceToText", "missing voiceUrl", err)
	_, err = a.UploadAttachment(ctx, UploadAttachmentParams{ThreadID: "1"})
	check("uploadAttachment", "missing sources", err)
	_, err = a.UploadAttachment(ctx, UploadAttachmentParams{Sources: mediaSourceList{"/nonexistent/a.png"}})
	check("uploadAttachment", "missing threadId", err)
	_, err = a.UploadAttachment(ctx, UploadAttachmentParams{Sources: mediaSourceList{"/nonexistent/a.png"}, ThreadID: "1"})
	check("uploadAttachment", "file not found", err)
}

func TestVoiceToText_FallbackDomain(t *testing.T) {
	// Without an ai_features entry the request must target the fallback
	// domain; a cancelled context keeps the test off the network.
	_, sess := newFakeZalo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewAPI(sess, nil).VoiceToText(ctx, VoiceToTextParams{VoiceURL: "https://v/x.aac"})
	if err == nil || !strings.Contains(err.Error(), "tt-ai-features-wpa.chat.zalo.me") {
		t.Errorf("err = %v, want a request error naming the fallback domain", err)
	}
}

func TestUploadAttachment(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "pic.png")
	doc := filepath.Join(dir, "doc.pdf")
	for _, p := range []string{img, doc} {
		if err := os.WriteFile(p, []byte("not really a file of that type"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	f, sess := newFakeZalo(t)
	f.handle = func(path string, params map[string]any) (any, int) {
		return map[string]any{"normalUrl": "n", "hdUrl": "h", "thumbUrl": "t", "photoId": 77,
			"clientFileId": 5, "chunkId": 1, "finished": 1}, 0
	}
	a := NewAPI(sess, nil)
	ctx := context.Background()

	raw, err := a.Call(ctx, "uploadAttachment", json.RawMessage(`{"sources":`+jsonString(img)+`,"threadId":"g9","type":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(raw, &got); err != nil || len(got) != 1 {
		t.Fatalf("result = %s (%v)", raw, err)
	}
	r := got[0]
	if r["fileType"] != "image" || r["normalUrl"] != "n" || r["hdUrl"] != "h" || r["thumbUrl"] != "t" ||
		r["photoId"] != float64(77) || r["clientFileId"] != float64(5) || r["finished"] != true ||
		r["totalSize"] != float64(30) || r["hdSize"] != float64(30) {
		t.Errorf("image result = %v", r)
	}
	c := f.last()
	if c.Method != http.MethodPost || c.Path != "/api/group/photo_original/upload" {
		t.Errorf("image upload went to %s %s", c.Method, c.Path)
	}
	if c.Params["grid"] != "g9" || c.Params["fileName"] != "pic.png" {
		t.Errorf("upload params = %v", c.Params)
	}

	// Non-image files need the listener for the socket callback.
	calls := len(f.calls)
	_, err = a.UploadAttachment(ctx, UploadAttachmentParams{Sources: mediaSourceList{img, doc}, ThreadID: "9"})
	if err == nil || !strings.Contains(err.Error(), "requires the listener") {
		t.Errorf("err = %v, want a listener error", err)
	}
	if len(f.calls) != calls {
		t.Error("nothing may be uploaded when a source is rejected")
	}

	// Server-side restrictions from settings.features.sharefile.
	sess.Settings = &Settings{}
	sess.Settings.Features.Sharefile.RestrictedExtFile = []string{"png"}
	_, err = a.UploadAttachment(ctx, UploadAttachmentParams{Sources: mediaSourceList{img}, ThreadID: "9"})
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("err = %v, want a restricted-extension error", err)
	}
	sess.Settings.Features.Sharefile.RestrictedExtFile = nil
	sess.Settings.Features.Sharefile.MaxFile = 1
	_, err = a.UploadAttachment(ctx, UploadAttachmentParams{Sources: mediaSourceList{img, img}, ThreadID: "9"})
	if err == nil || !strings.Contains(err.Error(), "exceed maximum file of 1") {
		t.Errorf("err = %v, want a max-file error", err)
	}
}

func TestMediaDomainComplete(t *testing.T) {
	want := []string{
		"getConversationMedia", "getMediaStorePreview", "getPersonalMedia", "getPersonalMediaPreview",
		"removeConversationMedia", "removePersonalMedia", "uploadAttachment", "voiceToText",
	}
	if got := APIDomains()["media"]; !reflect.DeepEqual(got, want) {
		t.Errorf("media domain = %v\nwant %v", got, want)
	}
}
