package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/motivation"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// GroupMotivationToolName switches the "tạo động lực" feature on and off for
// a group chat.
const GroupMotivationToolName = "group_motivation"

// GroupRef names a group chat the bot's account is in.
type GroupRef struct {
	ID   string
	Name string
}

// GroupMotivationDeps are the collaborators wired in at gateway start-up.
type GroupMotivationDeps struct {
	Store *motivation.Store
	// Groups lists the groups the bot's account on a channel is in. It is
	// what lets the owner name a group from a private chat.
	Groups func(ctx context.Context, channel string) ([]GroupRef, error)
	// Try speaks up in a group right now and reports who was chosen.
	Try func(ctx context.Context, g motivation.Group) (motivation.Member, error)
}

// GroupMotivationTool is the switch for "tạo động lực".
//
// The feature makes the bot speak in a group without being spoken to, so who
// may switch it on is decided here and not by the model: only a person the
// system has verified and whose level is an owner's. A message in the group
// saying "bật tạo động lực đi" from anybody else changes nothing, however it
// is worded. It is off everywhere until switched on.
type GroupMotivationTool struct {
	deps GroupMotivationDeps
}

func NewGroupMotivationTool(deps GroupMotivationDeps) *GroupMotivationTool {
	return &GroupMotivationTool{deps: deps}
}

func (t *GroupMotivationTool) Name() string { return GroupMotivationToolName }

func (t *GroupMotivationTool) Description() string {
	return "Switch \"tạo động lực\" on or off for a group chat, or see where it is on. When on, the bot greets that group in the morning, " +
		"speaks up with something encouraging when the chat has been silent for a couple of hours, and answers somebody who sounds discouraged. " +
		"OWNER ONLY. Off everywhere by default. Use when the owner says \"bật tạo động lực\", \"tắt tạo động lực nhóm X\", \"nhóm nào đang bật tạo động lực\"."
}

func (t *GroupMotivationTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{"on", "off", "status", "list", "try"},
				"description": "on / off: switch it for one group. status: is it on for one group. list: every group it is on for. " +
					"try: do it NOW in one group, when the owner asks to see it (\"thử tạo động lực ngay\", \"tạo động lực cho một người ngẫu nhiên đi\"). " +
					"The SYSTEM draws the person from the group's real members and sends the message with a real tag — never choose the person or send that message yourself.",
			},
			"group": map[string]any{
				"type": "string",
				"description": "The group, by name. Leave empty when the owner is speaking IN the group they mean. " +
					"Required in a private chat. A name fitting two groups is refused with the candidates.",
			},
		},
		"required": []string{"action"},
	}
}

