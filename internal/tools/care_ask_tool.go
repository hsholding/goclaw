package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/careask"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// CareAskToolName is the switch and the controls of the "Hỏi thăm khách"
// game (package careask).
const CareAskToolName = "care_ask"

// CareAskDeps are the collaborators wired in at gateway start-up.
type CareAskDeps struct {
	Game   *careask.Game
	Groups func(ctx context.Context, channel string) ([]GroupRef, error)
}

// CareAskTool switches the game on and off for a group, lets the owner try
// a round and see the day, and lets a salesperson ask the leaders for help
// with the customer they were asked about.
//
// Switching, trying and the day's table are the owner's: the game speaks in
// a group unprompted and talks about customers there. Who may do that is
// decided here, not by the model.
type CareAskTool struct {
	deps CareAskDeps
}

func NewCareAskTool(deps CareAskDeps) *CareAskTool { return &CareAskTool{deps: deps} }

func (t *CareAskTool) Name() string { return CareAskToolName }

func (t *CareAskTool) Description() string {
	return "The \"Hỏi thăm khách\" game in a group chat: every 15 minutes from 08:00 to 22:00 the bot tags one salesperson in turn and asks " +
		"about one of their customers in Ant CRM (longest without an update first); +3 points for an answer within 15 minutes, a private " +
		"reminder and -2 after that, +1 for a late answer; top 3 praised in the group in the evening, full table privately to the managers. " +
		"It never takes a customer away or adds anybody to one. " +
		"on/off/status/list/try/today are OWNER ONLY (\"bật hỏi thăm khách\", \"tắt hỏi thăm khách nhóm X\", \"hỏi thử một lượt\", \"hôm nay game sao rồi\"). " +
		"help is for the salesperson who was asked: pass their request for help with that customer to the leaders privately."
}

func (t *CareAskTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{"on", "off", "status", "list", "try", "today", "help"},
				"description": "on / off: switch the game for one group. status: is it on there. list: every group it is on in. " +
					"try: play one round NOW in that group (the system picks the person and the customer and posts the question with a real tag; " +
					"never write that question yourself). today: the group's rounds and points so far today. " +
					"help: the salesperson asked about a customer needs help with it; the leaders are told privately.",
			},
			"group": map[string]any{
				"type":        "string",
				"description": "The group, by name. Leave empty when the owner is speaking IN the group they mean. Required in a private chat.",
			},
			"person": map[string]any{
				"type":        "string",
				"description": "try only, optional: who to ask (HS code or name) instead of the next in turn.",
			},
			"customer": map[string]any{
				"type":        "string",
				"description": "help only: the customer number from the question (\"#1087\" → \"1087\").",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "help only: what help is needed, in the salesperson's words.",
			},
		},
		"required": []string{"action"},
	}
}

