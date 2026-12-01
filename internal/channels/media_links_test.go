package channels

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

func mediaMsg(content string, paths ...string) bus.OutboundMessage {
	msg := bus.OutboundMessage{Channel: "zl", ChatID: "u1", Content: content}
	for _, p := range paths {
		msg.Media = append(msg.Media, bus.MediaAttachment{URL: p})
	}
	return msg
}

func TestAttachMediaLinksAppendsOneLink(t *testing.T) {
	m := NewManager(nil)
	m.SetMediaLinker(func(_ context.Context, path, name string) (string, error) {
		return "https://drive.example/" + name, nil
	})
	got := m.attachMediaLinks(context.Background(), mediaMsg("Dạ em gửi anh báo giá.", "/tmp/bao-gia.pdf"))
	want := "Dạ em gửi anh báo giá.\n\n📎 Link tải lại file: https://drive.example/bao-gia.pdf"
	if got.Content != want {
		t.Errorf("content =\n%q\nwant\n%q", got.Content, want)
	}
	if len(got.Media) != 1 {
		t.Error("the attachment itself must still be sent")
	}
}

func TestAttachMediaLinksListsSeveralInOrder(t *testing.T) {
	m := NewManager(nil)
	m.SetMediaLinker(func(_ context.Context, _, name string) (string, error) {
		return "https://drive.example/" + name, nil
	})
	got := m.attachMediaLinks(context.Background(),
		mediaMsg("Ba file anh cần:", "/tmp/a.pdf", "/tmp/b.xlsx", "/tmp/c.mp4"))
	for _, want := range []string{"• a.pdf: https://drive.example/a.pdf",
		"• b.xlsx: https://drive.example/b.xlsx", "• c.mp4: https://drive.example/c.mp4"} {
		if !strings.Contains(got.Content, want) {
			t.Errorf("missing %q in:\n%s", want, got.Content)
		}
	}
	if i, j := strings.Index(got.Content, "a.pdf"), strings.Index(got.Content, "c.mp4"); i > j {
		t.Error("links are not in the order the files were attached")
	}
}

func TestAttachMediaLinksNeverBlocksTheMessage(t *testing.T) {
	m := NewManager(nil)

	// An upload failure must leave the message untouched.
	m.SetMediaLinker(func(context.Context, string, string) (string, error) {
		return "", errors.New("drive is down")
	})
	in := mediaMsg("Em gửi file.", "/tmp/a.pdf")
	if got := m.attachMediaLinks(context.Background(), in); got.Content != in.Content || len(got.Media) != 1 {
		t.Errorf("a failed upload changed the message: %+v", got)
	}

	// So must a linker that declines this file.
	m.SetMediaLinker(func(context.Context, string, string) (string, error) { return "", nil })
	if got := m.attachMediaLinks(context.Background(), in); got.Content != in.Content {
		t.Errorf("an empty link changed the message: %q", got.Content)
	}

	// And no linker at all.
	m.SetMediaLinker(nil)
	if got := m.attachMediaLinks(context.Background(), in); got.Content != in.Content {
		t.Errorf("content changed with the feature off: %q", got.Content)
	}
}

func TestAttachMediaLinksSkipsRemoteAndEmptyPaths(t *testing.T) {
	m := NewManager(nil)
	calls := 0
	m.SetMediaLinker(func(_ context.Context, path, name string) (string, error) {
		calls++
		return "https://drive.example/" + name, nil
	})
	msg := mediaMsg("x", "https://cdn.example/already-online.jpg", "")
	got := m.attachMediaLinks(context.Background(), msg)
	if calls != 0 {
		t.Errorf("uploaded %d files that were not local", calls)
	}
	if got.Content != "x" {
		t.Errorf("content = %q", got.Content)
	}

	// A text-only message is untouched.
	if got := m.attachMediaLinks(context.Background(), bus.OutboundMessage{Content: "chào anh"}); got.Content != "chào anh" {
		t.Errorf("text-only message changed: %q", got.Content)
	}
}

func TestAttachMediaLinksOnMediaOnlyMessage(t *testing.T) {
	m := NewManager(nil)
	m.SetMediaLinker(func(_ context.Context, _, name string) (string, error) {
		return "https://drive.example/" + name, nil
	})
	got := m.attachMediaLinks(context.Background(), mediaMsg("", "/tmp/a.pdf"))
	if got.Content != "📎 Link tải lại file: https://drive.example/a.pdf" {
		t.Errorf("content = %q", got.Content)
	}
}
