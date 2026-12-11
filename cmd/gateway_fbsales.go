package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/facebook"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales/knowledge"
	httpapi "github.com/nextlevelbuilder/goclaw/internal/http"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// FBSalesReportEnv is where a Facebook customer's phone number is reported,
// as "<channel>:<group chat id>" — the Zalo group "Admin A&K Tower", where anh
// Thành, anh Pháp or chị Mai hand the lead out (owner's decision, 04/12/2026).
const FBSalesReportEnv = "GOCLAW_FB_SALES_REPORT"

// FBSalesAgentEnv is the agent that answers the fan page (default
// "tu-van-fb"). Its TOOLS.md is kept in step with the A&K knowledge: the
// owner-approved daily document plus Khởi Tâm's project notes, with every
// staff-only part removed.
const FBSalesAgentEnv = "GOCLAW_FB_SALES_AGENT"

// FBSalesCatalogEnv points at the list of documents the sales agent may send.
// Default: <workspace>/tu-van-fb/fb-hsholding/tai-lieu-gui-khach.json, the
// workspace the page's conversations run in.
const FBSalesCatalogEnv = "GOCLAW_FB_SALES_CATALOG"

func fbSalesCatalogPath(workspace string) string {
	if p := strings.TrimSpace(os.Getenv(FBSalesCatalogEnv)); p != "" {
		return p
	}
	return filepath.Join(workspace, "tu-van-fb", "fb-hsholding", "tai-lieu-gui-khach.json")
}

// fbSalesKnowledgeFile is the context file the knowledge is written to.
const fbSalesKnowledgeFile = "TOOLS.md"

// fbSalesKV pins the config store to the master tenant and reads a missing key
// as empty, like the lead hand-out's store.
type fbSalesKV struct{ inner store.SystemConfigStore }

func (k fbSalesKV) ctx(ctx context.Context) context.Context {
	return store.WithTenantID(ctx, store.MasterTenantID)
}

func (k fbSalesKV) Get(ctx context.Context, key string) (string, error) {
	v, err := k.inner.Get(k.ctx(ctx), key)
	if errors.Is(err, store.ErrSystemConfigNotFound) {
		return "", nil
	}
	return v, err
}

func (k fbSalesKV) Set(ctx context.Context, key, value string) error {
	return k.inner.Set(k.ctx(ctx), key, value)
}

func (k fbSalesKV) Delete(ctx context.Context, key string) error {
	return k.inner.Delete(k.ctx(ctx), key)
}

func (k fbSalesKV) List(ctx context.Context) (map[string]string, error) {
	return k.inner.List(k.ctx(ctx))
}

// newFBSalesStore is the one conversation store of the gateway, shared by the
// selling rules and the dashboard's customer list. Nil without a config store.
func newFBSalesStore(pgStores *store.Stores) *fbsales.Store {
	if pgStores == nil || pgStores.SystemConfigs == nil {
		return nil
	}
	return fbsales.NewStore(fbSalesKV{pgStores.SystemConfigs})
}

// fbSalesRules are the owner's selling rules on Vietnam time.
func fbSalesRules() fbsales.Rules { return fbsales.DefaultRules(antcrm.Zone) }

// fbSalesPages lists the enabled Facebook channel instances with
// "sales.enabled", for the dashboard's default page.
func fbSalesPages(instances store.ChannelInstanceStore) func(ctx context.Context) []httpapi.FBSalesPage {
	return func(ctx context.Context) []httpapi.FBSalesPage {
		if instances == nil {
			return nil
		}
		all, err := instances.ListAllEnabled(ctx)
		if err != nil {
			slog.Warn("fbsales: cannot list channel instances", "error", err)
			return nil
		}
		var out []httpapi.FBSalesPage
		for _, inst := range all {
			if inst.ChannelType != channels.TypeFacebook {
				continue
			}
			var cfg struct {
				PageID string `json:"page_id"`
				Sales  struct {
					Enabled bool `json:"enabled"`
				} `json:"sales"`
			}
			if json.Unmarshal(inst.Config, &cfg) != nil || !cfg.Sales.Enabled || cfg.PageID == "" {
				continue
			}
			name := inst.DisplayName
			if name == "" {
				name = inst.Name
			}
			out = append(out, httpapi.FBSalesPage{PageID: cfg.PageID, Name: name})
		}
		return out
	}
}

