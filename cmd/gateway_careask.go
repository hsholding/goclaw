package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/careask"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
	"github.com/nextlevelbuilder/goclaw/internal/sessions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Settings for "Hỏi thăm khách" (package careask), asked for by the owner
// on 2026-11-27. With the gateway switch on, the game is still off in every
// group until the owner switches a group on in chat.
const (
	CareAskEnv = "GOCLAW_CAREASK"
	// CareAskAsEnv is the HS code the CRM is read as; it must see every
	// customer. Defaults to the care score's.
	CareAskAsEnv = "GOCLAW_CAREASK_AS"
	// CareAskReportToEnv lists who gets the day's full table. Defaults to
	// the care score's weekly list.
	CareAskReportToEnv = "GOCLAW_CAREASK_REPORT_TO"
	// CareAskSkipEnv lists HS codes never asked. Defaults to the owner (the
	// code the CRM is read as).
	CareAskSkipEnv = "GOCLAW_CAREASK_SKIP"
)

var (
	careAskGame   atomic.Pointer[careask.Game]
	careAskGroups atomic.Pointer[func(ctx context.Context, channel string) ([]tools.GroupRef, error)]
)

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(fallback))
}

// newCareAskTool builds the game and returns its tool, or nil when the game
// is not on for this gateway.
func newCareAskTool(configs store.SystemConfigStore, crm *antcrm.Client) *tools.CareAskTool {
	if !envIsTrue(CareAskEnv) || configs == nil || crm == nil {
		return nil
	}
	actAs := envOr(CareAskAsEnv, CareScoreAsEnv)
	if actAs == "" {
		slog.Warn("careask: " + CareAskAsEnv + " (an HS code that sees every customer) is not set; the game is off")
		return nil
	}
	// Master tenant, and a missing key reads as empty: the game's first run.
	kv := leadsKV{configs}
	g := careask.New(motivation.NewStoreAt(kv, careask.SwitchKey), crm, kv, actAs, antcrm.Zone)
	g.ReportTo = codeList(envOr(CareAskReportToEnv, CareScoreReportToEnv))
	g.Leaders = codeList(os.Getenv(LeadsLeadersEnv))
	g.Skip = codeList(os.Getenv(CareAskSkipEnv))
	if len(g.Skip) == 0 {
		g.Skip = []string{actAs}
	}
	careAskGame.Store(g)
	careask.SetActive(g)
	slog.Info("careask: the game is available", "read_as", actAs, "report_to", strings.Join(g.ReportTo, ","),
		"leaders", strings.Join(g.Leaders, ","), "skip", strings.Join(g.Skip, ","))
	return tools.NewCareAskTool(tools.CareAskDeps{
		Game: g,
		Groups: func(ctx context.Context, channel string) ([]tools.GroupRef, error) {
			if f := careAskGroups.Load(); f != nil {
				return (*f)(ctx, channel)
			}
			return nil, fmt.Errorf("channels are not up yet")
		},
	})
}

// startCareAsk connects the game to the running channels and starts it.
func startCareAsk(ctx context.Context, pgStores *store.Stores, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	g := careAskGame.Load()
	if g == nil || pgStores == nil || pgStores.Tenants == nil || msgBus == nil || channelMgr == nil {
		return
	}
	crm, ok := g.CRM.(*antcrm.Client)
	if !ok {
		return
	}
	senders, ok := pgStores.Contacts.(store.ContactPersonSenders)
	if !ok {
		slog.Warn("careask: the contact store cannot list a person's accounts; the game is off")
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
		for _, gi := range groups {
			out = append(out, tools.GroupRef{ID: gi.GroupID, Name: gi.Name})
		}
		return out, nil
	}
	careAskGroups.Store(&lister)

	g.Roster = func(ctx context.Context, grp motivation.Group) (careask.Roster, error) {
		mc, ok := channelOf(grp.Channel)
		if !ok {
			return careask.Roster{}, fmt.Errorf("channel %s is not running", grp.Channel)
		}
		return careAskRoster(store.WithTenantID(ctx, store.MasterTenantID), mc, pgStores.Tenants, senders, crm, grp.ChatID)
	}
	g.Off = func(ctx context.Context, date string) (map[string]bool, error) {
		w := leadsWatcher.Load()
		if w == nil {
			return nil, nil // no rotations: nobody is marked off
		}
		sales, err := careSales(ctx, w.Store, crm)
		if err != nil {
			return nil, err
		}
		off := map[string]bool{}
		for _, s := range sales {
			if s.Off(date) {
				off[s.UserID] = true
			}
		}
		return off, nil
	}
	note := leadsSessionNoter(pgStores.Sessions, channelMgr)
	personSend := antCRMPersonSender(msgBus, channelMgr)
	g.Post = func(ctx context.Context, grp motivation.Group, text string, tag *careask.Member) error {
		if mc, ok := channelOf(grp.Channel); ok && tag != nil {
			mc.PlanMention(grp.ChatID, tag.AccountID, tag.AccountName)
		}
		tenantID, _ := channelMgr.ChannelTenantID(grp.Channel)
		if !msgBus.TryPublishOutbound(bus.OutboundMessage{
			Channel:  grp.Channel,
			ChatID:   grp.ChatID,
			Content:  text,
			TenantID: tenantID,
			Metadata: map[string]string{"group_id": grp.ChatID},
		}) {
			return fmt.Errorf("the send queue is full")
		}
		// The group's session needs the question, or the bot will not know
		// what the answer is about.
		if note != nil {
			note(ctx, grp.Channel, sessions.PeerGroup, grp.ChatID,
				"[System note: the bot posted the message below in this group by itself, as part of the game \"Hỏi thăm khách\".]", text)
		}
		return nil
	}
	g.SendPerson = func(ctx context.Context, code, text string) error {
		if personSend == nil {
			return fmt.Errorf("no zalo channel")
		}
		if err := personSend(ctx, code, text); err != nil {
			return err
		}
		if note != nil {
			if accounts, err := senders.ListSendersByPerson(store.WithTenantID(ctx, store.MasterTenantID), channels.TypeZaloPersonal, code); err == nil && len(accounts) > 0 {
				if names := channelMgr.NamesByType(channels.TypeZaloPersonal); len(names) > 0 {
					note(ctx, names[0], sessions.PeerDirect, accounts[0].SenderID,
						"[System note: the bot sent the message below to this person by itself, as part of the game \"Hỏi thăm khách\". Their next message is most likely a reply to it.]", text)
				}
			}
		}
		return nil
	}
	go g.Run(ctx)
}

