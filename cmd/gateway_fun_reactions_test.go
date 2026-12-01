package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/funreact"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type funKV map[string]string

func (m funKV) Get(_ context.Context, k string) (string, error) { return m[k], nil }
func (m funKV) Set(_ context.Context, k, v string) error        { m[k] = v; return nil }

func TestFunCommandSwitchesAGroup(t *testing.T) {
	st := funreact.NewStore(funKV{})
	funreact.Setup(st, nil, "")
	defer funreact.Setup(nil, nil, "")

	ctx := context.Background()
	deps := &ConsumerDeps{}
	owner := &store.VerifiedPerson{UserID: "HS0001"}
	vi := i18n.LocaleVI
	inGroup := bus.InboundMessage{Channel: "zl", ChatID: "g1", PeerKind: "group",
		Metadata: map[string]string{"chat_title": "HS - Tám - Đặt Đồ Ăn Chung 🐷"}}
	direct := bus.InboundMessage{Channel: "zl", ChatID: "u1", PeerKind: "direct"}

	got := runFunCommand(ctx, deps, vi, inGroup, owner, "bat nhiều")
	if !strings.Contains(got, "Đã bật chế độ vui cho nhóm HS - Tám") || !strings.Contains(got, "mức nhiều") {
		t.Fatalf("turn on: %q", got)
	}
	if g, ok := st.Get(ctx, "zl", "g1"); !ok || g.Level != funreact.LevelHigh || g.By != "HS0001" {
		t.Fatalf("stored %+v %v", g, ok)
	}
	if got := runFunCommand(ctx, deps, vi, inGroup, owner, ""); !strings.Contains(got, "đang bật chế độ vui, mức nhiều") {
		t.Errorf("status: %q", got)
	}
	if got := runFunCommand(ctx, deps, vi, inGroup, owner, "bat"); !strings.Contains(got, "sẵn rồi, mức nhiều") {
		t.Errorf("on again without a level kept nothing: %q", got)
	}
	if got := runFunCommand(ctx, deps, vi, direct, owner, ""); !strings.Contains(got, "HS - Tám - Đặt Đồ Ăn Chung 🐷 — mức nhiều") {
		t.Errorf("list: %q", got)
	}
	// From a direct chat, by part of the name, accents optional.
	if got := runFunCommand(ctx, deps, vi, direct, owner, "tat tam dat do an"); !strings.Contains(got, "Đã tắt chế độ vui cho nhóm HS - Tám") {
		t.Errorf("turn off by name: %q", got)
	}
	if _, ok := st.Get(ctx, "zl", "g1"); ok {
		t.Error("still on")
	}
	if got := runFunCommand(ctx, deps, vi, direct, owner, "bat"); !strings.Contains(got, "Cách dùng /vui") {
		t.Errorf("on with no group from a direct chat: %q", got)
	}
	if got := runFunCommand(ctx, deps, vi, inGroup, owner, "lung tung"); !strings.Contains(got, "Cách dùng /vui") {
		t.Errorf("unknown word: %q", got)
	}
}
