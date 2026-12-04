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

// startFBSales installs the selling rules for Facebook pages that turn them on
// in their channel config. Pages without "sales.enabled" are unaffected.
func startFBSales(ctx context.Context, pgStores *store.Stores, salesStore *fbsales.Store, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	if salesStore == nil || msgBus == nil || channelMgr == nil {
		return
	}
	reportTo := strings.TrimSpace(os.Getenv(FBSalesReportEnv))
	channel, chatID, _ := strings.Cut(reportTo, ":")
	facebook.SetSalesBackend(&facebook.SalesBackend{
		Store: salesStore,
		Rules: fbSalesRules(),
		ReportPhone: func(ctx context.Context, pageName string, c *fbsales.Conversation) error {
			if channel == "" || chatID == "" {
				return fmt.Errorf("no report group set (%s)", FBSalesReportEnv)
			}
			tenantID, _ := channelMgr.ChannelTenantID(channel)
			if !msgBus.TryPublishOutbound(bus.OutboundMessage{
				Channel:  channel,
				ChatID:   chatID,
				Content:  composeFBLead(c),
				TenantID: tenantID,
				Metadata: map[string]string{"group_id": chatID},
			}) {
				return fmt.Errorf("the send queue is full")
			}
			slog.Info("fbsales: phone number reported", "page", pageName, "psid", c.PSID)
			return nil
		},
	})
	slog.Info("fbsales: selling rules ready for Facebook pages", "report_to", reportTo)
	startFBSalesKnowledge(ctx, pgStores)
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

// composeFBLead is the message the team reads in the group.
func composeFBLead(c *fbsales.Conversation) string {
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
		if c.AdID != "" {
			fmt.Fprintf(&b, " (mã QC %s)", c.AdID)
		}
	case "comment":
		b.WriteString("\n• Nguồn: bình luận bài viết")
	default:
		b.WriteString("\n• Nguồn: nhắn trang")
	}
	fmt.Fprintf(&b, "\n• Nhắn lần đầu: %s", c.FirstCustomerAt.In(antcrm.Zone).Format("15:04 02/01"))
	if len(c.Transcript) > 0 {
		b.WriteString("\n\n**Trò chuyện gần nhất:**")
		for _, line := range c.Transcript {
			fmt.Fprintf(&b, "\n%s", line)
		}
	}
	b.WriteString("\n\n{small}Anh Thành, anh Pháp hoặc chị Mai giao khách này cho sale giúp em.{/small}")
	return b.String()
}
