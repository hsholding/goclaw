package pg

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const contactResolveCacheTTL = 60 * time.Second

// contactResolveEntry holds a cached tenant-user resolution result.
type contactResolveEntry struct {
	tenantUserID string                // empty = not merged
	person       *store.VerifiedPerson // nil = not merged (person lookups only)
	fetched      time.Time
}

// contactResolveCache is a TTL cache for contact→tenant-user resolution.
// Mirrors the pattern in config_permissions.go (permCacheTTL).
type contactResolveCache struct {
	mu    sync.RWMutex
	items map[string]contactResolveEntry // key: "tenantID:channelType:senderID"
}

func newContactResolveCache() *contactResolveCache {
	return &contactResolveCache{items: make(map[string]contactResolveEntry)}
}

func (c *contactResolveCache) get(key string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if entry, ok := c.items[key]; ok && time.Since(entry.fetched) < contactResolveCacheTTL {
		return entry.tenantUserID, true
	}
	return "", false
}

func (c *contactResolveCache) set(key, tenantUserID string) {
	c.mu.Lock()
	c.items[key] = contactResolveEntry{tenantUserID: tenantUserID, fetched: time.Now()}
	c.mu.Unlock()
}

// personKeyPrefix separates person entries from user-ID entries in the shared
// cache map, so both expire and are invalidated together.
const personKeyPrefix = "person:"

func (c *contactResolveCache) getPerson(key string) (*store.VerifiedPerson, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if entry, ok := c.items[personKeyPrefix+key]; ok && time.Since(entry.fetched) < contactResolveCacheTTL {
		return entry.person, true
	}
	return nil, false
}

func (c *contactResolveCache) setPerson(key string, p *store.VerifiedPerson) {
	c.mu.Lock()
	c.items[personKeyPrefix+key] = contactResolveEntry{person: p, fetched: time.Now()}
	c.mu.Unlock()
}

// InvalidateContactResolveCache clears all cached contact→tenant-user resolutions.
// Call after merge/unmerge operations.
func (s *PGContactStore) InvalidateContactResolveCache() {
	if s.resolveCache == nil {
		return
	}
	s.resolveCache.mu.Lock()
	s.resolveCache.items = make(map[string]contactResolveEntry)
	s.resolveCache.mu.Unlock()
}

// ResolveTenantUserID looks up a contact's merged tenant-user identity.
// Uses an in-memory cache with 60s TTL to avoid per-message DB queries.
func (s *PGContactStore) ResolveTenantUserID(ctx context.Context, channelType, senderID string) (string, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		return "", nil
	}
	cacheKey := tid.String() + ":" + channelType + ":" + senderID

	// Check cache.
	if s.resolveCache != nil {
		if resolved, ok := s.resolveCache.get(cacheKey); ok {
			return resolved, nil
		}
	}

	// Query DB: join channel_contacts → tenant_users via merged_id.
	var tenantUserID string
	err := s.db.QueryRowContext(ctx,
		`SELECT tu.user_id FROM channel_contacts cc
		 JOIN tenant_users tu ON cc.merged_id = tu.id
		 WHERE cc.tenant_id = $1 AND cc.channel_type = $2 AND cc.sender_id = $3
		 AND cc.merged_id IS NOT NULL`,
		tid, channelType, senderID,
	).Scan(&tenantUserID)

	if errors.Is(err, sql.ErrNoRows) {
		// Not merged — cache the negative result too.
		if s.resolveCache != nil {
			s.resolveCache.set(cacheKey, "")
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}

	// Cache positive result.
	if s.resolveCache != nil {
		s.resolveCache.set(cacheKey, tenantUserID)
	}
	return tenantUserID, nil
}