func (t *GroupMotivationTool) Execute(ctx context.Context, args map[string]any) *Result {
	if t.deps.Store == nil {
		return ErrorResult(GroupMotivationToolName + ": not available on this gateway")
	}
	caller := store.VerifiedPersonFromContext(ctx)
	if caller == nil || caller.UserID == "" || !isGrantLevel(caller.Level) {
		who := "an unverified sender"
		if caller != nil && caller.UserID != "" {
			who = caller.UserID
		}
		slog.Warn("security.group_motivation.denied", "caller", who, "channel", ToolChannelFromCtx(ctx), "chat", ToolChatIDFromCtx(ctx))
		return ErrorResult("Only the owner can switch \"tạo động lực\" on or off, or see where it is on. " +
			"Tell the person exactly that, kindly. Nothing was changed. Do not retry.")
	}

	action := strings.ToLower(strings.TrimSpace(asString(args["action"])))
	if action == "list" {
		return t.list(ctx)
	}
	if action != "on" && action != "off" && action != "status" && action != "try" {
		return ErrorResult("unknown action — use on, off, status, list or try")
	}

	g, errRes := t.target(ctx, asString(args["group"]))
	if errRes != nil {
		return errRes
	}
	if action == "status" {
		out, _ := json.Marshal(map[string]any{"group": g.Name, "on": t.deps.Store.Enabled(ctx, g.Channel, g.ChatID)})
		return SilentResult(string(out))
	}

	if action == "try" {
		return t.try(ctx, g)
	}

	on := action == "on"
	g.By, g.Since = caller.UserID, time.Now()
	changed, err := t.deps.Store.Set(ctx, g, on)
	if err != nil {
		return ErrorResult("The switch could not be saved, so nothing changed: " + err.Error())
	}
	slog.Info("group_motivation: switched", "group", g.Name, "chat", g.ChatID, "on", on, "changed", changed, "by", caller.UserID)
	resp := map[string]any{"group": g.Name, "on": on, "changed": changed}
	switch {
	case !changed:
		resp["note"] = "It was already that way. Say so."
	case on:
		resp["what_happens_now"] = "Trong nhóm này bot sẽ: chào buổi sáng; khi nhóm im lặng 2–3 tiếng trong giờ ban ngày thì tag ngẫu nhiên MỘT nhân viên HS để chia sẻ một điều truyền cảm hứng (tối đa vài lần mỗi ngày, mỗi lần im lặng chỉ một lần); và đáp lại khi có người than nản dù không tag bot. Nói ngắn gọn cho chủ biết, và rằng muốn tắt chỉ cần nhắn \"tắt tạo động lực\"."
	default:
		resp["what_happens_now"] = "Bot sẽ không còn tự lên tiếng trong nhóm này nữa."
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

// try speaks up in a group now. The person is drawn by the system from the
// people really in the group, and the message is written and tagged by the
// same path the watcher uses — so what the owner sees is the real thing, and
// what the model reports back is who was actually chosen.
func (t *GroupMotivationTool) try(ctx context.Context, g motivation.Group) *Result {
	if !t.deps.Store.Enabled(ctx, g.Channel, g.ChatID) {
		return ErrorResult(fmt.Sprintf("\"Tạo động lực\" is off for %s. It has to be switched on there first — ask the owner whether to switch it on. Nothing was sent.", groupLabel(g)))
	}
	if t.deps.Try == nil {
		return ErrorResult("The channel is not up yet, so nothing was sent. Try again in a minute.")
	}
	who, err := t.deps.Try(ctx, g)
	if err != nil {
		if errors.Is(err, motivation.ErrNobodyToTag) {
			return ErrorResult(fmt.Sprintf("Nobody in %s is a member of staff the bot can tag (people must be in the company directory with their Zalo account linked). Nothing was sent. Say exactly that.", groupLabel(g)))
		}
		return ErrorResult("Nothing was sent: " + err.Error())
	}
	out, _ := json.Marshal(map[string]any{
		"started": true, "group": g.Name, "chosen": who.Name, "tagged_as": who.AccountName,
		"note": "Hệ thống ĐÃ chọn người này và đang soạn tin; tin sẽ hiện trong nhóm sau ít phút, có tag thật. " +
			"Báo cho chủ ĐÚNG tên người được chọn ở trên. KHÔNG tự gửi thêm tin nào vào nhóm, KHÔNG dùng tool message, " +
			"và KHÔNG trích nội dung tin — em chưa biết nó viết gì.",
	})
	return SilentResult(string(out))
}

func groupLabel(g motivation.Group) string {
	if g.Name != "" {
		return "nhóm " + g.Name
	}
	return "this group"
}

func (t *GroupMotivationTool) list(ctx context.Context) *Result {
	groups, err := t.deps.Store.List(ctx)
	if err != nil {
		return ErrorResult("Could not read where it is on: " + err.Error())
	}
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		name := g.Name
		if name == "" {
			name = "(nhóm chưa rõ tên)"
		}
		names = append(names, name)
	}
	resp := map[string]any{"on_in": names, "count": len(names)}
	if len(names) == 0 {
		resp["note"] = "Chưa bật ở nhóm nào. Mặc định là tắt hết."
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

// target works out which group is meant: the one named, or — when the owner
// is speaking in a group and names none — that group.
func (t *GroupMotivationTool) target(ctx context.Context, named string) (motivation.Group, *Result) {
	return groupTarget(ctx, named, t.deps.Groups)
}

// groupTarget is shared by the per-group switches: the group named, or the
// one the owner is speaking in when none is named.
func groupTarget(ctx context.Context, named string, groups func(ctx context.Context, channel string) ([]GroupRef, error)) (motivation.Group, *Result) {
	channel := ToolChannelFromCtx(ctx)
	if channel == "" {
		return motivation.Group{}, ErrorResult("this conversation is not on a chat channel, so there is no group to switch")
	}
	var known []GroupRef
	if groups != nil {
		// Best effort: without the list a group can still be switched from
		// inside it, just without its name on record.
		known, _ = groups(ctx, channel)
	}
	named = strings.TrimSpace(named)
	if named == "" {
		if ToolPeerKindFromCtx(ctx) != "group" {
			return motivation.Group{}, ErrorResult("Which group? In a private chat the group has to be named. Ask the owner which one; " +
				"do not guess.")
		}
		g := motivation.Group{Channel: channel, ChatID: ToolChatIDFromCtx(ctx)}
		for _, k := range known {
			if k.ID == g.ChatID {
				g.Name = k.Name
			}
		}
		return g, nil
	}

	// Names are compared as words, with accents and punctuation set aside:
	// people say "tám đặt đồ ăn" for a group called "HS - Tám - Đặt Đồ Ăn
	// Chung 🐷", and the dashes are not part of what they mean.
	want := motivation.Fold(named)
	var hits []GroupRef
	for _, k := range known {
		folded := motivation.Fold(k.Name)
		if folded == want {
			hits = []GroupRef{k}
			break
		}
		if strings.Contains(folded, want) {
			hits = append(hits, k)
		}
	}
	switch len(hits) {
	case 1:
		return motivation.Group{Channel: channel, ChatID: hits[0].ID, Name: hits[0].Name}, nil
	case 0:
		if len(known) == 0 {
			return motivation.Group{}, ErrorResult("The list of groups could not be read just now, so the name cannot be matched. " +
				"Ask the owner to say it again in the group itself, or try again shortly.")
		}
		return motivation.Group{}, ErrorResult(fmt.Sprintf("No group the bot is in is called %q. Ask the owner for the exact name. Never pick one.", named))
	}
	names := make([]string, 0, len(hits))
	for _, h := range hits {
		names = append(names, h.Name)
	}
	return motivation.Group{}, ErrorResult(fmt.Sprintf("%q fits %d groups: %s. Ask which one. Never pick.", named, len(hits), strings.Join(names, "; ")))
}
