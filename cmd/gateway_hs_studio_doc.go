package cmd

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
	httpapi "github.com/nextlevelbuilder/goclaw/internal/http"
	"github.com/nextlevelbuilder/goclaw/internal/sessions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Settings for the A&K document HS Studio pulls (package
// hsstudio/kienthuc), asked for by the owner on 2026-11-27.
const (
	// HSStudioDocEnv switches it on.
	HSStudioDocEnv = "GOCLAW_HS_STUDIO_DOC"
	// HSStudioDocOwnerEnv is who approves each day's draft (directory code).
	// Defaults to GOCLAW_HS_STUDIO_ADMIN.
	HSStudioDocOwnerEnv = "GOCLAW_HS_STUDIO_DOC_OWNER"
	// HSStudioDocSlugsEnv lists HS Studio's names for A&K Tower.
	HSStudioDocSlugsEnv = "GOCLAW_HS_STUDIO_DOC_SLUGS"
	// HSStudioDocSeedEnv is a markdown file with the fixed sections
	// ("## Name" headings), read once when there are none yet.
	HSStudioDocSeedEnv = "GOCLAW_HS_STUDIO_DOC_SEED"
)

const hsStudioDocDefaultSlugs = "a-k,ak,ak-tower,a-k-tower,aktower"

var (
	hsStudioDocOnce sync.Once
	hsStudioDocInst *kienthuc.Doc
)

// hsStudioDoc is the one document of this gateway, or nil when it is off.
// The HTTP mount, the tool and the morning job all share it.
func hsStudioDoc(configs store.SystemConfigStore) *kienthuc.Doc {
	hsStudioDocOnce.Do(func() {
		if !envIsTrue(HSStudioDocEnv) || configs == nil {
			return
		}
		owner := strings.ToUpper(envOr(HSStudioDocOwnerEnv, HSStudioAdminEnv))
		if owner == "" {
			slog.Warn("hs studio doc: " + HSStudioDocOwnerEnv + " (who approves) is not set; the document is off")
			return
		}
		d := kienthuc.New(leadsKV{configs}, owner, antcrm.Zone)
		if cart := newAKCartTool(); cart != nil {
			d.Units = cart.OpenUnits
		} else {
			slog.Warn("hs studio doc: the A&K cart is not connected; the cart section stays empty")
		}
		ctx := context.Background()
		if path := strings.TrimSpace(os.Getenv(HSStudioDocSeedEnv)); path != "" {
			if raw, err := os.ReadFile(path); err != nil {
				slog.Warn("hs studio doc: cannot read the seed file", "path", path, "error", err)
			} else if seeded, err := d.Seed(ctx, kienthuc.ParseSections(string(raw))); err != nil {
				slog.Warn("hs studio doc: cannot seed the fixed sections", "error", err)
			} else if seeded {
				slog.Info("hs studio doc: fixed sections seeded", "path", path)
			}
		}
		if err := d.Load(ctx); err != nil {
			slog.Warn("hs studio doc: cannot read the stored document", "error", err)
		}
		hsStudioDocInst = d
		slog.Info("hs studio doc: on", "owner", owner, "approved", d.Served() != nil)
	})
	return hsStudioDocInst
}

// newHSStudioDocHandler is the pull endpoint, mounted whenever the document
// is on. It answers 503 until a key is set and a version approved.
func newHSStudioDocHandler(configs store.SystemConfigStore) *httpapi.HSStudioDocHandler {
	d := hsStudioDoc(configs)
	if d == nil {
		return nil
	}
	raw := strings.TrimSpace(os.Getenv(HSStudioDocSlugsEnv))
	if raw == "" {
		raw = hsStudioDocDefaultSlugs
	}
	slugs := strings.Split(raw, ",")
	return httpapi.NewHSStudioDocHandler(strings.TrimSpace(os.Getenv(HSStudioWebhookKeyEnv)), slugs, d)
}

// newHSStudioDocTool is the owner's tool over the document.
func newHSStudioDocTool(configs store.SystemConfigStore) *tools.HSStudioDocTool {
	d := hsStudioDoc(configs)
	if d == nil {
		return nil
	}
	return tools.NewHSStudioDocTool(tools.HSStudioDocDeps{Doc: d, Probe: tools.ProbeArticle})
}

// startHSStudioDoc starts the morning draft once channels are up: the draft
// goes to the owner from the bot's Zalo account, and his chat session gets a
// note so his "duyệt" is understood.
func startHSStudioDoc(ctx context.Context, pgStores *store.Stores, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	if pgStores == nil || msgBus == nil || channelMgr == nil {
		return
	}
	d := hsStudioDoc(pgStores.SystemConfigs)
	if d == nil {
		return
	}
	send := hsStudioSender(msgBus, channelMgr)
	note := leadsSessionNoter(pgStores.Sessions, channelMgr)
	senders, _ := pgStores.Contacts.(store.ContactPersonSenders)
	d.Send = func(ctx context.Context, code, text string) error {
		if err := send(ctx, code, text); err != nil {
			return err
		}
		if note == nil || senders == nil {
			return nil
		}
		accounts, err := senders.ListSendersByPerson(store.WithTenantID(ctx, store.MasterTenantID), channels.TypeZaloPersonal, code)
		if err != nil || len(accounts) == 0 {
			return nil
		}
		if names := channelMgr.NamesByType(channels.TypeZaloPersonal); len(names) > 0 {
			note(ctx, names[0], sessions.PeerDirect, accounts[0].SenderID,
				"[System note: the bot sent the message below to this person by itself: the daily draft of the A&K document HS Studio pulls. "+
					"If they answer \"duyệt\", \"ok\" or \"đồng ý\" to it, call hs_studio_doc action=approve. "+
					"If they ask to drop a news item or change a section, use hs_studio_doc (remove_news, or show then set_section) "+
					"and show them the updated draft the tool returns. If they ask to see the document, use action=show.]", text)
		}
		return nil
	}
	go d.Run(ctx)
}
