package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/sessions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Settings for sharing out marketing numbers ("chia số") in group chats.
const (
	// LeadsEnv turns the feature on. With it on, nothing happens in a group
	// until a leader sets up its rotation.
	LeadsEnv = "GOCLAW_LEADS"
	// LeadsLeadersEnv lists the HS codes, besides the owner, who may share
	// out numbers and change a rotation ("HS0006,HS0008").
	LeadsLeadersEnv = "GOCLAW_LEADS_LEADERS"
	// LeadsHoursEnv is when the follow-up clock runs ("07:30-23:30").
	LeadsHoursEnv = "GOCLAW_LEADS_HOURS"
	// LeadsReportAtEnv is when the evening report goes ("20:00").
	LeadsReportAtEnv = "GOCLAW_LEADS_REPORT_AT"
	// LeadsRemindEnv and LeadsEscalateEnv are the two waits, in minutes.
	LeadsRemindEnv   = "GOCLAW_LEADS_REMIND_MIN"
	LeadsEscalateEnv = "GOCLAW_LEADS_ESCALATE_MIN"
	// LeadsSourceEnv is the CRM source category for numbers handed out
	// here. It must exist in Ant CRM's "Nguồn khách hàng" list, or the CRM
	// leaves the field empty. Default "Marketing nóng".
	LeadsSourceEnv = "GOCLAW_LEADS_SOURCE"
)

// leadsKV pins the config store to the master tenant and reads a missing key
// as empty — the ordinary state before the first group is set up.
type leadsKV struct{ inner store.SystemConfigStore }

func (k leadsKV) Get(ctx context.Context, key string) (string, error) {
	v, err := k.inner.Get(store.WithTenantID(ctx, store.MasterTenantID), key)
	if errors.Is(err, store.ErrSystemConfigNotFound) {
		return "", nil
	}
	return v, err
}

func (k leadsKV) Set(ctx context.Context, key, value string) error {
	return k.inner.Set(store.WithTenantID(ctx, store.MasterTenantID), key, value)
}

// leadsHooks are the parts that need running channels. Tools are registered
// before channels exist, so the watcher reaches them through this pointer,
// filled in by startLeads.
type leadsHookSet struct {
	roster    func(ctx context.Context, g leads.Group) (leads.Roster, error)
	post      func(ctx context.Context, channel, chatID, text string) error
	send      func(ctx context.Context, code, text string) error
	groupName func(ctx context.Context, channel, chatID string) string
	recent    func(ctx context.Context, channel, chatID string, n int) ([]channels.RecentMessage, error)
	lookup    func(ctx context.Context, phone string) (*channels.ZaloProfile, error)
}

var (
	leadsHooks   atomic.Pointer[leadsHookSet]
	leadsWatcher atomic.Pointer[leads.Watcher]
)

var errLeadsNotUp = errors.New("channels are not up yet")

// newLeadsTool builds the watcher and returns the tool, or nil when the
// feature is off or the CRM key cannot write.
func newLeadsTool(configs store.SystemConfigStore, crm *antcrm.Client, id *antcrm.Identity) *tools.CRMLeadsTool {
	if !envIsTrue(LeadsEnv) || configs == nil || crm == nil || id == nil {
		return nil
	}
	if !id.HasScope("crm:write") || !id.HasScope("crm:gate") {
		slog.Warn("leads: the CRM key cannot enter or hand over customers (needs crm:write and crm:gate); sharing out numbers is off")
		return nil
	}
	st := leads.NewStore(leadsKV{configs})
	w := leads.NewWatcher(st, crm, func(ctx context.Context, g leads.Group) (leads.Roster, error) {
		if h := leadsHooks.Load(); h != nil {
			return h.roster(ctx, g)
		}
		return leads.Roster{}, errLeadsNotUp
	}, antcrm.Zone)
	w.PostGroup = func(ctx context.Context, channel, chatID, text string) error {
		if h := leadsHooks.Load(); h != nil {
			return h.post(ctx, channel, chatID, text)
		}
		return errLeadsNotUp
	}
	recent := func(ctx context.Context, channel, chatID string, n int) ([]channels.RecentMessage, error) {
		if h := leadsHooks.Load(); h != nil && h.recent != nil {
			return h.recent(ctx, channel, chatID, n)
		}
		return nil, errLeadsNotUp
	}
	w.Recent = recent
	w.Distributor.Source = "Marketing nóng"
	if src := strings.TrimSpace(os.Getenv(LeadsSourceEnv)); src != "" {
		w.Distributor.Source = src
	}
	w.Distributor.LookupGap = 1500 * time.Millisecond
	w.Distributor.Lookup = func(ctx context.Context, phone string) (*channels.ZaloProfile, error) {
		if h := leadsHooks.Load(); h != nil && h.lookup != nil {
			return h.lookup(ctx, phone)
		}
		return nil, errLeadsNotUp
	}
	w.SendPerson = func(ctx context.Context, code, text string) error {
		if h := leadsHooks.Load(); h != nil && h.send != nil {
			return h.send(ctx, code, text)
		}
		return errLeadsNotUp
	}
	if h, ok := leads.ParseHours(os.Getenv(LeadsHoursEnv)); ok {
		w.Hours = h
	}
	if m, ok := leads.ParseClock(os.Getenv(LeadsReportAtEnv)); ok {
		w.ReportAt = m
	}
	if n := minutesEnv(LeadsRemindEnv); n > 0 {
		w.RemindAfter = time.Duration(n) * time.Minute
	}
	if n := minutesEnv(LeadsEscalateEnv); n > 0 {
		w.EscalateAfter = time.Duration(n) * time.Minute
	}
	leadsWatcher.Store(w)

	var leaders []string
	for _, c := range strings.Split(os.Getenv(LeadsLeadersEnv), ",") {
		if c = strings.TrimSpace(c); c != "" {
			leaders = append(leaders, c)
		}
	}
	slog.Info("leads: sharing out numbers is on", "leaders", strings.Join(leaders, ","),
		"hours", fmt.Sprintf("%s-%s", clockOfMinutes(w.Hours.Start), clockOfMinutes(w.Hours.End)),
		"remind_min", int(w.RemindAfter/time.Minute), "escalate_min", int(w.EscalateAfter/time.Minute),
		"report_at", clockOfMinutes(w.ReportAt))
	return tools.NewCRMLeadsTool(tools.CRMLeadsDeps{
		Watcher: w,
		Leaders: leaders,
		Recent:  recent,
		GroupName: func(ctx context.Context, channel, chatID string) string {
			if h := leadsHooks.Load(); h != nil && h.groupName != nil {
				return h.groupName(ctx, channel, chatID)
			}
			return ""
		},
	})
}