// FBSalesDailyAtEnv is when the daily Excel report of every sales page goes to
// the report group, company time: "HH:MM", default "08:00"; "off" turns it
// off (owner approved 04/12/2026). Sent once a day even across restarts
// (claim "fbsales.daily.<date>.<page>" in system_configs); a gateway that was
// down at that time still sends it up to 4 hours late, never later. Pages
// with no conversations send nothing.
const FBSalesDailyAtEnv = "GOCLAW_FB_SALES_DAILY_AT"

// Option B (built 04/12/2026, OFF until the owner turns it on): also enter a
// customer who leaves a phone number into Ant CRM.
//
//   - GOCLAW_FB_SALES_CRM: "on" enters the number; anything else (default)
//     leaves Ant CRM alone and only the group report goes out.
//   - GOCLAW_FB_SALES_CRM_SOURCE: the CRM source category, default
//     "Facebook Messenger".
//   - GOCLAW_FB_SALES_CRM_ACTOR: the HS person code the CRM records as entering
//     the customer. Required when on; without it the entry is skipped and
//     logged.
//
// The entry files a note (Facebook name, source and ad id, first contact,
// the last transcript lines), is made once per customer (CRMCustomerID on
// the conversation) and puts the CRM link in the group report. A CRM error
// never stops the group report.
const (
	FBSalesCRMEnv       = "GOCLAW_FB_SALES_CRM"
	FBSalesCRMSourceEnv = "GOCLAW_FB_SALES_CRM_SOURCE"
	FBSalesCRMActorEnv  = "GOCLAW_FB_SALES_CRM_ACTOR"
)

// fbSalesCRMTimeout bounds the CRM entry so the group report is never held
// up for long.
const fbSalesCRMTimeout = 20 * time.Second

// fbSalesCRMEntry builds the Ant CRM entry from the environment, or nil when
// it is off. client is the gateway's CRM client (nil: not connected).
func fbSalesCRMEntry(client *antcrm.Client) *fbsales.CRMEntry {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv(FBSalesCRMEnv)), "on") {
		return nil
	}
	if client == nil {
		slog.Warn("fbsales: Ant CRM entry is on but the gateway has no CRM connection; skipped", "env", FBSalesCRMEnv)
		return nil
	}
	src := strings.TrimSpace(os.Getenv(FBSalesCRMSourceEnv))
	if src == "" {
		src = "Facebook Messenger"
	}
	actor := strings.TrimSpace(os.Getenv(FBSalesCRMActorEnv))
	if actor == "" {
		slog.Warn("fbsales: Ant CRM entry is on but no acting person is set; numbers will not be entered", "env", FBSalesCRMActorEnv)
	}
	return &fbsales.CRMEntry{Client: client, Actor: actor, Source: src, Zone: antcrm.Zone}
}