// careAskRoster lists a group's staff for the game: people filed as
// internal in the directory, with a Zalo account in the group and an Ant
// CRM account. Somebody filed as outside the company is listed apart: the
// game does not run in a group with them.
//
// On the evaluation copy (no Zalo connection) the members cannot be read;
// every internal person with a Zalo account then counts as in the group.
func careAskRoster(ctx context.Context, mc motivationChannel, tenants store.TenantStore, senders store.ContactPersonSenders, crm *antcrm.Client, chatID string) (careask.Roster, error) {
	offline := os.Getenv("GOCLAW_ZALO_OFFLINE") == "1"
	inGroup := map[string]string{}
	members, err := mc.ListGroupMembers(ctx, chatID)
	if err != nil && !offline {
		return careask.Roster{}, err
	}
	for _, m := range members {
		inGroup[m.MemberID] = strings.TrimSpace(m.Name)
	}
	everybody := offline && len(members) == 0

	rows, err := tenants.ListUsers(ctx, store.MasterTenantID)
	if err != nil {
		return careask.Roster{}, err
	}
	staff, err := crm.Staff(ctx)
	if err != nil {
		return careask.Roster{}, fmt.Errorf("the CRM's staff list is unreadable: %w", err)
	}
	byName := map[string][]string{}
	for _, r := range rows {
		if code := strings.TrimSpace(r.UserID); code != "" && r.DisplayName != nil && strings.TrimSpace(*r.DisplayName) != "" {
			k := leads.Fold(*r.DisplayName)
			byName[k] = append(byName[k], code)
		}
	}
	crmUser := map[string]string{}
	for _, s := range staff {
		if !s.Active() {
			continue
		}
		code := strings.TrimSpace(s.PersonCode)
		if code == "" {
			if codes := byName[leads.Fold(s.FullName)]; len(codes) == 1 {
				code = codes[0]
			}
		}
		if code != "" {
			crmUser[code] = s.UserID
		}
	}

	var out careask.Roster
	for _, r := range rows {
		code := strings.TrimSpace(r.UserID)
		if code == "" {
			continue
		}
		p := store.NewVerifiedPerson(code, r.DisplayName, r.Metadata)
		if p == nil {
			continue
		}
		accounts, err := senders.ListSendersByPerson(ctx, channels.TypeZaloPersonal, code)
		if err != nil || len(accounts) == 0 {
			continue
		}
		ids := make([]string, 0, len(accounts))
		for _, a := range accounts {
			ids = append(ids, a.SenderID)
		}
		var tagID, tagName string
		for _, a := range accounts { // most recently seen first
			if name := inGroup[a.SenderID]; name != "" {
				tagID, tagName = a.SenderID, name
				break
			}
		}
		if tagID == "" && everybody && p.Internal() {
			tagID, tagName = accounts[0].SenderID, p.DisplayName
		}
		if tagID == "" {
			continue
		}
		if !p.Internal() {
			out.Outsiders = append(out.Outsiders, p.DisplayName)
			continue
		}
		out.Members = append(out.Members, careask.Member{
			PersonCode: code, Name: p.DisplayName, CRMUserID: crmUser[code],
			AccountID: tagID, AccountName: tagName, Accounts: ids,
		})
	}
	return out, nil
}
