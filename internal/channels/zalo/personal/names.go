package personal

import (
	"context"
	"strings"
	"time"
)

// speakerNameFor is how long a looked-up name is trusted. Long enough that a
// busy group costs one lookup per person rather than one per message; short
// enough that linking an account, or correcting a name in the directory,
// shows within minutes.
const speakerNameFor = 10 * time.Minute

type cachedSpeaker struct {
	name  string // "" = this account is linked to nobody
	until time.Time
}

// speakerName is the name the model is shown for an account.
//
// A Zalo display name is whatever its owner typed: a nickname, a joke, an
// emoji, or somebody else's name altogether. Shown to the model as "who said
// this", it becomes how the bot addresses that person — in a task hand-over,
// in a report to their manager. So for an account the directory has linked to
// a person, the directory's name is shown instead. Everybody else keeps the
// only name there is for them: their own.
//
// This changes what people are CALLED, not what they may DO. Permissions
// follow the verified person the gateway resolves separately; nothing here
// feeds them.
func (c *Channel) speakerName(ctx context.Context, senderID, zaloName string) string {
	if senderID == "" {
		return zaloName
	}
	now := time.Now()
	if v, ok := c.speakerNames.Load(senderID); ok {
		if hit, ok := v.(cachedSpeaker); ok && now.Before(hit.until) {
			if hit.name != "" {
				return hit.name
			}
			return zaloName
		}
	}
	name := ""
	if c.BaseChannel == nil {
		return zaloName
	}
	if cc := c.ContactCollector(); cc != nil {
		if p, err := cc.ResolveTenantPerson(ctx, c.Type(), senderID); err == nil && p != nil && p.UserID != "" {
			// One line, no brackets: the name goes inside "[From: …]".
			name = strings.Join(strings.Fields(strings.NewReplacer("[", "", "]", "").Replace(p.DisplayName)), " ")
		}
	}
	c.speakerNames.Store(senderID, cachedSpeaker{name: name, until: now.Add(speakerNameFor)})
	if name != "" {
		return name
	}
	return zaloName
}
