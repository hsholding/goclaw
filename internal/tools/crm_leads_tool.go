package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// CRMLeadsToolName shares out fresh marketing numbers in a group chat.
const CRMLeadsToolName = "crm_leads"

// CRMLeadsDeps are wired in at gateway start-up.
type CRMLeadsDeps struct {
	Watcher *leads.Watcher
	// Leaders are the HS codes allowed to share out numbers and change a
	// group's rotation, besides the owner.
	Leaders []string
	// GroupName looks up the current group's name, for messages.
	GroupName func(ctx context.Context, channel, chatID string) string
	// Recent reads the group's last messages back from the platform.
	Recent func(ctx context.Context, channel, chatID string, n int) ([]channels.RecentMessage, error)
}

// CRMLeadsTool shares out "số nóng" — fresh marketing leads a leader posts in
// a group — to the group's salespeople, and manages who is in the rotation.
//
// Only the reading is the model's: it pulls the names, numbers and any
// salesperson the leader named out of the chat. Whose turn it is, the CRM
// hand-over, the group message with its tags, and the follow-up timers are
// all done in code (package leads).
type CRMLeadsTool struct {
	deps CRMLeadsDeps
}

func NewCRMLeadsTool(deps CRMLeadsDeps) *CRMLeadsTool { return &CRMLeadsTool{deps: deps} }

func (t *CRMLeadsTool) Name() string { return CRMLeadsToolName }

func (t *CRMLeadsTool) Description() string {
	return "Share out fresh marketing leads (\"số nóng\", \"chia số\") a leader posted in this group to the group's " +
		"salespeople, and manage the group's rotation. distribute puts every number into the CRM, hands it to " +
		"the salesperson the leader named for it or, when none was named, to whoever's turn it is, posts the " +
		"hand-out message in the group itself, and starts the follow-up (private reminder after 10 minutes " +
		"without a CRM update, the group is told 30 minutes later, evening report to the leaders). " +
		"Only leaders may use it, only in a group."
}

func (t *CRMLeadsTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{"distribute", "recent", "status", "report", "set_members", "add_member", "remove_member",
					"pause", "resume", "set_report_to"},
				"description": "distribute: hand out the numbers in `leads`. recent: read this group's last `count` messages " +
					"back from Zalo (contact cards with their phone) — use it when a leader asks you to re-check numbers given " +
					"earlier, then distribute what was not handed out. status: the rotation, whose turn is next, " +
					"today's numbers. report: the report so far, here. set_members: replace the rotation with `names`, " +
					"in that order. add_member / remove_member / pause / resume: one person, by `name`. pause takes them " +
					"out for today only unless `until_resumed` is true. on_duty: \"today only A, B, C\" — `names` take numbers " +
					"today, everyone else in the rotation sits out today, and a name not yet in it is added. set_report_to: who " +
					"gets the evening report (`names`). Works in the group, or privately with a leader (the group's rotation " +
					"is used and the hand-out is posted in the group).",
			},
			"leads": map[string]any{
				"type": "array",
				"description": "For distribute: every number the leader gave since the last hand-out, in the order given. " +
					"Read them only from the leader's own messages.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":  map[string]any{"type": "string", "description": "The customer's name as the leader wrote it."},
						"phone": map[string]any{"type": "string", "description": "The customer's phone number."},
						"sale": map[string]any{"type": "string", "description": "The salesperson the leader named or tagged " +
							"for THIS number, exactly as written (e.g. the tagged Zalo name). Leave empty when none was named: " +
							"the rotation decides. Never fill it in yourself."},
						"note": map[string]any{"type": "string", "description": "Anything else the leader wrote about the " +
							"customer (need, budget, what they asked). Not the phone number."},
						"gender":  map[string]any{"type": "string", "description": "The leader's \"Gender:\" line as written (Nam / Nữ), if any."},
						"address": map[string]any{"type": "string", "description": "The leader's \"Address:\" line as written, if any."},
					},
					"required": []string{"phone"},
				},
			},
			"name":          map[string]any{"type": "string", "description": "For add_member, remove_member, pause, resume."},
			"names":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "For set_members and set_report_to."},
			"until_resumed": map[string]any{"type": "boolean", "description": "For pause: out until resumed, not just today."},
			"group": map[string]any{"type": "string", "description": "In a private chat: the group whose rotation is meant, by " +
				"name. Leave empty when there is only one."},
			"count": map[string]any{"type": "integer", "description": "For recent: how many messages, newest last (default 40, at most 100)."},
		},
		"required": []string{"action"},
	}
}