// startFBSales installs the selling rules for Facebook pages that turn them on
// in their channel config. Pages without "sales.enabled" are unaffected.
func startFBSales(ctx context.Context, pgStores *store.Stores, salesStore *fbsales.Store, msgBus *bus.MessageBus, channelMgr *channels.Manager, workspace string) {
	if salesStore == nil || msgBus == nil || channelMgr == nil {
		return
	}
	reportTo := strings.TrimSpace(os.Getenv(FBSalesReportEnv))
	channel, chatID, _ := strings.Cut(reportTo, ":")
	st := salesStore
	rules := fbSalesRules()
	crm := fbSalesCRMEntry(newAntCRMClient())
	facebook.SetSalesBackend(&facebook.SalesBackend{
		Store: st,
		Rules: rules,
		ReportPhone: func(ctx context.Context, pageName string, c *fbsales.Conversation) error {
			if channel == "" || chatID == "" {
				return fmt.Errorf("no report group set (%s)", FBSalesReportEnv)
			}
			link := fbSalesEnterCRM(ctx, crm, st, c)
			tenantID, _ := channelMgr.ChannelTenantID(channel)
			if !msgBus.TryPublishOutbound(bus.OutboundMessage{
				Channel:  channel,
				ChatID:   chatID,
				Content:  composeFBLead(c, link),
				TenantID: tenantID,
				Metadata: map[string]string{"group_id": chatID},
			}) {
				return fmt.Errorf("the send queue is full")
			}
			slog.Info("fbsales: phone number reported", "page", pageName, "psid", c.PSID, "crm", link != "")
			return nil
		},
	})
	slog.Info("fbsales: selling rules ready for Facebook pages", "report_to", reportTo, "crm_entry", crm != nil)
	startFBSalesKnowledge(ctx, pgStores)
	startFBSalesDaily(ctx, st, rules, msgBus, channelMgr, channel, chatID, workspace)
}

// fbSalesEnterCRM enters the customer into Ant CRM when that is on, and
// returns the CRM link for the group report ("" when off or failed). It
// never fails the report: errors are logged.
func fbSalesEnterCRM(ctx context.Context, crm *fbsales.CRMEntry, st *fbsales.Store, c *fbsales.Conversation) string {
	if crm == nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, fbSalesCRMTimeout)
	defer cancel()
	link, err := crm.Enter(cctx, st, c)
	switch {
	case errors.Is(err, fbsales.ErrNoCRMActor):
		slog.Warn("fbsales: number not entered in Ant CRM: no acting person", "env", FBSalesCRMActorEnv, "psid", c.PSID)
	case err != nil:
		slog.Warn("fbsales: Ant CRM entry failed; the group report goes out anyway", "psid", c.PSID, "error", err)
	case link != "":
		slog.Info("fbsales: customer entered in Ant CRM", "psid", c.PSID, "customer", c.CRMCustomerID)
	}
	return link
}

// fbSalesDailyTick is how often the daily report checks whether it is due.
const fbSalesDailyTick = time.Minute

// startFBSalesDaily posts, once a day, an Excel file of every conversation of
// each sales page to the report group.
func startFBSalesDaily(ctx context.Context, st *fbsales.Store, rules fbsales.Rules, msgBus *bus.MessageBus,
	channelMgr *channels.Manager, channel, chatID, workspace string) {
	hour, minute, on, err := fbsales.ParseDailyAt(os.Getenv(FBSalesDailyAtEnv))
	if err != nil {
		slog.Warn("fbsales: daily report time not understood; report off", "env", FBSalesDailyAtEnv, "error", err)
		return
	}
	if !on || channel == "" || chatID == "" || workspace == "" {
		return
	}
	send := func(msg bus.OutboundMessage) bool {
		msg.TenantID, _ = channelMgr.ChannelTenantID(channel)
		return msgBus.TryPublishOutbound(msg)
	}
	go func() {
		t := time.NewTicker(fbSalesDailyTick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				for _, p := range facebook.SalesPages() {
					fbSalesDailyRun(ctx, st, rules, p, now, hour, minute, channel, chatID, workspace, send)
				}
			}
		}
	}()
	slog.Info("fbsales: daily Excel report on", "at", fmt.Sprintf("%02d:%02d", hour, minute), "to", channel+":"+chatID)
}