func (t *CareAskTool) Execute(ctx context.Context, args map[string]any) *Result {
	g := t.deps.Game
	if g == nil || g.Switch == nil {
		return ErrorResult(CareAskToolName + ": not available on this gateway")
	}
	action := strings.ToLower(strings.TrimSpace(asString(args["action"])))
	if action == "help" {
		return t.help(ctx, args)
	}
	caller := store.VerifiedPersonFromContext(ctx)
	if caller == nil || caller.UserID == "" || !isGrantLevel(caller.Level) {
		who := "an unverified sender"
		if caller != nil && caller.UserID != "" {
			who = caller.UserID
		}
		slog.Warn("security.care_ask.denied", "caller", who, "action", action, "chat", ToolChatIDFromCtx(ctx))
		return ErrorResult("Only the owner can switch \"Hỏi thăm khách\" on or off, try it, or see the day's table. " +
			"Tell the person exactly that, kindly. Nothing was changed. Do not retry.")
	}
	if action == "list" {
		return t.list(ctx)
	}
	switch action {
	case "on", "off", "status", "try", "today":
	default:
		return ErrorResult("unknown action — use on, off, status, list, try, today or help")
	}
	grp, errRes := groupTarget(ctx, asString(args["group"]), t.deps.Groups)
	if errRes != nil {
		return errRes
	}
	on := g.Switch.Enabled(ctx, grp.Channel, grp.ChatID)
	switch action {
	case "status":
		return askResult(map[string]any{"group": grp.Name, "on": on})
	case "try":
		if !on {
			return ErrorResult(fmt.Sprintf("\"Hỏi thăm khách\" is off in %s. Ask the owner whether to switch it on first. Nothing was sent.", askLabel(grp)))
		}
		return t.try(ctx, grp, asString(args["person"]))
	case "today":
		return t.today(ctx, grp)
	}

	want := action == "on"
	if want && g.Roster != nil {
		roster, err := g.Roster(ctx, grp)
		if err != nil {
			return ErrorResult("The group's members could not be read just now, so the game was not switched on: " + err.Error())
		}
		if len(roster.Outsiders) > 0 {
			return ErrorResult(fmt.Sprintf("Not switched on: %s has people from outside the company (%s), and the game talks about customers there. "+
				"Tell the owner exactly that.", askLabel(grp), strings.Join(roster.Outsiders, ", ")))
		}
		if len(roster.Members) == 0 {
			return ErrorResult(fmt.Sprintf("Not switched on: nobody in %s is a member of staff the bot can tag (people must be in the company "+
				"directory with their Zalo account linked). Tell the owner exactly that.", askLabel(grp)))
		}
	}
	grp.By, grp.Since = caller.UserID, time.Now()
	changed, err := g.Switch.Set(ctx, grp, want)
	if err != nil {
		return ErrorResult("The switch could not be saved, so nothing changed: " + err.Error())
	}
	slog.Info("care_ask: switched", "group", grp.Name, "chat", grp.ChatID, "on", want, "changed", changed, "by", caller.UserID)
	resp := map[string]any{"group": grp.Name, "on": want, "changed": changed}
	switch {
	case !changed:
		resp["note"] = "It was already that way. Say so."
	case want:
		resp["what_happens_now"] = "Từ lượt 15 phút kế tiếp (08:00–22:00), bot tag lần lượt từng bạn sale trong nhóm đang giữ khách và hỏi thăm một khách của bạn đó, " +
			"ưu tiên khách lâu chưa cập nhật. Trả lời trong 15 phút được +3 điểm; quá 15 phút bot nhắn riêng một lần và trừ 2 điểm, trả lời muộn vẫn được +1. " +
			"22:05 bot khen top 3 trong nhóm và gửi bảng đầy đủ riêng cho anh, anh Pháp, chị Mai. Nói ngắn gọn cho chủ biết; muốn tắt chỉ cần nhắn \"tắt hỏi thăm khách\"."
	default:
		resp["what_happens_now"] = "Bot sẽ không hỏi thăm khách trong nhóm này nữa. Câu hỏi đang chờ (nếu có) vẫn được nhận trả lời."
	}
	return askResult(resp)
}

func askResult(v map[string]any) *Result {
	out, _ := json.Marshal(v)
	return SilentResult(string(out))
}

func askLabel(g motivation.Group) string {
	if g.Name != "" {
		return "nhóm " + g.Name
	}
	return "this group"
}

func (t *CareAskTool) list(ctx context.Context) *Result {
	groups, err := t.deps.Game.Switch.List(ctx)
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
	return askResult(resp)
}

// try plays one round now, by the same path the schedule uses, so what the
// owner sees is the real thing.
func (t *CareAskTool) try(ctx context.Context, grp motivation.Group, person string) *Result {
	now := time.Now().In(t.deps.Game.Zone).Format("15:04")
	r, err := t.deps.Game.Ask(context.WithoutCancel(ctx), grp, now, strings.TrimSpace(person))
	// The question only ever comes from the system: a model that cannot
	// get one sent must not write its own.
	const never = " Never offer to tag or ask anybody yourself instead."
	switch {
	case errors.Is(err, careask.ErrOutsiders):
		return ErrorResult(fmt.Sprintf("Nothing was sent: %s has people from outside the company, so the game does not run there. Say exactly that."+never, askLabel(grp)))
	case errors.Is(err, careask.ErrNoCustomer):
		return ErrorResult("Nothing was sent: that person has no customer to ask about (none open in the CRM). Say exactly that." + never)
	case errors.Is(err, careask.ErrNobody):
		return ErrorResult("Nothing was sent: " + err.Error() + ". Nobody in the group can be asked right now (staff holding customers, linked in the directory). Say exactly that." + never)
	case err != nil:
		return ErrorResult("Nothing was sent: " + err.Error() + "." + never)
	}
	return askResult(map[string]any{
		"sent": true, "group": grp.Name, "asked": r.Name, "customer": strings.TrimSpace(fmt.Sprintf("#%d %s", r.CustomerNo, r.Short)),
		"note": "Hệ thống ĐÃ gửi câu hỏi vào nhóm, có tag thật. Báo chủ đúng tên người được hỏi ở trên. KHÔNG tự gửi thêm tin nào vào nhóm.",
	})
}