func (t *CRMLeadsTool) leader(p *store.VerifiedPerson) bool {
	if p == nil || p.UserID == "" {
		return false
	}
	if isGrantLevel(p.Level) {
		return true
	}
	for _, c := range t.deps.Leaders {
		if strings.EqualFold(strings.TrimSpace(c), p.UserID) {
			return true
		}
	}
	return false
}

func (t *CRMLeadsTool) Execute(ctx context.Context, args map[string]any) *Result {
	w := t.deps.Watcher
	if w == nil || w.Store == nil {
		return ErrorResult(CRMLeadsToolName + ": not available on this gateway")
	}
	caller := store.VerifiedPersonFromContext(ctx)
	if !t.leader(caller) {
		who := ""
		if caller != nil {
			who = caller.UserID
		}
		slog.Warn("security.crm_leads.denied", "caller", who, "chat", ToolChatIDFromCtx(ctx))
		return ErrorResult("only the owner and the leaders named for this may share out numbers or change the rotation. " +
			"Tell the person plainly that a leader has to ask; do not retry.")
	}
	channel, chatID := ToolChannelFromCtx(ctx), ToolChatIDFromCtx(ctx)
	if channel == "" || chatID == "" {
		return ErrorResult("no current chat in context")
	}
	action := strings.TrimSpace(strings.ToLower(asString(args["action"])))
	inGroup := ToolPeerKindFromCtx(ctx) == "group"
	if !inGroup {
		// A leader often forwards the numbers to the bot privately. They are
		// still shared out in, and announced to, the group they belong to.
		if action == "set_members" {
			return ErrorResult("a new rotation is set up in its group — ask there")
		}
		g, err := t.pickGroup(ctx, w, channel, asString(args["group"]))
		if err != nil {
			if action == "distribute" {
				return distributeRefused(err.Error())
			}
			return ErrorResult(err.Error())
		}
		chatID = g.ChatID
	}

	switch action {
	case "distribute":
		return t.distribute(ctx, w, caller, channel, chatID, args)
	case "recent":
		return t.recent(ctx, channel, chatID, args)
	case "status":
		return t.status(ctx, w, channel, chatID)
	case "report":
		return t.report(ctx, w, channel, chatID)
	case "set_members", "add_member", "remove_member", "pause", "resume", "set_report_to", "on_duty":
		return t.edit(ctx, w, caller, channel, chatID, action, args)
	}
	return ErrorResult("unknown action — use distribute, recent, status, report, on_duty, set_members, add_member, remove_member, pause, resume or set_report_to")
}

// pickGroup finds the group a leader means when they write privately: the
// one named, or the only one there is.
func (t *CRMLeadsTool) pickGroup(ctx context.Context, w *leads.Watcher, channel, named string) (*leads.Group, error) {
	all, err := w.Store.Groups(ctx)
	if err != nil {
		return nil, err
	}
	var groups []leads.Group
	for _, g := range all {
		if g.Channel == channel {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		return nil, fmt.Errorf("no group has a rotation yet; numbers are shared out in a group that has one")
	}
	if q := leads.Fold(named); q != "" {
		var hit []leads.Group
		for _, g := range groups {
			if strings.Contains(leads.Fold(g.Name), q) {
				hit = append(hit, g)
			}
		}
		if len(hit) == 1 {
			return &hit[0], nil
		}
		groups = hit
		if len(groups) == 0 {
			return nil, fmt.Errorf("no group with a rotation is called %q", named)
		}
	} else if len(groups) == 1 {
		return &groups[0], nil
	}
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.Name)
	}
	return nil, fmt.Errorf("several groups share out numbers (%s): ask the leader which group, then call again with it as `group`", strings.Join(names, ", "))
}