// fbSalesDailyRun sends one page's daily report when it is due and not yet
// sent today. It reports whether a file was queued.
func fbSalesDailyRun(ctx context.Context, st *fbsales.Store, rules fbsales.Rules, p facebook.SalesPage, now time.Time,
	hour, minute int, channel, chatID, workspace string, send func(bus.OutboundMessage) bool) bool {
	date, due := fbsales.DailyDue(now, hour, minute, rules.Zone)
	if !due {
		return false
	}
	ctx = store.WithTenantID(ctx, store.MasterTenantID)
	ok, err := st.ClaimDaily(ctx, date, p.PageID, now)
	if err != nil {
		slog.Warn("fbsales: daily report claim failed", "page", p.Name, "error", err)
		return false
	}
	if !ok {
		return false
	}
	st.PruneDaily(ctx, now)
	convs, err := st.List(ctx, p.PageID, now)
	if err != nil && len(convs) == 0 {
		slog.Warn("fbsales: daily report: cannot read conversations", "page", p.Name, "error", err)
		_ = st.ReleaseDaily(ctx, date, p.PageID)
		return false
	}
	if len(convs) == 0 {
		slog.Info("fbsales: daily report skipped, no conversations", "page", p.Name, "date", date)
		return false // the claim stays: nothing to send today
	}
	sheets := rules.DailyReport(p.Name, convs, now)
	xs := make([]tools.ExcelSheet, 0, len(sheets))
	for _, s := range sheets {
		xs = append(xs, tools.ExcelSheet{Name: s.Name, Headers: s.Headers, Rows: s.Rows})
	}
	path, err := tools.WriteExcelFile(filepath.Join(workspace, "exports"), "khach-facebook-"+p.Name+"-"+date, xs)
	if err != nil {
		slog.Warn("fbsales: daily report file not written", "page", p.Name, "error", err)
		_ = st.ReleaseDaily(ctx, date, p.PageID)
		return false
	}
	if !send(bus.OutboundMessage{
		Channel:  channel,
		ChatID:   chatID,
		Content:  rules.DailyCaption(p.Name, convs, now),
		Media:    []bus.MediaAttachment{{URL: path, ContentType: tools.ExcelMimeType}},
		Metadata: map[string]string{"group_id": chatID},
	}) {
		slog.Warn("fbsales: daily report not queued (send queue full); retrying next minute", "page", p.Name)
		_ = os.Remove(path)
		_ = st.ReleaseDaily(ctx, date, p.PageID)
		return false
	}
	slog.Info("fbsales: daily report sent", "page", p.Name, "date", date, "customers", len(convs), "file", path)
	return true
}

// startFBSalesKnowledge rebuilds the sales agent's knowledge every 15 minutes
// and writes it when it changed. The agent's context cache picks it up
// within its own refresh time.
func startFBSalesKnowledge(ctx context.Context, pgStores *store.Stores) {
	agentKey := strings.TrimSpace(os.Getenv(FBSalesAgentEnv))
	if agentKey == "" {
		agentKey = "tu-van-fb"
	}
	if pgStores.Agents == nil || pgStores.Memory == nil {
		return
	}
	src := knowledge.NewStoreSource(pgStores.SystemConfigs, pgStores.Memory, pgStores.Agents, store.MasterTenantID, "khoi-tam")
	r := knowledge.NewRefresher(src, 15*time.Minute, func(p knowledge.Pack) error {
		wctx := store.WithTenantID(ctx, store.MasterTenantID)
		ag, err := pgStores.Agents.GetByKey(wctx, agentKey)
		if err != nil || ag == nil {
			return fmt.Errorf("the sales agent %q is not set up: %v", agentKey, err)
		}
		content := "# TRI THỨC A&K TOWER\n\n{small}Tự cập nhật từ tài liệu dự án đã duyệt lúc " +
			p.BuiltAt.In(antcrm.Zone).Format("15:04 02/01/2006") + ". Không sửa tay — sửa ở kho tri thức của Khởi Tâm.{/small}\n\n" + p.Markdown
		if err := pgStores.Agents.SetAgentContextFile(wctx, ag.ID, fbSalesKnowledgeFile, content); err != nil {
			return fmt.Errorf("knowledge not written: %w", err)
		}
		slog.Info("fbsales: sales agent knowledge updated", "agent", agentKey, "chars", len(content), "sources", len(p.Sources), "notes", p.Notes)
		return nil
	})
	go r.Run(ctx)
}