// today is the group's day so far. In the group itself only the leaders
// and the count are given: the full table is for a private chat.
func (t *CareAskTool) today(ctx context.Context, grp motivation.Group) *Result {
	rounds, err := t.deps.Game.Today(ctx, grp)
	if err != nil {
		return ErrorResult("The day could not be read: " + err.Error())
	}
	people := careask.Tally(rounds)
	answered := 0
	for _, r := range rounds {
		if r.AnsweredAt != nil {
			answered++
		}
	}
	resp := map[string]any{"group": grp.Name, "asked": len(rounds), "answered": answered}
	if ToolPeerKindFromCtx(ctx) == "group" {
		var top []map[string]any
		for _, p := range people {
			if p.Points <= 0 || len(top) == 3 {
				break
			}
			top = append(top, map[string]any{"name": p.Name, "points": p.Points})
		}
		resp["top"] = top
		resp["note"] = "Trong nhóm chỉ nêu top 3 và số lượt đã trả lời. Bảng đầy đủ: mời chủ nhắn riêng."
		return askResult(resp)
	}
	var rows []map[string]any
	for _, r := range rounds {
		status := "đúng giờ"
		switch {
		case r.AnsweredAt == nil && r.RemindedAt == nil:
			status = "đang chờ trả lời"
		case r.AnsweredAt == nil:
			status = "chưa trả lời (đã nhắc riêng)"
		case r.Late:
			status = "trả lời muộn"
		}
		rows = append(rows, map[string]any{
			"at": r.AskedAt.In(t.deps.Game.Zone).Format("15:04"), "person": r.Name,
			"customer": strings.TrimSpace(fmt.Sprintf("#%d %s", r.CustomerNo, r.CustomerName)), "stage": r.Stage,
			"status": status, "points": r.Points,
		})
	}
	resp["people"] = people
	resp["rounds"] = rows
	return askResult(resp)
}

// help passes a salesperson's request for help to the leaders. Only for
// the customer they were asked about today.
func (t *CareAskTool) help(ctx context.Context, args map[string]any) *Result {
	if err := store.CheckInternalStaff(ctx); err != nil {
		return ErrorResult("only the company's own staff can use this. Do not retry.")
	}
	caller := store.VerifiedPersonFromContext(ctx)
	if caller == nil || caller.UserID == "" {
		return ErrorResult("the person asking is not linked in the directory, so the request cannot be passed on. Say so.")
	}
	no := 0
	if digits := strings.Trim(strings.TrimSpace(asString(args["customer"])), "#"); digits != "" {
		n, err := strconv.Atoi(digits)
		if err != nil {
			return ErrorResult("customer must be the customer's number, digits only")
		}
		no = n
	}
	r, sent, err := t.deps.Game.Help(ctx, caller.UserID, no, asString(args["text"]))
	if err != nil {
		return ErrorResult("The request was not passed on: " + err.Error() + ". Say so plainly; do not claim the leaders were told.")
	}
	return askResult(map[string]any{
		"passed_on": true, "customer": strings.TrimSpace(fmt.Sprintf("#%d %s", r.CustomerNo, r.Short)), "leaders_told": len(sent),
		"note": "Đã nhắn riêng trưởng nhóm. Nói với người hỏi là em đã báo trưởng nhóm, không nêu tên khách đầy đủ trong nhóm.",
	})
}
