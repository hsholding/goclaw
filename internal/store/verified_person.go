package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Keys of tenant_users.metadata that describe a person. They are the
// attributes later access rules key on; the person's identity itself is
// tenant_users.user_id (an operator-assigned code, never a platform ID).
const (
	PersonMetaTitle      = "title"
	PersonMetaDepartment = "department"
	PersonMetaLevel      = "level"
	// PersonMetaExternal marks somebody who is in the directory but is not
	// part of the organisation. Its value is the group they are filed under
	// ("ban-be", "doi-tac", ...). Absent means an internal person.
	PersonMetaExternal = "external"
)

// personAttributeKeys are the metadata keys read and written as person
// attributes.
var personAttributeKeys = []string{PersonMetaTitle, PersonMetaDepartment, PersonMetaLevel, PersonMetaExternal}

// ExternalGroups are the groups offered for external people. The group is
// only a label for the operator: every external person gets the same rules.
var ExternalGroups = []string{"ban-be", "doi-tac", "cong-dong", "gia-dinh"}

// ValidExternalGroup reports whether group is empty (an internal person) or a
// well-formed group slug, the same shape as a level.
func ValidExternalGroup(group string) bool { return ValidPersonLevel(group) }

// maxPersonLevelLen bounds a level slug.
const maxPersonLevelLen = 32

// ValidPersonLevel reports whether level is empty (unset) or a well-formed
// level slug: lowercase ASCII letters and digits, with single hyphens or
// underscores between them (for example "owner", "ceo", "quan-ly").
//
// The scale itself is the tenant's own: which levels exist and what each may
// do is defined in the agent's operating rules, so only the shape is checked
// here. The free-text title is for addressing the person only.
func ValidPersonLevel(level string) bool {
	if level == "" {
		return true
	}
	if len(level) > maxPersonLevelLen {
		return false
	}
	prevSep := true // a slug must not start with a separator
	for i := 0; i < len(level); i++ {
		c := level[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			prevSep = false
		case c == '-' || c == '_':
			if prevSep {
				return false
			}
			prevSep = true
		default:
			return false
		}
	}
	return !prevSep // nor end with one
}

// VerifiedPerson is the tenant user a channel sender is linked to through a
// contact merge (channel_contacts.merged_id → tenant_users). It is resolved by
// the system from the sender ID the platform reports, never from a display
// name or from message content.
type VerifiedPerson struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name,omitempty"`
	Title       string `json:"title,omitempty"`
	Department  string `json:"department,omitempty"`
	Level       string `json:"level,omitempty"`
	// ExternalGroup is set for somebody outside the organisation and names
	// the group they are filed under. Empty means an internal person.
	ExternalGroup string `json:"external_group,omitempty"`
}

// Internal reports whether the person belongs to the organisation. Access to
// the organisation's own systems (the CRM, its API) is for internal people
// only. A nil person is not internal.
func (p *VerifiedPerson) Internal() bool {
	return p != nil && p.UserID != "" && p.ExternalGroup == ""
}

// NewVerifiedPerson builds a VerifiedPerson from a tenant_users row. Unknown
// or malformed metadata is ignored; an unknown level is dropped, and an
// external person never carries a level.
func NewVerifiedPerson(userID string, displayName *string, metadata json.RawMessage) *VerifiedPerson {
	p := &VerifiedPerson{UserID: userID}
	if displayName != nil {
		p.DisplayName = strings.TrimSpace(*displayName)
	}
	attrs := PersonAttributes(metadata)
	p.Title = attrs[PersonMetaTitle]
	p.Department = attrs[PersonMetaDepartment]
	if lvl := attrs[PersonMetaLevel]; ValidPersonLevel(lvl) {
		p.Level = lvl
	}
	if ext, set := attrs[PersonMetaExternal]; set {
		// A malformed group still means "external": the flag must fail closed.
		if !ValidExternalGroup(ext) {
			ext = "external"
		}
		p.ExternalGroup = ext
		// A company rank means nothing for an outsider, and every rank-based
		// rule must see them as having none.
		p.Level = ""
	}
	return p
}