// composeFBLead is the message the team reads in the group. crmLink is the
// customer's Ant CRM page when option B entered them ("" otherwise).
func composeFBLead(c *fbsales.Conversation, crmLink string) string {
	var b strings.Builder
	b.WriteString("📞 **Khách Facebook để lại số**")
	name := c.Name
	if name == "" {
		name = "(chưa rõ tên)"
	}
	fmt.Fprintf(&b, "\n• Tên Facebook: %s", name)
	fmt.Fprintf(&b, "\n• SĐT: **%s**", c.Phone)
	switch c.Source {
	case "ad":
		b.WriteString("\n• Nguồn: quảng cáo Messenger")
		writeFBLeadAd(&b, c)
	case "comment":
		b.WriteString("\n• Nguồn: bình luận bài viết")
	default:
		b.WriteString("\n• Nguồn: nhắn trang")
	}
	fmt.Fprintf(&b, "\n• Nhắn lần đầu: %s", c.FirstCustomerAt.In(antcrm.Zone).Format("15:04 02/01"))
	// Meta gives only the PSID, so the direct chat link exists once staff
	// pasted the conversation's link on the dashboard; until then, the inbox
	// and the name to search for.
	if chat := c.ChatLink(); chat != "" {
		fmt.Fprintf(&b, "\n• Chat: %s", chat)
	} else if inbox := fbsales.InboxURL(c.PageID); inbox != "" {
		fmt.Fprintf(&b, "\n• Hộp thư: %s (tìm tên: %s)", inbox, name)
	}
	if crmLink != "" {
		fmt.Fprintf(&b, "\n• Đã vào Ant CRM: %s", crmLink)
	}
	if len(c.Transcript) > 0 {
		b.WriteString("\n\n**Trò chuyện gần nhất:**")
		for _, line := range c.Transcript {
			b.WriteString("\n" + colorTranscriptLine(line))
		}
	}
	if c.LastHumanAt.IsZero() {
		b.WriteString("\n\n{small}Anh Thành, anh Pháp hoặc chị Mai giao khách này cho sale giúp em.{/small}")
	} else {
		b.WriteString("\n\n{small}Nhân viên đã trả lời khách trên trang — anh/chị xem khách đã có sale nhận chưa giúp em.{/small}")
	}
	return b.String()
}

// writeFBLeadAd says which ad the customer came from (owner, 10/12: "báo
// được là lấy từ video nào"): its name, campaign, ad set — two ads can share
// a name — and a link to watch it. Until Meta has told the name, the ID.
func writeFBLeadAd(b *strings.Builder, c *fbsales.Conversation) {
	ad := c.Ad
	if ad.Name == "" {
		if c.AdID != "" {
			fmt.Fprintf(b, " (mã QC %s)", c.AdID)
		}
		return
	}
	label := "Quảng cáo"
	if ad.Video {
		label = "Video"
	}
	fmt.Fprintf(b, "\n• %s: **%s**", label, ad.Name)
	if ad.Campaign != "" {
		fmt.Fprintf(b, "\n• Chiến dịch: %s", ad.Campaign)
	}
	if ad.AdSet != "" {
		fmt.Fprintf(b, "\n• Nhóm QC: %s", ad.AdSet)
	}
	if ad.Link != "" {
		fmt.Fprintf(b, "\n• Xem %s: %s", strings.ToLower(label), ad.Link)
	}
}

// colorTranscriptLine colours one transcript line for the Zalo group so the
// customer's and the staff's words stand out from the bot's (owner, 09/12):
// customer red, staff green, bot plain.
func colorTranscriptLine(line string) string {
	who, text, ok := strings.Cut(line, ": ")
	if !ok {
		return line
	}
	switch {
	case strings.HasPrefix(who, "Khách"):
		return "{red}**🙋 " + who + ":** " + text + "{/red}"
	case who == "Nhân viên":
		return "{green}**👤 Sale:** " + text + "{/green}"
	case who == "Bot":
		return "🤖 Bot: " + text
	}
	return line
}