// ResolveTenantPerson looks up the tenant user a contact is merged into and
// returns the full person record (code, name, attributes) in one query.
// Returns (nil, nil) when the contact is not found or not merged. Shares the
// 60s TTL cache with ResolveTenantUserID.
func (s *PGContactStore) ResolveTenantPerson(ctx context.Context, channelType, senderID string) (*store.VerifiedPerson, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		return nil, nil
	}
	cacheKey := tid.String() + ":" + channelType + ":" + senderID
	if s.resolveCache != nil {
		if p, ok := s.resolveCache.getPerson(cacheKey); ok {
			return p, nil
		}
	}

	var (
		userID      string
		displayName sql.NullString
		metadata    []byte
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT tu.user_id, tu.display_name, tu.metadata FROM channel_contacts cc
		 JOIN tenant_users tu ON cc.merged_id = tu.id
		 WHERE cc.tenant_id = $1 AND cc.channel_type = $2 AND cc.sender_id = $3
		 AND cc.merged_id IS NOT NULL
		 LIMIT 1`,
		tid, channelType, senderID,
	).Scan(&userID, &displayName, &metadata)
	if errors.Is(err, sql.ErrNoRows) {
		if s.resolveCache != nil {
			s.resolveCache.setPerson(cacheKey, nil)
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var dn *string
	if displayName.Valid {
		dn = &displayName.String
	}
	person := store.NewVerifiedPerson(userID, dn, metadata)
	if s.resolveCache != nil {
		s.resolveCache.setPerson(cacheKey, person)
	}
	return person, nil
}

// LinkContactByIdentity merges the unmerged contact (channelType, senderID)
// into the tenant user that another contact carrying the same stable platform
// identity (metadata[identityKey] == identityValue) is merged into. Nothing is
// linked when that identity is unknown or maps to more than one tenant user.
// Returns the tenant user's user_id.
func (s *PGContactStore) LinkContactByIdentity(ctx context.Context, channelType, senderID, identityKey, identityValue string) (string, bool, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil || senderID == "" || identityKey == "" || identityValue == "" {
		return "", false, nil
	}
	var userID string
	err := s.db.QueryRowContext(ctx,
		`WITH src AS (
		   SELECT MIN(merged_id::text)::uuid AS merged_id
		   FROM channel_contacts
		   WHERE tenant_id = $1 AND channel_type = $2 AND merged_id IS NOT NULL
		     AND sender_id <> $3 AND metadata->>$4 = $5
		   HAVING COUNT(DISTINCT merged_id) = 1
		 ), upd AS (
		   UPDATE channel_contacts c SET merged_id = src.merged_id
		   FROM src
		   WHERE c.tenant_id = $1 AND c.channel_type = $2 AND c.sender_id = $3
		     AND c.merged_id IS NULL
		   RETURNING c.merged_id
		 )
		 SELECT tu.user_id FROM tenant_users tu
		 WHERE tu.id = (SELECT merged_id FROM upd LIMIT 1) AND tu.tenant_id = $1`,
		tid, channelType, senderID, identityKey, identityValue,
	).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	s.InvalidateContactResolveCache()
	return userID, true, nil
}

// ListSendersByPerson returns the user contacts of channelType merged into the
// tenant user identified by personUserID, most recently seen first.
func (s *PGContactStore) ListSendersByPerson(ctx context.Context, channelType, personUserID string) ([]store.PersonSender, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil || personUserID == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT cc.sender_id, cc.metadata, cc.last_seen_at
		 FROM channel_contacts cc
		 JOIN tenant_users tu ON cc.merged_id = tu.id
		 WHERE cc.tenant_id = $1 AND cc.channel_type = $2 AND cc.contact_type = 'user'
		   AND COALESCE(cc.thread_id, '') = '' AND tu.tenant_id = $1 AND tu.user_id = $3
		 ORDER BY cc.last_seen_at DESC
		 LIMIT 50`,
		tid, channelType, personUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []store.PersonSender
	for rows.Next() {
		var (
			ps  store.PersonSender
			raw []byte
		)
		if err := rows.Scan(&ps.SenderID, &raw, &ps.LastSeenAt); err != nil {
			return nil, err
		}
		ps.Metadata = map[string]string{}
		if len(raw) > 0 {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				for k, v := range m {
					if str, ok := v.(string); ok {
						ps.Metadata[k] = str
					}
				}
			}
		}
		out = append(out, ps)
	}
	return out, rows.Err()
}
