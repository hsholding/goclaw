package facebook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

// graphCall is one request seen by the fake Graph server.
type graphCall struct {
	contentType string
	auth        string
	json        map[string]any // JSON body
	recipient   string         // multipart "recipient" field
	message     string         // multipart "message" field
	fileName    string
	fileType    string
	fileData    []byte
}

type graphRecorder struct {
	mu    sync.Mutex
	calls []graphCall
}

func (r *graphRecorder) list() []graphCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]graphCall(nil), r.calls...)
}

func (r *graphRecorder) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c := graphCall{contentType: req.Header.Get("Content-Type"), auth: req.Header.Get("Authorization")}
		if strings.HasPrefix(c.contentType, "multipart/form-data") {
			if err := req.ParseMultipartForm(32 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
			}
			c.recipient = req.FormValue("recipient")
			c.message = req.FormValue("message")
			f, fh, err := req.FormFile("filedata")
			if err == nil {
				c.fileName = fh.Filename
				c.fileType = fh.Header.Get("Content-Type")
				c.fileData, _ = io.ReadAll(f)
				f.Close()
			}
			r.mu.Lock()
			r.calls = append(r.calls, c)
			r.mu.Unlock()
			_, _ = w.Write([]byte(`{"recipient_id":"u1","message_id":"m.up","attachment_id":"att-1"}`))
			return
		}
		body, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(body, &c.json)
		r.mu.Lock()
		r.calls = append(r.calls, c)
		r.mu.Unlock()
		_, _ = w.Write([]byte(`{"recipient_id":"u1","message_id":"m.id"}`))
	})
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAttachmentKind(t *testing.T) {
	cases := map[string]string{
		"image/png": "image", "IMAGE/JPEG": "image", "video/mp4": "video",
		"audio/mpeg": "audio", "application/pdf": "file", "": "file",
	}
	for in, want := range cases {
		if got := AttachmentKind(in); got != want {
			t.Errorf("AttachmentKind(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSendAttachment_Multipart(t *testing.T) {
	rec := &graphRecorder{}
	g := newFakeGraph(t, rec.handler(t))
	data := []byte("\x89PNG fake image bytes")
	p := writeFile(t, t.TempDir(), "mat-bang.png", data)

	mid, att, err := g.SendAttachment(context.Background(), "u1", "image", p, "mặt bằng.png")
	if err != nil {
		t.Fatalf("SendAttachment: %v", err)
	}
	if mid != "m.up" || att != "att-1" {
		t.Errorf("ids = %q,%q", mid, att)
	}
	calls := rec.list()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	c := calls[0]
	if c.auth != "Bearer fake-token" {
		t.Errorf("auth = %q", c.auth)
	}
	if c.recipient != `{"id":"u1"}` {
		t.Errorf("recipient = %q", c.recipient)
	}
	var msg struct {
		Attachment struct {
			Type    string         `json:"type"`
			Payload map[string]any `json:"payload"`
		} `json:"attachment"`
	}
	if err := json.Unmarshal([]byte(c.message), &msg); err != nil {
		t.Fatalf("message field %q: %v", c.message, err)
	}
	if msg.Attachment.Type != "image" || msg.Attachment.Payload["is_reusable"] != true {
		t.Errorf("message = %s", c.message)
	}
	if c.fileName != "mặt bằng.png" || c.fileType != "image/png" {
		t.Errorf("file part name=%q type=%q", c.fileName, c.fileType)
	}
	if string(c.fileData) != string(data) {
		t.Errorf("file bytes differ: %q", c.fileData)
	}
}

func TestSendAttachment_TooLargeRefused(t *testing.T) {
	rec := &graphRecorder{}
	g := newFakeGraph(t, rec.handler(t))
	p := filepath.Join(t.TempDir(), "big.mp4")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(messengerMaxAttachmentBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()

	_, _, err = g.SendAttachment(context.Background(), "u1", "video", p, "")
	if !errors.Is(err, ErrAttachmentTooLarge) {
		t.Fatalf("err = %v, want ErrAttachmentTooLarge", err)
	}
	if n := len(rec.list()); n != 0 {
		t.Errorf("server saw %d calls, want 0", n)
	}
}

func TestSendAttachment_BadKind(t *testing.T) {
	g := NewGraphClient("t", "1")
	if _, _, err := g.SendAttachment(context.Background(), "u1", "sticker", "/nope", ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestSendFile_CacheReuse(t *testing.T) {
	rec := &graphRecorder{}
	g := newFakeGraph(t, rec.handler(t))
	dir := t.TempDir()
	p := writeFile(t, dir, "brochure.pdf", []byte("%PDF-1.4 a"))

	for range 2 {
		if _, err := g.SendFile(context.Background(), "u1", p, "", "application/pdf"); err != nil {
			t.Fatalf("SendFile: %v", err)
		}
	}
	calls := rec.list()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	if !strings.HasPrefix(calls[0].contentType, "multipart/") {
		t.Errorf("first call should upload, got %q", calls[0].contentType)
	}
	att := calls[1].json["message"].(map[string]any)["attachment"].(map[string]any)
	if att["type"] != "file" || att["payload"].(map[string]any)["attachment_id"] != "att-1" {
		t.Errorf("second call should reuse the attachment id, got %v", calls[1].json)
	}

	// A changed file is uploaded again.
	later := time.Now().Add(time.Minute)
	if err := os.WriteFile(p, []byte("%PDF-1.4 changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(p, later, later)
	if _, err := g.SendFile(context.Background(), "u1", p, "", "application/pdf"); err != nil {
		t.Fatal(err)
	}
	if c := rec.list()[2]; !strings.HasPrefix(c.contentType, "multipart/") {
		t.Errorf("changed file should be uploaded again, got %q", c.contentType)
	}
}

func TestSend_MessengerTextThenMedia(t *testing.T) {
	rec := &graphRecorder{}
	cfg := facebookInstanceConfig{}
	ch := newTestChannel(t, "111", cfg)
	newFakeGraph(t, rec.handler(t))
	dir := t.TempDir()
	img := writeFile(t, dir, "studio.png", []byte("img"))
	pdf := writeFile(t, dir, "Giấy phép xây dựng.pdf", []byte("pdf"))

	err := ch.Send(context.Background(), bus.OutboundMessage{
		ChatID:  "u1",
		Content: "Dạ em gửi anh tài liệu",
		Media: []bus.MediaAttachment{
			{URL: img, ContentType: "image/png", Caption: "Mặt bằng studio"},
			{URL: filepath.Join(dir, "missing.pdf"), ContentType: "application/pdf"},
			{URL: pdf, ContentType: "application/pdf"},
		},
		Metadata: map[string]string{"fb_mode": "messenger"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	calls := rec.list()
	if len(calls) != 4 {
		t.Fatalf("calls = %d, want 4 (text, caption, image, pdf)", len(calls))
	}
	text := func(c graphCall) string {
		m, _ := c.json["message"].(map[string]any)
		s, _ := m["text"].(string)
		return s
	}
	if text(calls[0]) != "Dạ em gửi anh tài liệu" {
		t.Errorf("call 0 = %v", calls[0].json)
	}
	if text(calls[1]) != "Mặt bằng studio" {
		t.Errorf("call 1 = %v", calls[1].json)
	}
	if calls[2].fileName != "studio.png" || !strings.Contains(calls[2].message, `"image"`) {
		t.Errorf("call 2 = %+v", calls[2])
	}
	if calls[3].fileName != "Giấy phép xây dựng.pdf" || !strings.Contains(calls[3].message, `"file"`) {
		t.Errorf("call 3 = %+v", calls[3])
	}
}

func TestSend_MessengerMediaOnlyRecordsTranscript(t *testing.T) {
	ch, sb := salesChannel(t)
	rec := &graphRecorder{}
	newFakeGraph(t, rec.handler(t))
	img := writeFile(t, t.TempDir(), "mặt bằng.png", []byte("img"))

	err := ch.Send(context.Background(), bus.OutboundMessage{
		ChatID:   "u1",
		Media:    []bus.MediaAttachment{{URL: img, ContentType: "image/png"}},
		Metadata: map[string]string{"fb_mode": "messenger"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if n := len(rec.list()); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	conv, err := sb.Store.Get(context.Background(), "111", "u1")
	if err != nil || conv == nil {
		t.Fatalf("Get: %v %v", conv, err)
	}
	want := "Bot: [gửi ảnh mặt bằng.png]"
	found := false
	for _, l := range conv.Transcript {
		if l == want {
			found = true
		}
	}
	if !found {
		t.Errorf("transcript = %q, want line %q", conv.Transcript, want)
	}
}

func TestSend_MessengerAllMediaFailedReturnsError(t *testing.T) {
	rec := &graphRecorder{}
	ch := newTestChannel(t, "111", facebookInstanceConfig{})
	newFakeGraph(t, rec.handler(t))
	err := ch.Send(context.Background(), bus.OutboundMessage{
		ChatID:   "u1",
		Media:    []bus.MediaAttachment{{URL: "/nonexistent/x.png", ContentType: "image/png"}},
		Metadata: map[string]string{"fb_mode": "messenger"},
	})
	if err == nil {
		t.Fatal("expected error when nothing was sent")
	}
}

func TestSend_MessengerRemoteURLMedia(t *testing.T) {
	rec := &graphRecorder{}
	ch := newTestChannel(t, "111", facebookInstanceConfig{})
	newFakeGraph(t, rec.handler(t))
	err := ch.Send(context.Background(), bus.OutboundMessage{
		ChatID:   "u1",
		Media:    []bus.MediaAttachment{{URL: "https://example.com/a/brochure.pdf?x=1", ContentType: "application/pdf"}},
		Metadata: map[string]string{"fb_mode": "messenger"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	calls := rec.list()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	payload := calls[0].json["message"].(map[string]any)["attachment"].(map[string]any)["payload"].(map[string]any)
	if payload["url"] != "https://example.com/a/brochure.pdf?x=1" {
		t.Errorf("payload = %v", payload)
	}
}