// noHandoutByHand ends every refusal of a hand-out. On 27/11/2026 the bot
// met "several groups share out numbers", entered the customer and assigned
// them with crm_customers instead of asking — so the number was never
// followed up at 10 and 30 minutes nor counted in the evening report.
const noHandoutByHand = " Until this is sorted out, hand out NOTHING — not with crm_customers either (enter_by_phone, assign): " +
	"a number given out by hand gets no 10- and 30-minute follow-up and is left out of the evening report. " +
	"Tell the leader what is missing and wait for their answer."

func distributeRefused(msg string) *Result { return ErrorResult(msg + noHandoutByHand) }

func (t *CRMLeadsTool) distribute(ctx context.Context, w *leads.Watcher, caller *store.VerifiedPerson, channel, chatID string, args map[string]any) *Result {
	var list []leads.Lead
	raw, _ := json.Marshal(args["leads"])
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
		return distributeRefused("`leads` must list the numbers: [{name, phone, sale?, note?}, …].")
	}
	o := leads.Order{
		Channel: channel,
		ChatID:  chatID,
		ByCode:  caller.UserID,
		ByName:  caller.DisplayName,
	}
	if t.deps.GroupName != nil {
		o.GroupName = t.deps.GroupName(ctx, channel, chatID)
	}
	o.Leads = list
	outs, posted, err := w.Distribute(ctx, o)
	if errors.Is(err, leads.ErrNoGroup) {
		return distributeRefused("this group has no rotation yet. A leader sets it up first with set_members " +
			"(the salespeople, in order). Ask who should be in it.")
	}
	if err != nil && len(outs) == 0 {
		return distributeRefused("nothing was handed out: " + err.Error() + ".")
	}
	var handed int
	var notes []string
	for _, out := range outs {
		if out.Handed() {
			handed++
			continue
		}
		if out.Detail != "" {
			notes = append(notes, fmt.Sprintf("%s (%s): %s", out.Lead.Name, out.Lead.Phone, out.Detail))
		}
	}
	resp := map[string]any{
		"handed_out": handed,
		"numbers":    len(outs),
		"posted":     posted,
	}
	if len(notes) > 0 {
		resp["not_handed_out"] = notes
	}
	if err != nil {
		// The hand-overs are done; only the group message failed.
		resp["warning"] = err.Error()
		resp["reply"] = "The CRM hand-overs are done but the group message did not go out. " +
			"Post the text in `posted` as your reply, unchanged."
		out, _ := json.Marshal(resp)
		return NewResult(string(out))
	}
	if ToolPeerKindFromCtx(ctx) == "group" {
		resp["reply"] = "The hand-out message is already posted in the group; do not repeat or summarise it. " +
			"If every number the leader gave was in `leads`, reply with exactly NO_REPLY. If you left any out " +
			"(a contact card without a phone, a number you could not read), reply with one short message naming " +
			"them and asking the leader for the phone as text."
	} else {
		resp["group"] = o.GroupName
		resp["reply"] = "The hand-out is posted in the group named in `group`, with every salesperson tagged. Tell the " +
			"leader in ONE short line that it is done there and how many numbers went out; do not list them again. " +
			"Name any number you left out and ask for its phone as text."
	}
	out, _ := json.Marshal(resp)
	return NewResult(string(out))
}

