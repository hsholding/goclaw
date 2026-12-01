package personal

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/funreact"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// This file is the channel's side of "chế độ vui" (package funreact): in a
// group the owner switched it on for, the bot now and then drops a reaction
// on a message that did not address it.

// funGate spaces the reactions out, per channel and group.
var funGate = funreact.NewGate()

// funPeople remembers, per channel and account, whether the sender is one of
// the company's own people and whether they run the bot — one directory
// lookup per person every few minutes, not one per message.
var funPeople sync.Map

const funPersonFor = 10 * time.Minute

type funPerson struct {
	internal, owner bool
	until           time.Time
}

func (c *Channel) funWho(ctx context.Context, senderID string) (internal, owner bool) {
	k := c.Name() + "\x1f" + senderID
	now := time.Now()
	if v, ok := funPeople.Load(k); ok {
		if p, ok := v.(funPerson); ok && now.Before(p.until) {
			return p.internal, p.owner
		}
	}
	var p funPerson
	if cc := c.ContactCollector(); cc != nil {
		if vp, err := cc.ResolveTenantPerson(ctx, c.Type(), senderID); err == nil && vp != nil {
			p.internal = vp.Internal()
			p.owner = p.internal && funreact.IsOwnerLevel(vp.Level)
		}
	}
	p.until = now.Add(funPersonFor)
	funPeople.Store(k, p)
	return p.internal, p.owner
}

// maybeReactForFun is called for a group message the bot was not addressed
// in. It returns at once; the decision and the reaction happen off the
// inbound path.
func (c *Channel) maybeReactForFun(threadID, senderID string, msg protocol.TMessage) {
	st := funreact.Active()
	if st == nil || senderID == "" {
		return
	}
	ctx := store.WithTenantID(context.Background(), c.TenantID())
	g, ok := st.Get(ctx, c.Name(), threadID)
	if !ok {
		return
	}
	text := msg.Content.Text()
	att := msg.Content.ParseAttachment()
	image := att != nil && att.IsImage()
	if text == "" && att != nil {
		text = att.Title // a photo's caption
	}
	if strings.HasPrefix(strings.TrimSpace(text), "/") {
		return // a command, even one that missed the bot
	}
	if strings.TrimSpace(text) == "" && !image {
		return // a sticker, a call, a system notice
	}
	msgID, cliMsgID := msg.MsgID, msg.CliMsgID
	go func() {
		// Only the company's own people: a customer or a partner in the same
		// group does not get "?💢" from a bot.
		internal, owner := c.funWho(ctx, senderID)
		if !internal {
			return
		}
		r := funreact.DefaultRand
		if !funGate.Allow(time.Now(), c.Name()+"\x1f"+threadID, senderID, g.Level.Pace(), image, r) {
			return
		}
		pick, ok := funreact.Pick(text, image, owner, funreact.Table(), r)
		if !ok {
			return
		}
		time.AfterFunc(funreact.Delay(r), func() { c.sendFunReaction(threadID, msgID, cliMsgID, pick) })
	}()
}

// sendFunReaction drops the chosen reaction, unless the group was switched
// off while it waited.
func (c *Channel) sendFunReaction(threadID, msgID, cliMsgID string, pick funreact.Reaction) {
	ctx := store.WithTenantID(context.Background(), c.TenantID())
	if _, ok := funreact.Active().Get(ctx, c.Name(), threadID); !ok {
		return
	}
	if c.isOffline() {
		c.offline.mu.Lock()
		c.offline.outbox[threadID] = append(c.offline.outbox[threadID], "[reaction "+pick.Icon+" on "+msgID+"]")
		c.offline.mu.Unlock()
		return
	}
	sess := c.session()
	if sess == nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, sideCallTimeout)
	defer cancel()
	if err := protocol.AddReaction(rctx, sess, threadID, protocol.ThreadTypeGroup, msgID, cliMsgID, pick.Icon); err != nil {
		slog.Warn("zalo_personal: fun reaction failed", "group", threadID, "reaction", pick.Key, "error", err)
		return
	}
	slog.Info("zalo_personal: fun reaction", "group", threadID, "reaction", pick.Key)
}
