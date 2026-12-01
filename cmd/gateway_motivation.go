package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// MotivationEnv turns the "tạo động lực" feature on for this gateway. With
// it on, the feature is still off in every group until the owner switches a
// group on in chat; this is only whether the switch exists at all.
const MotivationEnv = "GOCLAW_MOTIVATION"

// masterKV pins the system config store to the master tenant. The switch is
// read from three places — a tool call, the channel, a background loop —
// that do not all carry the same tenant in their context, and a switch that
// is on in one of them and off in another is worse than no switch.
type masterKV struct{ inner store.SystemConfigStore }

func (k masterKV) Get(ctx context.Context, key string) (string, error) {
	return k.inner.Get(store.WithTenantID(ctx, store.MasterTenantID), key)
}

func (k masterKV) Set(ctx context.Context, key, value string) error {
	return k.inner.Set(store.WithTenantID(ctx, store.MasterTenantID), key, value)
}

// motivationTry speaks up in a group on the owner's request. Set with the
// watcher, for the same reason as motivationGroups.
var motivationTry atomic.Pointer[func(ctx context.Context, g motivation.Group) (motivation.Member, error)]

// motivationGroups lists a channel's groups for the switch tool. It is set
// once the channel manager exists, which is after tools are registered.
var motivationGroups atomic.Pointer[func(ctx context.Context, channel string) ([]tools.GroupRef, error)]

// newMotivationStore builds the store, installs it for the channel to read,
// and returns the switch tool — or nil when the feature is not on here.
func newMotivationTool(configs store.SystemConfigStore) *tools.GroupMotivationTool {
	if !envIsTrue(MotivationEnv) || configs == nil {
		return nil
	}
	st := motivation.NewStore(masterKV{configs})
	motivation.SetActive(st)
	return tools.NewGroupMotivationTool(tools.GroupMotivationDeps{
		Store: st,
		Groups: func(ctx context.Context, channel string) ([]tools.GroupRef, error) {
			if f := motivationGroups.Load(); f != nil {
				return (*f)(ctx, channel)
			}
			return nil, fmt.Errorf("channels are not up yet")
		},
		Try: func(ctx context.Context, g motivation.Group) (motivation.Member, error) {
			if f := motivationTry.Load(); f != nil {
				return (*f)(ctx, g)
			}
			return motivation.Member{}, fmt.Errorf("channels are not up yet")
		},
	})
}

// motivationChannel is what the feature needs from a chat channel.
type motivationChannel interface {
	GroupLastActivity(chatID string) (time.Time, bool)
	ListGroupMembers(ctx context.Context, chatID string) ([]channels.GroupMember, error)
	ListGroups(ctx context.Context) ([]channels.GroupInfo, error)
	PlanMention(chatID, uid, displayName string)
}