// PersonAttributes extracts the person attribute keys from tenant_users
// metadata. Non-string values and other keys are skipped.
func PersonAttributes(metadata json.RawMessage) map[string]string {
	out := map[string]string{}
	if len(metadata) == 0 {
		return out
	}
	var raw map[string]any
	if err := json.Unmarshal(metadata, &raw); err != nil {
		return out
	}
	for _, key := range personAttributeKeys {
		if s, ok := raw[key].(string); ok {
			if s = strings.TrimSpace(s); s != "" {
				out[key] = s
			}
		}
	}
	return out
}

// MergePersonAttributes applies attrs onto existing tenant_users metadata,
// preserving unrelated keys. An empty value removes the key. Only the person
// attribute keys are accepted.
func MergePersonAttributes(metadata json.RawMessage, attrs map[string]string) (json.RawMessage, error) {
	raw := map[string]any{}
	if len(metadata) > 0 {
		if err := json.Unmarshal(metadata, &raw); err != nil {
			raw = map[string]any{}
		}
	}
	for _, key := range personAttributeKeys {
		v, ok := attrs[key]
		if !ok {
			continue
		}
		if v = strings.TrimSpace(v); v == "" {
			delete(raw, key)
		} else {
			raw[key] = v
		}
	}
	return json.Marshal(raw)
}

// ContactPersonResolver is an optional ContactStore extension that resolves a
// sender to the full person record in one query. Callers fall back to
// ContactStore.ResolveTenantUserID when a store does not provide it.
type ContactPersonResolver interface {
	// ResolveTenantPerson returns (nil, nil) when the sender is not merged.
	ResolveTenantPerson(ctx context.Context, channelType, senderID string) (*VerifiedPerson, error)
}

// ContactIdentityLinker is an optional ContactStore extension for platforms
// whose sender IDs are only valid for one bot account (Zalo personal: a uid is
// relative to the logged-in account). Such a channel stores a stable platform
// identity in the contact metadata and uses it to carry a merge over to the
// new sender ID the same account gets under another bot account.
type ContactIdentityLinker interface {
	// LinkContactByIdentity merges the still-unmerged contact
	// (channelType, senderID) into the tenant user that another contact of the
	// same channel type with metadata[identityKey] == identityValue is merged
	// into. It links nothing when no such contact exists or when the identity
	// maps to more than one tenant user. Returns the tenant user's user_id.
	LinkContactByIdentity(ctx context.Context, channelType, senderID, identityKey, identityValue string) (userID string, linked bool, err error)
}

// Why a person named by code cannot be messaged. Returned by a channel's
// reachability check so a caller can say which it is — the two send the
// owner to different fixes.
var (
	// ErrPersonNoAccount: nobody has linked an account to this person.
	ErrPersonNoAccount = errors.New("no account linked to this person")
	// ErrPersonNotSeenHere: they are linked, but under a bot account other
	// than the one now logged in, so their ID here is unknown.
	ErrPersonNotSeenHere = errors.New("this person has not messaged the current bot account")
)

// PersonTargetPrefix marks an outbound chat ID that names a person in the
// directory ("person:HS0001") instead of a platform ID. The channel resolves
// it to the account that person currently has on that channel.
const PersonTargetPrefix = "person:"

// SupportsPersonTarget reports whether channels of this type resolve
// "person:<code>" chat IDs. Only offer such targets for these channel types.
func SupportsPersonTarget(channelType string) bool {
	return channelType == "zalo_personal"
}

// PersonSender is one channel account (contact) of a person.
type PersonSender struct {
	SenderID   string
	Metadata   map[string]string
	LastSeenAt time.Time
}

// ContactPersonSenders is an optional ContactStore extension listing the
// accounts a person is reachable on, so an outbound message can be addressed
// to the person instead of to a platform ID that changes with the bot account.
type ContactPersonSenders interface {
	// ListSendersByPerson returns the user contacts of channelType merged into
	// the tenant user with the given user_id, most recently seen first.
	ListSendersByPerson(ctx context.Context, channelType, personUserID string) ([]PersonSender, error)
}

// TenantUserProfileStore is an optional TenantStore extension for editing a
// tenant user's display name and metadata.
type TenantUserProfileStore interface {
	// SetTenantUserProfile updates one tenant_users row scoped to tenantID.
	// A nil displayName leaves the name unchanged. Returns sql.ErrNoRows when
	// the row does not exist in that tenant.
	SetTenantUserProfile(ctx context.Context, tenantID, id uuid.UUID, displayName *string, metadata json.RawMessage) (*TenantUserData, error)
}