func minutesEnv(key string) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || n <= 0 || n > 24*60 {
		return 0
	}
	return n
}

func clockOfMinutes(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// startLeads connects the watcher to the running channels and starts it.
func startLeads(ctx context.Context, pgStores *store.Stores, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	w := leadsWatcher.Load()
	if w == nil || pgStores == nil || pgStores.DB == nil || pgStores.Tenants == nil || msgBus == nil || channelMgr == nil {
		return
	}
	crm, ok := w.CRM.(*antcrm.Client)
	if !ok {
		return
	}
	senders, _ := pgStores.Contacts.(store.ContactPersonSenders)
	channelOf := func(name string) (motivationChannel, bool) {
		ch, ok := channelMgr.GetChannel(name)
		if !ok {
			return nil, false
		}
		mc, ok := ch.(motivationChannel)
		return mc, ok
	}
	note := leadsSessionNoter(pgStores.Sessions, channelMgr)
	personSend := antCRMPersonSender(msgBus, channelMgr)

	hooks := &leadsHookSet{
		roster: func(ctx context.Context, g leads.Group) (leads.Roster, error) {
			mc, _ := channelOf(g.Channel)
			return leadsRoster(store.WithTenantID(ctx, store.MasterTenantID), crm, pgStores.Tenants, senders, mc, g.ChatID)
		},
		post: func(ctx context.Context, channel, chatID, text string) error {
			tenantID, _ := channelMgr.ChannelTenantID(channel)
			if !msgBus.TryPublishOutbound(bus.OutboundMessage{
				Channel:  channel,
				ChatID:   chatID,
				Content:  text,
				TenantID: tenantID,
				Metadata: map[string]string{"group_id": chatID},
			}) {
				return fmt.Errorf("the send queue is full")
			}
			// Inside a turn of this same group the tool result already
			// carries the text; outside one, the group's history needs it
			// or the bot will not know what it said there.
			if tools.ToolChatIDFromCtx(ctx) != chatID && note != nil {
				note(ctx, channel, sessions.PeerGroup, chatID,
					"[System note: the bot posted the message below in this group by itself, as part of following up the marketing numbers it shared out.]", text)
			}
			return nil
		},
		send: func(ctx context.Context, code, text string) error {
			if personSend == nil {
				return fmt.Errorf("no zalo channel")
			}
			if err := personSend(ctx, code, text); err != nil {
				return err
			}
			// A salesperson answers the reminder with "em gọi rồi"; the bot
			// must know which customer that is about.
			if note != nil && senders != nil {
				if accounts, err := senders.ListSendersByPerson(store.WithTenantID(ctx, store.MasterTenantID), channels.TypeZaloPersonal, code); err == nil && len(accounts) > 0 {
					names := channelMgr.NamesByType(channels.TypeZaloPersonal)
					if len(names) > 0 {
						note(ctx, names[0], sessions.PeerDirect, accounts[0].SenderID,
							"[System note: the bot sent the message below to this person by itself, as part of following up the marketing numbers. Their next message is most likely a reply to it.]", text)
					}
				}
			}
			return nil
		},
		recent: func(ctx context.Context, channel, chatID string, n int) ([]channels.RecentMessage, error) {
			ch, ok := channelMgr.GetChannel(channel)
			if !ok {
				return nil, fmt.Errorf("channel %s is not running", channel)
			}
			rg, ok := ch.(channels.RecentGroupReader)
			if !ok {
				return nil, fmt.Errorf("channel %s cannot read group history", channel)
			}
			return rg.RecentGroupMessages(ctx, chatID, n)
		},
		lookup: func(ctx context.Context, phone string) (*channels.ZaloProfile, error) {
			for _, name := range channelMgr.NamesByType(channels.TypeZaloPersonal) {
				if ch, ok := channelMgr.GetChannel(name); ok {
					if zp, ok := ch.(channels.ZaloProfileProvider); ok {
						return zp.LookupZaloProfile(ctx, phone)
					}
				}
			}
			return nil, fmt.Errorf("no zalo channel can look numbers up")
		},
		groupName: func(ctx context.Context, channel, chatID string) string {
			mc, ok := channelOf(channel)
			if !ok {
				return ""
			}
			groups, err := mc.ListGroups(ctx)
			if err != nil {
				return ""
			}
			for _, g := range groups {
				if g.GroupID == chatID {
					return g.Name
				}
			}
			return ""
		},
	}
	leadsHooks.Store(hooks)

	deliveries := pg.NewAntCRMDeliveryStore(pgStores.DB)
	w.Claim = func(ctx context.Context, key, label string) (bool, error) {
		return deliveries.Claim(ctx, store.AntCRMDelivery{DeliveryID: key, Event: label})
	}
	w.Release = deliveries.Release
	go w.Run(ctx)
	slog.Info("leads: follow-up watcher started")
	startCareScore(ctx, w)
}

// leadsRoster lists the staff a group's messages can name: everybody on the
// CRM's department tree, with the HS code the bot knows them by and the Zalo
// name their account shows in the group.
//
// The HS code comes from the CRM when it has linked the person; otherwise
// from the one directory entry with the same full name. A name two
// directory entries share gives no code — tagging the wrong person is worse
// than writing a name.
func leadsRoster(ctx context.Context, crm *antcrm.Client, tenants store.TenantStore, senders store.ContactPersonSenders, mc motivationChannel, chatID string) (leads.Roster, error) {
	staff, err := crm.Staff(ctx)
	if err != nil {
		return leads.Roster{}, err
	}
	byName := map[string][]string{}
	if rows, err := tenants.ListUsers(ctx, store.MasterTenantID); err == nil {
		for _, r := range rows {
			code := strings.TrimSpace(r.UserID)
			if code == "" || r.DisplayName == nil || strings.TrimSpace(*r.DisplayName) == "" {
				continue
			}
			k := leads.Fold(*r.DisplayName)
			byName[k] = append(byName[k], code)
		}
	} else {
		slog.Warn("leads: cannot read the directory", "error", err)
	}
	inGroup := map[string]string{}
	if mc != nil && chatID != "" {
		if members, err := mc.ListGroupMembers(ctx, chatID); err == nil {
			for _, m := range members {
				inGroup[m.MemberID] = strings.TrimSpace(m.Name)
			}
		} else {
			slog.Warn("leads: cannot list the group's members; no tags this time", "group", chatID, "error", err)
		}
	}
	var r leads.Roster
	for _, s := range staff {
		if !s.Active() {
			continue
		}
		p := leads.Person{UserID: s.UserID, Name: strings.TrimSpace(s.FullName), Code: strings.TrimSpace(s.PersonCode)}
		if p.Code == "" {
			if codes := byName[leads.Fold(s.FullName)]; len(codes) == 1 {
				p.Code = codes[0]
			}
		}
		if p.Code != "" && senders != nil && len(inGroup) > 0 {
			if accounts, err := senders.ListSendersByPerson(ctx, channels.TypeZaloPersonal, p.Code); err == nil {
				for _, a := range accounts { // most recently seen first
					if name := inGroup[a.SenderID]; name != "" {
						p.Nick = name
						break
					}
				}
			}
		}
		r.People = append(r.People, p)
	}
	return r, nil
}

// leadsSessionNoter writes a message the bot sent by itself into the chat's
// session, so its next turn there knows what it said.
func leadsSessionNoter(sess store.SessionStore, channelMgr *channels.Manager) func(ctx context.Context, channel string, kind sessions.PeerKind, chatID, why, text string) {
	if sess == nil || channelMgr == nil {
		return nil
	}
	return func(ctx context.Context, channel string, kind sessions.PeerKind, chatID, why, text string) {
		ch, ok := channelMgr.GetChannel(channel)
		if !ok {
			return
		}
		a, ok := ch.(interface{ AgentID() string })
		if !ok || a.AgentID() == "" {
			return
		}
		key := sessions.BuildScopedSessionKey(a.AgentID(), channel, kind, chatID)
		sess.AddMessage(ctx, key, providers.Message{Role: "user", Content: why})
		sess.AddMessage(ctx, key, providers.Message{Role: "assistant", Content: text})
		if err := sess.Save(ctx, key); err != nil {
			slog.Warn("leads: could not record a message in the session", "session", key, "error", err)
		}
	}
}