// startMotivation runs the watcher that greets groups in the morning and
// speaks up when one has gone quiet.
func startMotivation(ctx context.Context, pgStores *store.Stores, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	st := motivation.Active()
	if st == nil || pgStores == nil || pgStores.DB == nil || pgStores.Tenants == nil || msgBus == nil || channelMgr == nil {
		return
	}
	senders, ok := pgStores.Contacts.(store.ContactPersonSenders)
	if !ok {
		slog.Warn("motivation: the contact store cannot list a person's accounts; the watcher is off")
		return
	}
	channelOf := func(name string) (motivationChannel, bool) {
		ch, ok := channelMgr.GetChannel(name)
		if !ok {
			return nil, false
		}
		mc, ok := ch.(motivationChannel)
		return mc, ok
	}

	lister := func(ctx context.Context, channel string) ([]tools.GroupRef, error) {
		mc, ok := channelOf(channel)
		if !ok {
			return nil, fmt.Errorf("channel %s cannot list its groups", channel)
		}
		groups, err := mc.ListGroups(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]tools.GroupRef, 0, len(groups))
		for _, g := range groups {
			out = append(out, tools.GroupRef{ID: g.GroupID, Name: g.Name})
		}
		return out, nil
	}
	motivationGroups.Store(&lister)

	w := motivation.NewWatcher(st, antcrm.Zone)
	w.LastActivity = func(channel, chatID string) (time.Time, bool) {
		mc, ok := channelOf(channel)
		if !ok {
			return time.Time{}, false
		}
		return mc.GroupLastActivity(chatID)
	}
	w.Staff = func(ctx context.Context, g motivation.Group) ([]motivation.Member, error) {
		mc, ok := channelOf(g.Channel)
		if !ok {
			return nil, fmt.Errorf("channel %s is not running", g.Channel)
		}
		return motivationStaff(store.WithTenantID(ctx, store.MasterTenantID), mc, pgStores.Tenants, senders, g.ChatID)
	}
	w.Speak = func(ctx context.Context, g motivation.Group, kind string, who *motivation.Member) error {
		mc, ok := channelOf(g.Channel)
		if !ok {
			return fmt.Errorf("channel %s is not running", g.Channel)
		}
		// Listing the groups also tells the channel this chat IS a group, so
		// the reply is sent as a group message and not into the void.
		title := g.Name
		if groups, err := mc.ListGroups(ctx); err == nil {
			for _, gi := range groups {
				if gi.GroupID == g.ChatID && gi.Name != "" {
					title = gi.Name
				}
			}
		}
		if who != nil {
			mc.PlanMention(g.ChatID, who.AccountID, who.AccountName)
		}
		tenantID, _ := channelMgr.ChannelTenantID(g.Channel)
		meta := map[string]string{
			"run_kind": tools.RunKindNotification,
			"platform": channels.TypeZaloPersonal,
			"group_id": g.ChatID,
		}
		if title != "" {
			meta["chat_title"] = title
		}
		if !msgBus.TryPublishInbound(bus.InboundMessage{
			Channel: g.Channel,
			// An internal sender: no contact is recorded for it, and it can
			// never be taken for a person or given a person's permissions.
			SenderID: "notification:motivation",
			ChatID:   g.ChatID,
			UserID:   fmt.Sprintf("group:%s:%s", g.Channel, g.ChatID),
			PeerKind: "group",
			Content:  motivationInstruction(kind, who, time.Now().In(antcrm.Zone)),
			TenantID: tenantID,
			Metadata: meta,
		}) {
			return fmt.Errorf("the inbound queue is full")
		}
		return nil
	}
	deliveries := pg.NewAntCRMDeliveryStore(pgStores.DB)
	w.Claim = func(ctx context.Context, key, label string) (bool, error) {
		return deliveries.Claim(ctx, store.AntCRMDelivery{DeliveryID: key, Event: label})
	}
	w.Release = deliveries.Release
	if m, ok := clockEnv("GOCLAW_MOTIVATION_MORNING"); ok {
		w.Morning = m
	}
	try := func(ctx context.Context, g motivation.Group) (motivation.Member, error) {
		// Detached from the chat turn that asked: the message is written by
		// a turn of its own, in the group.
		return w.Now(context.WithoutCancel(ctx), g)
	}
	motivationTry.Store(&try)
	go w.Run(ctx)
}