func (t *CRMLeadsTool) status(ctx context.Context, w *leads.Watcher, channel, chatID string) *Result {
	g, err := w.Store.Group(ctx, channel, chatID)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if g == nil {
		return ErrorResult("this group has no rotation set up")
	}
	now := time.Now().In(w.Zone)
	date := now.Format("2006-01-02")
	next, ok := g.Next(date)
	counts := map[string]int{}
	if list, err := w.Store.Assignments(ctx); err == nil {
		for _, a := range list {
			if a.ChatID == chatID && a.At.In(w.Zone).Format("2006-01-02") == date {
				counts[a.SaleUserID]++
			}
		}
	}
	members := make([]map[string]any, 0, len(g.Members))
	for _, m := range g.Members {
		row := map[string]any{"name": m.Name, "numbers_today": counts[m.UserID]}
		switch {
		case m.Paused:
			row["off"] = "until resumed"
		case m.PausedOn == date:
			row["off"] = "today"
		}
		members = append(members, row)
	}
	resp := map[string]any{"rotation": members}
	if ok {
		resp["next"] = next.Name
	} else {
		resp["next"] = nil
	}
	var reportTo []string
	if roster, err := w.Roster(ctx, *g); err == nil {
		for _, code := range g.ReportTo {
			if p, ok := roster.ByCode(code); ok {
				reportTo = append(reportTo, p.Name)
			}
		}
	}
	resp["report_to"] = reportTo
	resp["report_at"] = fmt.Sprintf("%02d:%02d", w.ReportAt/60, w.ReportAt%60)
	out, _ := json.Marshal(resp)
	return NewResult(string(out))
}

func (t *CRMLeadsTool) report(ctx context.Context, w *leads.Watcher, channel, chatID string) *Result {
	g, err := w.Store.Group(ctx, channel, chatID)
	if err != nil || g == nil {
		return ErrorResult("this group has no rotation set up")
	}
	now := time.Now()
	_, to := w.ReportWindow(now)
	text, err := w.Report(ctx, *g, to, now)
	if err != nil {
		return ErrorResult(err.Error())
	}
	out, _ := json.Marshal(map[string]any{
		"report": text,
		"reply":  "Post the report as your reply, unchanged.",
	})
	return NewResult(string(out))
}

