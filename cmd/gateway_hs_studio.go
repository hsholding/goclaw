package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/hsstudio"
	httpapi "github.com/nextlevelbuilder/goclaw/internal/http"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const (
	// HSStudioWebhookKeyEnv holds the key HS Studio sends as its bearer
	// token and signs each notice with. Its admin types the same key in at
	// Quản trị › Tự động hoá.
	HSStudioWebhookKeyEnv = "GOCLAW_HS_STUDIO_WEBHOOK_KEY"
	// HSStudioAdminEnv is the directory code of whoever hears about what
	// could not be delivered: no such person, not reachable, Drive failed,
	// a render failed, and the admin's test.
	HSStudioAdminEnv = "GOCLAW_HS_STUDIO_ADMIN"
)

// wireHSStudioNotices completes the HS Studio receiver once channels exist,
// for the same reason as wireAntCRMNotices. Left unwired, the receiver
// answers 503 and HS Studio keeps the notice for a retry.
func wireHSStudioNotices(h *httpapi.HSStudioWebhookHandler, msgBus *bus.MessageBus, channelMgr *channels.Manager, tenants store.TenantStore) {
	if h == nil {
		return
	}
	if msgBus == nil || channelMgr == nil || tenants == nil {
		slog.Warn("hs studio: no message bus, channel manager or directory; video notices will not be delivered")
		return
	}
	admin := strings.ToUpper(strings.TrimSpace(os.Getenv(HSStudioAdminEnv)))
	if admin == "" {
		slog.Warn("hs studio: " + HSStudioAdminEnv + " is not set; notices nobody could receive are only logged")
	}
	ledger := h.Ledger()
	n := &hsstudio.Notifier{
		Send:  hsStudioSender(msgBus, channelMgr),
		Staff: hsStudioStaff(channelMgr, tenants),
		Admin: admin,
		Claim: func(ctx context.Context, key string) (bool, error) {
			return ledger.Claim(ctx, store.AntCRMDelivery{
				DeliveryID: httpapi.HSStudioLedgerPrefix + key,
				Event:      httpapi.HSStudioLedgerPrefix + "thu-muc",
				ReceivedAt: time.Now(),
			})
		},
		Release: func(ctx context.Context, key string) {
			if err := ledger.Release(context.WithoutCancel(ctx), httpapi.HSStudioLedgerPrefix+key); err != nil {
				slog.Warn("hs studio: cannot forget the day folder", "error", err)
			}
		},
	}
	h.SetProcessor(n.Handle)
	slog.Info("hs studio: video notices wired", "admin_configured", admin != "")
}

// hsStudioChannel is the Zalo account the bot sends from, and its tenant.
func hsStudioChannel(channelMgr *channels.Manager) (string, error) {
	names := channelMgr.NamesByType(channels.TypeZaloPersonal)
	if len(names) == 0 {
		return "", errors.New("no zalo_personal channel is running")
	}
	return names[0], nil
}

// hsStudioSender messages a person by directory code from the bot's Zalo
// account. A person the bot can never reach comes back as
// *hsstudio.Unreachable; everything else is worth a retry.
func hsStudioSender(msgBus *bus.MessageBus, channelMgr *channels.Manager) func(context.Context, string, string) error {
	return func(ctx context.Context, personCode, text string) error {
		if personCode == "" || strings.TrimSpace(text) == "" {
			return errors.New("nothing to send")
		}
		channel, err := hsStudioChannel(channelMgr)
		if err != nil {
			return err
		}
		tenantID, _ := channelMgr.ChannelTenantID(channel)
		if ch, ok := channelMgr.GetChannel(channel); ok {
			if r, ok := ch.(interface {
				CanReachPerson(context.Context, string) error
			}); ok {
				if err := r.CanReachPerson(store.WithTenantID(ctx, tenantID), personCode); err != nil {
					if errors.Is(err, store.ErrPersonNoAccount) || errors.Is(err, store.ErrPersonNotSeenHere) {
						return &hsstudio.Unreachable{Reason: unreachableReason(err).Error()}
					}
					// The Zalo session is down, or the directory could
					// not be read: both pass.
					return err
				}
			}
		}
		if !msgBus.TryPublishOutbound(bus.OutboundMessage{
			Channel:  channel,
			ChatID:   store.PersonTargetPrefix + personCode,
			Content:  text,
			TenantID: tenantID,
		}) {
			return errors.New("hàng đợi gửi đang đầy")
		}
		return nil
	}
}

// hsStudioStaff lists the bot tenant's current internal staff: people with a
// level, not filed as external, not marked as having left.
func hsStudioStaff(channelMgr *channels.Manager, tenants store.TenantStore) func(context.Context) ([]hsstudio.Staff, error) {
	return func(ctx context.Context) ([]hsstudio.Staff, error) {
		channel, err := hsStudioChannel(channelMgr)
		if err != nil {
			return nil, err
		}
		tenantID, _ := channelMgr.ChannelTenantID(channel)
		rows, err := tenants.ListUsers(ctx, tenantID)
		if err != nil {
			return nil, fmt.Errorf("list directory: %w", err)
		}
		out := make([]hsstudio.Staff, 0, len(rows))
		for _, r := range rows {
			p := store.NewVerifiedPerson(r.UserID, r.DisplayName, r.Metadata)
			if !p.Internal() || p.Level == "" || strings.EqualFold(p.Level, store.LevelFormerStaff) {
				continue
			}
			name := p.DisplayName
			if name == "" {
				name = r.UserID
			}
			out = append(out, hsstudio.Staff{Code: r.UserID, Name: name})
		}
		return out, nil
	}
}
