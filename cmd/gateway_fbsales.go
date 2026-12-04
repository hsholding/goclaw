package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/facebook"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// FBSalesReportEnv is where a Facebook customer's phone number is reported,
// as "<channel>:<group chat id>" — the Zalo group "Admin A&K Tower", where anh
// Thành, anh Pháp or chị Mai hand the lead out (owner's decision, 04/12/2026).
const FBSalesReportEnv = "GOCLAW_FB_SALES_REPORT"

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

// startFBSales installs the selling rules for Facebook pages that turn them on
// in their channel config. Pages without "sales.enabled" are unaffected.
func startFBSales(pgStores *store.Stores, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	if pgStores == nil || pgStores.SystemConfigs == nil || msgBus == nil || channelMgr == nil {
		return
	}
	reportTo := strings.TrimSpace(os.Getenv(FBSalesReportEnv))
	channel, chatID, _ := strings.Cut(reportTo, ":")
	facebook.SetSalesBackend(&facebook.SalesBackend{
		Store: fbsales.NewStore(fbSalesKV{pgStores.SystemConfigs}),
		Rules: fbsales.DefaultRules(antcrm.Zone),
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
