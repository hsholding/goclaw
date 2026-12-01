package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type docKV struct{ m map[string]string }

func (k *docKV) Get(_ context.Context, key string) (string, error) { return k.m[key], nil }
func (k *docKV) Set(_ context.Context, key, v string) error        { k.m[key] = v; return nil }

func docTool(t *testing.T, probe func(context.Context, string, string) error) (*HSStudioDocTool, *kienthuc.Doc) {
	t.Helper()
	d := kienthuc.New(&docKV{m: map[string]string{}}, "HS0001", time.Local)
	if _, err := d.Seed(context.Background(), []kienthuc.Section{{Name: kienthuc.SectionFigures, Text: "- Nhận nhà: Quý I/2028."}}); err != nil {
		t.Fatal(err)
	}
	return NewHSStudioDocTool(HSStudioDocDeps{Doc: d, Probe: probe}), d
}

func news(link string) map[string]any {
	return map[string]any{
		"topic": "lai-suat", "title": "Lãi suất vay mua nhà giảm nhẹ cuối năm",
		"summary": "Nhiều ngân hàng giảm lãi suất vay mua nhà ưu đãi trong tháng này.",
		"source":  "VnExpress", "url": link, "date": time.Now().Format(time.DateOnly),
	}
}

// Only the owner's own message approves; a background run and a staff member
// cannot, and a stranger cannot even read it.
func TestOnlyTheOwnerApprovesTheHSStudioDoc(t *testing.T) {
	tool, d := docTool(t, nil)
	if res := tool.Execute(ownerCtx(), map[string]any{"action": "build"}); res.IsError {
		t.Fatalf("owner build: %s", res.ForLLM)
	}
	background := store.WithAgentID(context.Background(), uuid.New())
	stranger := store.WithSenderID(store.WithAgentID(context.Background(), uuid.New()), "z-123")
	for name, ctx := range map[string]context.Context{
		"background": background,
		"a manager":  ctxAs("HS0008", "quan-ly", "direct", "u8"),
		"a stranger": stranger,
	} {
		if res := tool.Execute(ctx, map[string]any{"action": "approve"}); !res.IsError {
			t.Errorf("%s approved", name)
		}
		if res := tool.Execute(ctx, map[string]any{"action": "set_section", "section": "Pháp lý", "text": "x"}); !res.IsError {
			t.Errorf("%s changed a section", name)
		}
	}
	if d.Served() != nil {
		t.Fatal("served without the owner")
	}
	if res := tool.Execute(stranger, map[string]any{"action": "add_news", "items": []any{news("https://vnexpress.net/a")}}); !res.IsError {
		t.Error("a stranger filed news")
	}
	if res := tool.Execute(background, map[string]any{"action": "add_news", "items": []any{news("https://vnexpress.net/a")}}); res.IsError || !strings.Contains(res.ForLLM, `"added":1`) {
		t.Fatalf("the morning run could not file news: %s", res.ForLLM)
	}
	if res := tool.Execute(ownerCtx(), map[string]any{"action": "approve"}); res.IsError || d.Served() == nil {
		t.Fatalf("owner approve: %s", res.ForLLM)
	}
}

func TestNewsWithABadLinkIsRefused(t *testing.T) {
	tool, _ := docTool(t, func(_ context.Context, link, _ string) error {
		if strings.Contains(link, "bia") {
			return errors.New("the link answered HTTP 404")
		}
		return nil
	})
	bg := store.WithAgentID(context.Background(), uuid.New())
	res := tool.Execute(bg, map[string]any{"action": "add_news", "items": []any{news("https://cafef.vn/bia"), news("https://cafef.vn/that")}})
	if res.IsError || !strings.Contains(res.ForLLM, `"added":1`) || !strings.Contains(res.ForLLM, "404") {
		t.Fatalf("result: %s", res.ForLLM)
	}
}

func TestRemoveNewsByItsNumberInTheDraft(t *testing.T) {
	tool, _ := docTool(t, nil)
	bg := store.WithAgentID(context.Background(), uuid.New())
	tool.Execute(bg, map[string]any{"action": "add_news", "items": []any{news("https://vnexpress.net/a"), news("https://cafef.vn/b")}})
	tool.Execute(ownerCtx(), map[string]any{"action": "build"})
	res := tool.Execute(ownerCtx(), map[string]any{"action": "remove_news", "number": float64(2)})
	if res.IsError || !strings.Contains(res.ForLLM, "Removed") || strings.Contains(res.ForLLM, "cafef.vn/b") {
		t.Fatalf("remove: %s", res.ForLLM)
	}
}