func (t *CRMLeadsTool) edit(ctx context.Context, w *leads.Watcher, caller *store.VerifiedPerson, channel, chatID, action string, args map[string]any) *Result {
	g, err := w.Store.Group(ctx, channel, chatID)
	if err != nil {
		return ErrorResult(err.Error())
	}
	probe := leads.Group{Channel: channel, ChatID: chatID}
	if g != nil {
		probe = *g
	}
	roster, err := w.Roster(ctx, probe)
	if err != nil {
		return ErrorResult("cannot read the staff list: " + err.Error())
	}
	var names []string
	if raw, ok := args["names"].([]any); ok {
		for _, n := range raw {
			if s := strings.TrimSpace(asString(n)); s != "" {
				names = append(names, s)
			}
		}
	}
	name := strings.TrimSpace(asString(args["name"]))
	resolve := func(said string, within *leads.Group) (leads.Person, error) { return leads.Match(said, within, roster) }

	var fn func(*leads.Group) error
	create := false
	switch action {
	case "set_members":
		if len(names) == 0 {
			return ErrorResult("`names` must list the salespeople, in the order the numbers should go round")
		}
		var members []leads.Member
		seen := map[string]bool{}
		for _, n := range names {
			p, err := resolve(n, nil)
			if err != nil {
				return ErrorResult(err.Error())
			}
			if seen[p.UserID] {
				continue
			}
			seen[p.UserID] = true
			members = append(members, leads.Member{UserID: p.UserID, Name: p.Name})
		}
		create = true
		fn = func(gg *leads.Group) error {
			gg.Members = members
			if gg.Name == "" && t.deps.GroupName != nil {
				gg.Name = t.deps.GroupName(ctx, channel, chatID)
			}
			return nil
		}
	case "add_member":
		p, err := resolve(name, nil)
		if err != nil {
			return ErrorResult(err.Error())
		}
		create = true
		fn = func(gg *leads.Group) error {
			if _, ok := gg.Member(p.UserID); ok {
				return fmt.Errorf("%s is already in the rotation", p.Name)
			}
			gg.Members = append(gg.Members, leads.Member{UserID: p.UserID, Name: p.Name})
			if gg.Name == "" && t.deps.GroupName != nil {
				gg.Name = t.deps.GroupName(ctx, channel, chatID)
			}
			return nil
		}
	case "on_duty":
		if len(names) == 0 {
			return ErrorResult("`names` must list who takes numbers today")
		}
		if g == nil {
			return ErrorResult("this group has no rotation set up")
		}
		var people []leads.Person
		seen := map[string]bool{}
		for _, n := range names {
			p, err := resolve(n, g)
			if err != nil {
				return ErrorResult(err.Error())
			}
			if !seen[p.UserID] {
				seen[p.UserID] = true
				people = append(people, p)
			}
		}
		today := time.Now().In(w.Zone).Format("2006-01-02")
		fn = func(gg *leads.Group) error {
			for _, p := range people {
				if _, ok := gg.Member(p.UserID); !ok {
					gg.Members = append(gg.Members, leads.Member{UserID: p.UserID, Name: p.Name})
				}
			}
			for i := range gg.Members {
				if seen[gg.Members[i].UserID] {
					gg.Members[i].Paused = false
					gg.Members[i].PausedOn = ""
				} else if !gg.Members[i].Paused {
					gg.Members[i].PausedOn = today
				}
			}
			return nil
		}
	case "remove_member", "pause", "resume":
		if g == nil {
			return ErrorResult("this group has no rotation set up")
		}
		p, err := resolve(name, g)
		if err != nil {
			return ErrorResult(err.Error())
		}
		if _, ok := g.Member(p.UserID); !ok {
			return ErrorResult(p.Name + " is not in this group's rotation")
		}
		today := time.Now().In(w.Zone).Format("2006-01-02")
		whole := asBool(args["until_resumed"])
		fn = func(gg *leads.Group) error {
			for i := range gg.Members {
				if gg.Members[i].UserID != p.UserID {
					continue
				}
				switch action {
				case "remove_member":
					gg.Members = append(gg.Members[:i], gg.Members[i+1:]...)
				case "pause":
					if whole {
						gg.Members[i].Paused = true
					} else {
						gg.Members[i].PausedOn = today
					}
				case "resume":
					gg.Members[i].Paused = false
					gg.Members[i].PausedOn = ""
				}
				return nil
			}
			return nil
		}
	case "set_report_to":
		if len(names) == 0 {
			return ErrorResult("`names` must list who gets the evening report")
		}
		var codes []string
		for _, n := range names {
			p, err := resolve(n, nil)
			if err != nil {
				return ErrorResult(err.Error())
			}
			if p.Code == "" {
				return ErrorResult(p.Name + " has no account the bot can write to yet, so cannot receive the report")
			}
			codes = append(codes, p.Code)
		}
		create = true
		fn = func(gg *leads.Group) error {
			gg.ReportTo = codes
			return nil
		}
	}
	updated, err := w.Store.EditGroup(ctx, channel, chatID, create, func(gg *leads.Group) error {
		if err := fn(gg); err != nil {
			return err
		}
		gg.UpdatedBy = caller.UserID
		return nil
	})
	if err != nil {
		return ErrorResult(err.Error())
	}
	slog.Info("crm_leads.rotation_changed", "by", caller.UserID, "chat", chatID, "action", action, "members", len(updated.Members))
	return t.status(ctx, w, channel, chatID)
}

func (t *CRMLeadsTool) recent(ctx context.Context, channel, chatID string, args map[string]any) *Result {
	if t.deps.Recent == nil {
		return ErrorResult("reading the group's history is not available here")
	}
	n := 40
	if v, ok := args["count"].(float64); ok && v > 0 {
		n = int(v)
	}
	msgs, err := t.deps.Recent(ctx, channel, chatID, n)
	if err != nil {
		return ErrorResult("could not read the group's history: " + err.Error())
	}
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		lines = append(lines, m.At.In(antcrm.Zone).Format("15:04 02/01")+" "+m.Sender+": "+m.Text)
	}
	out, _ := json.Marshal(map[string]any{
		"messages": lines,
		"how": "Oldest first. Find every number the leader gave — text with a phone, or [Danh thiếp Zalo: name · SĐT …] — " +
			"and the \"Giao X\" that follows each. Pass them all to distribute: numbers already handed out or already " +
			"in the CRM are recognised there and not handed out twice. Never read phone numbers out in the group.",
	})
	return NewResult(string(out))
}
