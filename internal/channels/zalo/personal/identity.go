package personal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// A Zalo uid is only valid for the account that sees it: the same person has
// a different uid under another bot account. The globalId is the same from
// every account, so it is what ties a person's contacts together across a
// change of bot account.
const (
	// Contact metadata keys.
	metaZaloGlobalID   = "zalo_global_id"
	metaZaloViewerUID  = "zalo_viewer_uid"  // bot account the contact's sender_id is relative to
	metaZaloViewerName = "zalo_viewer_name" // that bot account's display name, for labelling

	// identityLookupTimeout bounds the two profile calls made the first time a
	// sender is seen; the message is processed either way.
	identityLookupTimeout = 5 * time.Second
)

func (c *Channel) identitySyncEnabled() bool {
	return c.config.IdentitySync == nil || *c.config.IdentitySync
}

// syncIdentity runs once per sender per process. It stores the sender's
// verified globalId on the contact and, when the sender is not linked to a
// person yet, links them to the person an earlier contact with the same
// globalId was merged into (the same Zalo account seen from a previous bot
// account). It runs before the access policy check so a known person is
// recognised on their first message to a new bot account.
//
// The globalId comes from Zalo for the uid Zalo itself reported, and must
// decode back to that uid; nothing the sender types or names themselves is
// used. Any failure leaves the sender unlinked.
func (c *Channel) syncIdentity(ctx context.Context, senderID, senderName, peerKind string) {
	if !c.identitySyncEnabled() || senderID == "" {
		return
	}
	cc := c.ContactCollector()
	api := c.API()
	if cc == nil || api == nil {
		return
	}
	if _, done := c.identities.LoadOrStore(senderID, struct{}{}); done {
		return
	}

	lookupCtx, cancel := context.WithTimeout(ctx, identityLookupTimeout)
	defer cancel()
	gid, err := api.VerifiedGlobalID(lookupCtx, senderID)
	switch {
	case errors.Is(err, protocol.ErrIdentityAmbiguous):
		slog.Warn("security.zalo_identity_ambiguous", "channel", c.Name(), "sender_id", senderID)
		return
	case err != nil:
		// Transient: allow another attempt on the sender's next message.
		c.identities.Delete(senderID)
		slog.Debug("zalo_personal: identity lookup failed", "sender_id", senderID, "error", err)
		return
	case gid == "":
		return
	}

	metadata := map[string]string{metaZaloGlobalID: gid}
	if sess := c.session(); sess != nil && sess.UID != "" {
		metadata[metaZaloViewerUID] = sess.UID
		if name := c.ownDisplayName(ctx, sess.UID); name != "" {
			metadata[metaZaloViewerName] = name
		}
	}
	cc.RefreshContactWithMetadata(ctx, c.Type(), c.Name(), senderID, senderID, senderName, "", peerKind, "user", "", "", metadata)

	if person, err := cc.ResolveTenantPerson(ctx, c.Type(), senderID); err != nil || person != nil {
		return // already linked, or the directory is unreachable
	}
	userID, linked, err := cc.LinkContactByIdentity(ctx, c.Type(), senderID, metaZaloGlobalID, gid)
	if err != nil {
		slog.Warn("zalo_personal: identity relink failed", "sender_id", senderID, "error", err)
		return
	}
	if linked {
		slog.Info("security.zalo_identity_relinked", "channel", c.Name(), "sender_id", senderID, "tenant_user", userID)
	}
}

// personTargetPrefix marks an outbound chat ID that names a person in the
// directory ("person:HS0001") instead of a Zalo uid. A uid is only valid for
// one bot account, so a stored uid (a cron job's delivery target, a note in a
// book) goes stale, or points at somebody else, once the channel moves to
// another Zalo account. A person code does not.
const personTargetPrefix = store.PersonTargetPrefix

// resolvePersonTarget turns "person:<code>" into the uid that person has
// under the account this channel is logged in as. Any other chat ID is
// returned unchanged. Only a contact whose stored viewer uid is the current
// account is accepted, so a message never goes to a uid carried over from a
// previous bot account; when a person has several such accounts the most
// recently seen one is used.
func (c *Channel) resolvePersonTarget(ctx context.Context, chatID string) (string, error) {
	code, ok := strings.CutPrefix(chatID, personTargetPrefix)
	if !ok {
		return chatID, nil
	}
	code = strings.TrimSpace(code)
	cc := c.ContactCollector()
	sess := c.session()
	if code == "" || cc == nil || sess == nil {
		return "", fmt.Errorf("zalo_personal: cannot resolve recipient %q", chatID)
	}
	if store.TenantIDFromContext(ctx) == uuid.Nil {
		ctx = store.WithTenantID(ctx, c.TenantID())
	}
	senders, err := cc.ListSendersByPerson(ctx, c.Type(), code)
	if err != nil {
		return "", fmt.Errorf("zalo_personal: look up recipient %s: %w", code, err)
	}
	for _, s := range senders { // most recently seen first
		if s.Metadata[metaZaloViewerUID] == sess.UID && s.SenderID != "" {
			return s.SenderID, nil
		}
	}
	if len(senders) == 0 {
		return "", fmt.Errorf("zalo_personal: %s has no Zalo account linked in the directory; nothing was sent: %w", code, store.ErrPersonNoAccount)
	}
	return "", fmt.Errorf("zalo_personal: %s has not messaged this Zalo account yet, so their ID here is unknown; nothing was sent: %w", code, store.ErrPersonNotSeenHere)
}

// CanReachPerson reports whether a message addressed to a person code would
// find somebody, without sending anything.
//
// A sender that only queues a message learns nothing from the queue: the
// lookup happens later, here, and a failure at that point reaches nobody who
// can act on it. Asking first is what lets "Đã nhắn Huy" be true.
func (c *Channel) CanReachPerson(ctx context.Context, personCode string) error {
	_, err := c.resolvePersonTarget(ctx, personTargetPrefix+strings.TrimSpace(personCode))
	return err
}

// ownDisplayName returns the display name of the Zalo account the channel is
// logged in as, looked up once per account and cached ("" when unavailable).
func (c *Channel) ownDisplayName(ctx context.Context, ownUID string) string {
	if v, ok := c.ownNames.Load(ownUID); ok {
		name, _ := v.(string)
		return name
	}
	lookupCtx, cancel := context.WithTimeout(ctx, identityLookupTimeout)
	defer cancel()
	name := ""
	if info, err := c.ResolveMember(lookupCtx, "", ownUID); err == nil {
		name = info.DisplayName
		if name == "" {
			name = info.Username
		}
	} else {
		slog.Debug("zalo_personal: own profile lookup failed", "error", err)
	}
	name = channels.SanitizeDisplayName(name)
	c.ownNames.Store(ownUID, name)
	return name
}