// motivationStaff lists the company's own people in a group, one account
// each.
//
// Only people filed as internal in the directory qualify: a customer or a
// partner sitting in the same group is never tagged. A person with several
// Zalo accounts in the group is tagged on the one they used most recently —
// the directory's own order — and only on that one.
func motivationStaff(ctx context.Context, mc motivationChannel, tenants store.TenantStore, senders store.ContactPersonSenders, chatID string) ([]motivation.Member, error) {
	members, err := mc.ListGroupMembers(ctx, chatID)
	if err != nil {
		return nil, err
	}
	inGroup := make(map[string]string, len(members))
	for _, m := range members {
		inGroup[m.MemberID] = m.Name
	}
	rows, err := tenants.ListUsers(ctx, store.MasterTenantID)
	if err != nil {
		return nil, err
	}
	var out []motivation.Member
	for _, r := range rows {
		code := strings.TrimSpace(r.UserID)
		if code == "" {
			continue
		}
		p := store.NewVerifiedPerson(code, r.DisplayName, r.Metadata)
		if p == nil || !p.Internal() {
			continue
		}
		accounts, err := senders.ListSendersByPerson(ctx, channels.TypeZaloPersonal, code)
		if err != nil {
			continue
		}
		for _, a := range accounts { // most recently seen first
			name, ok := inGroup[a.SenderID]
			if !ok || strings.TrimSpace(name) == "" {
				continue
			}
			out = append(out, motivation.Member{PersonCode: code, Name: p.DisplayName, AccountID: a.SenderID, AccountName: name})
			break
		}
	}
	return out, nil
}

// motivationInstruction is what the agent is asked to do. It names the
// moment and the person; the voice and the craft are the skill's.
func motivationInstruction(kind string, who *motivation.Member, now time.Time) string {
	var b strings.Builder
	// Said outright, because a model left to work it out greeted a group
	// with "sáng thứ Sáu" at half past four in the afternoon.
	fmt.Fprintf(&b, "[Bây giờ là %s %s, %s. Viết đúng với giờ này: không chào \"buổi sáng\" khi đã qua trưa.]\n",
		now.Format("15:04"), weekdayVI(now.Weekday()), partOfDayVI(now.Hour()))
	if kind == motivation.KindMorning {
		b.WriteString("[Việc nền: tạo động lực — chào buổi sáng]\n")
		b.WriteString("Nhóm này đã được chủ bật \"tạo động lực\". Làm theo skill `tao-dong-luc`, mục \"Chào buổi sáng\".\n")
		b.WriteString("Viết MỘT tin chào buổi sáng gửi cả nhóm. Không tag ai. Không nhắc việc, không hỏi tiến độ.\n")
	} else {
		b.WriteString("[Việc nền: tạo động lực — nhóm đang yên ắng]\n")
		b.WriteString("Nhóm này đã được chủ bật \"tạo động lực\" và đã vài tiếng chưa ai nhắn. Làm theo skill `tao-dong-luc`, mục \"Khi nhóm yên ắng\".\n")
		if who != nil {
			fmt.Fprintf(&b, "Người được chọn ngẫu nhiên lần này: %s. Tên hiển thị Zalo của người đó: %s\n", who.Name, who.AccountName)
			fmt.Fprintf(&b, "Viết MỘT tin gửi vào nhóm, BẮT ĐẦU bằng đúng chuỗi sau, giữ nguyên từng ký tự (hệ thống sẽ biến nó thành tag thật):\n@%s\n", who.AccountName)
			fmt.Fprintf(&b, "Tên Zalo chỉ dùng trong chuỗi @ ở trên. Trong lời nhắn, gọi người đó bằng tên trong danh bạ công ty: %s (kèm anh/chị/em cho đúng).\n", who.Name)
			b.WriteString("Rồi chia sẻ một điều, hoặc một câu truyền cảm hứng, dành cho riêng người đó. Không tag thêm ai khác.\n")
		}
		b.WriteString("Không nói \"nhóm im quá\", không nhắc việc, không hỏi tiến độ.\n")
	}
	b.WriteString("Câu trả lời của lượt này chính là tin sẽ gửi vào nhóm: chỉ viết đúng tin đó, không dùng tool `message`, không giải thích gì thêm.")
	return b.String()
}

func weekdayVI(d time.Weekday) string {
	return [...]string{"Chủ nhật", "thứ Hai", "thứ Ba", "thứ Tư", "thứ Năm", "thứ Sáu", "thứ Bảy"}[d]
}

func partOfDayVI(hour int) string {
	switch {
	case hour < 11:
		return "buổi sáng"
	case hour < 13:
		return "buổi trưa"
	case hour < 18:
		return "buổi chiều"
	default:
		return "buổi tối"
	}
}
