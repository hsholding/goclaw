package pg

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// PGHeartbeatStore implements store.HeartbeatStore backed by Postgres.
type PGHeartbeatStore struct {
	db      *sql.DB
	mu      sync.Mutex
	onEvent func(store.HeartbeatEvent)

	// Due cache: reduces ListDue polling.
	dueCache    []store.AgentHeartbeat
	cacheLoaded bool
	cacheTime   time.Time
	cacheTTL    time.Duration
}

const defaultHeartbeatCacheTTL = 30 * time.Second

func NewPGHeartbeatStore(db *sql.DB) *PGHeartbeatStore {
	return &PGHeartbeatStore{db: db, cacheTTL: defaultHeartbeatCacheTTL}
}

func (s *PGHeartbeatStore) SetOnEvent(fn func(store.HeartbeatEvent)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onEvent = fn
}

func (s *PGHeartbeatStore) emitEvent(event store.HeartbeatEvent) {
	s.mu.Lock()
	fn := s.onEvent
	s.mu.Unlock()
	if fn != nil {
		fn(event)
	}
}

// InvalidateCache clears the due cache (called on config changes).
func (s *PGHeartbeatStore) InvalidateCache() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cacheLoaded = false
}

func (s *PGHeartbeatStore) Get(ctx context.Context, agentID uuid.UUID) (*store.AgentHeartbeat, error) {
	var hb store.AgentHeartbeat
	err := pkgSqlxDB.GetContext(ctx, &hb,
		`SELECT id, agent_id, enabled, interval_sec, prompt, provider_id, model,
		        isolated_session, light_context, ack_max_chars, max_retries,
		        active_hours_start, active_hours_end, timezone,
		        channel, chat_id,
		        next_run_at, last_run_at, last_status, last_error,
		        run_count, suppress_count, metadata, created_at, updated_at
		 FROM agent_heartbeats WHERE agent_id = $1`, agentID)
	if err != nil {
		return nil, err
	}
	return &hb, nil
}

func (s *PGHeartbeatStore) Upsert(ctx context.Context, hb *store.AgentHeartbeat) error {
	meta := hb.Metadata
	if meta == nil {
		meta = json.RawMessage("{}")
	}
	now := time.Now()
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO agent_heartbeats (agent_id, enabled, interval_sec, prompt, provider_id, model,
		        isolated_session, light_context, ack_max_chars, max_retries,
		        active_hours_start, active_hours_end, timezone,
		        channel, chat_id, next_run_at, metadata, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$18)
		 ON CONFLICT (agent_id) DO UPDATE SET
		        enabled = EXCLUDED.enabled,
		        interval_sec = EXCLUDED.interval_sec,
		        prompt = EXCLUDED.prompt,
		        provider_id = EXCLUDED.provider_id,
		        model = EXCLUDED.model,
		        isolated_session = EXCLUDED.isolated_session,
		        light_context = EXCLUDED.light_context,
		        ack_max_chars = EXCLUDED.ack_max_chars,
		        max_retries = EXCLUDED.max_retries,
		        active_hours_start = EXCLUDED.active_hours_start,
		        active_hours_end = EXCLUDED.active_hours_end,
		        timezone = EXCLUDED.timezone,
		        channel = EXCLUDED.channel,
		        chat_id = EXCLUDED.chat_id,
		        next_run_at = EXCLUDED.next_run_at,
		        metadata = EXCLUDED.metadata,
		        updated_at = EXCLUDED.updated_at
		 RETURNING id, created_at, updated_at`,
		hb.AgentID, hb.Enabled, hb.IntervalSec, hb.Prompt, hb.ProviderID, hb.Model,
		hb.IsolatedSession, hb.LightContext, hb.AckMaxChars, hb.MaxRetries,
		hb.ActiveHoursStart, hb.ActiveHoursEnd, hb.Timezone,
		hb.Channel, hb.ChatID, hb.NextRunAt, meta, now,
	).Scan(&hb.ID, &hb.CreatedAt, &hb.UpdatedAt)
	if err != nil {
		return err
	}
	s.InvalidateCache()
	return nil
}

func (s *PGHeartbeatStore) ListDue(ctx context.Context, now time.Time) ([]store.AgentHeartbeat, error) {
	s.mu.Lock()
	if s.cacheLoaded && time.Since(s.cacheTime) < s.cacheTTL {
		cached := s.dueCache
		s.mu.Unlock()
		// Filter in-memory for due items.
		var due []store.AgentHeartbeat
		for _, hb := range cached {
			if hb.NextRunAt != nil && !hb.NextRunAt.After(now) {
				due = append(due, hb)
			}
		}
		return due, nil
	}
	s.mu.Unlock()

	var all []store.AgentHeartbeat
	err := pkgSqlxDB.SelectContext(ctx, &all,
		`SELECT id, agent_id, enabled, interval_sec, prompt, provider_id, model,
		        isolated_session, light_context, ack_max_chars, max_retries,
		        active_hours_start, active_hours_end, timezone,
		        channel, chat_id,
		        next_run_at, last_run_at, last_status, last_error,
		        run_count, suppress_count, metadata, created_at, updated_at
		 FROM agent_heartbeats
		 WHERE enabled = true AND next_run_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}

	// Update cache.
	s.mu.Lock()
	s.dueCache = all
	s.cacheLoaded = true
	s.cacheTime = time.Now()
	s.mu.Unlock()

	// Filter for due.
	var due []store.AgentHeartbeat
	for _, hb := range all {
		if hb.NextRunAt != nil && !hb.NextRunAt.After(now) {
			due = append(due, hb)
		}
	}
	return due, nil
}

func (s *PGHeartbeatStore) UpdateState(ctx context.Context, id uuid.UUID, state store.HeartbeatState) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE agent_heartbeats SET
		        next_run_at = $2, last_run_at = $3, last_status = $4, last_error = $5,
		        run_count = $6, suppress_count = $7, updated_at = NOW()
		 WHERE id = $1`,
		id, state.NextRunAt, state.LastRunAt, state.LastStatus, state.LastError,
		state.RunCount, state.SuppressCount,
	)
	if err == nil {
		s.InvalidateCache() // ensure ListDue picks up new next_run_at immediately
	}
	return err
}

func (s *PGHeartbeatStore) Delete(ctx context.Context, agentID uuid.UUID) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM agent_heartbeats WHERE agent_id = $1`, agentID)
	if err == nil {
		s.InvalidateCache()
	}
	return err
}

// InsertLog records a heartbeat run execution.
func (s *PGHeartbeatStore) InsertLog(ctx context.Context, log *store.HeartbeatRunLog) error {
	meta := log.Metadata
	if meta == nil {
		meta = json.RawMessage("{}")
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO heartbeat_run_logs (heartbeat_id, agent_id, status, summary, error,
		        duration_ms, input_tokens, output_tokens, skip_reason, metadata, ran_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		log.HeartbeatID, log.AgentID, log.Status, log.Summary, log.Error,
		log.DurationMS, log.InputTokens, log.OutputTokens, log.SkipReason, meta, log.RanAt,
	)
	return err
}

func (s *PGHeartbeatStore) ListLogs(ctx context.Context, agentID uuid.UUID, limit, offset int) ([]store.HeartbeatRunLog, int, error) {
	if limit <= 0 {
		limit = 20
	}

	var total int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM heartbeat_run_logs WHERE agent_id = $1`, agentID,
	).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	var logs []store.HeartbeatRunLog
	err = pkgSqlxDB.SelectContext(ctx, &logs,
		`SELECT id, heartbeat_id, agent_id, status, summary, error,
		        duration_ms, input_tokens, output_tokens, skip_reason, metadata, ran_at, created_at
		 FROM heartbeat_run_logs WHERE agent_id = $1
		 ORDER BY ran_at DESC LIMIT $2 OFFSET $3`,
		agentID, limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}

// ListDeliveryTargets returns known delivery targets (channel, chatID, title, kind) from channel_contacts.
// Queries contacts with contact_type IN ('group','topic','user') for the given tenant.
// For topic contacts, chatID is built as senderID + ":topic:" + threadID.
func (s *PGHeartbeatStore) ListDeliveryTargets(ctx context.Context, tenantID uuid.UUID) ([]store.DeliveryTarget, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT cc.sender_id,
		        cc.thread_id,
		        cc.thread_type,
		        cc.channel_instance AS channel,
		        COALESCE(NULLIF(cc.metadata->>'display_title', ''), cc.display_name, cc.sender_id) AS title,
		        -- A user contact is a DM target even when it was last seen in a
		        -- group (peer_kind follows the latest message, not the contact).
		        CASE WHEN cc.contact_type = 'topic' THEN 'topic'
		             WHEN cc.contact_type = 'group' THEN 'group'
		             ELSE 'dm' END AS kind,
		        cc.channel_type,
		        COALESCE(cc.metadata->>'zalo_viewer_uid', '') AS bot_account,
		        COALESCE(cc.metadata->>'zalo_viewer_name', '') AS bot_name,
		        COALESCE(cc.metadata->>'zalo_global_id', '') AS account_key,
		        cc.first_seen_at,
		        cc.last_seen_at,
		        COALESCE(tu.user_id, '') AS person,
		        COALESCE(tu.display_name, '') AS person_name
		 FROM channel_contacts cc
		 LEFT JOIN tenant_users tu ON tu.id = cc.merged_id AND tu.tenant_id = cc.tenant_id
		 WHERE cc.tenant_id = $1
		   AND cc.contact_type IN ('group', 'topic', 'user')
		 ORDER BY cc.channel_instance, cc.display_name, cc.last_seen_at DESC`,
		tenantID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type row struct {
		target     store.DeliveryTarget
		accountKey string
		firstSeen  time.Time
		lastSeen   time.Time
		personable bool // linked user contact on a channel that resolves person targets
	}
	var all []row
	seen := make(map[string]bool)
	for rows.Next() {
		var senderID, title, kind, channelType, botAccount, botName, accountKey, person, personName string
		var threadID, threadType, channel *string
		var firstSeen, lastSeen sql.NullTime
		if err := rows.Scan(&senderID, &threadID, &threadType, &channel, &title, &kind,
			&channelType, &botAccount, &botName, &accountKey, &firstSeen, &lastSeen, &person, &personName); err != nil {
			return nil, err
		}
		if channel == nil {
			continue
		}
		chatID := senderID
		displayTitle := title
		if threadID != nil && *threadID != "" {
			chatID = senderID + ":topic:" + *threadID
			displayTitle = title + " > topic:" + *threadID
		}
		key := *channel + ":" + chatID
		if seen[key] {
			continue
		}
		seen[key] = true
		all = append(all, row{
			target: store.DeliveryTarget{
				Channel: *channel, ChatID: chatID, Title: displayTitle, Kind: kind,
				Person: person, PersonName: personName, BotAccount: botAccount, BotName: botName,
				BotCurrent: true,
			},
			accountKey: accountKey,
			firstSeen:  firstSeen.Time,
			lastSeen:   lastSeen.Time,
			personable: kind == "dm" && person != "" && store.SupportsPersonTarget(channelType),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Per channel, the bot account that produced the most recent contact
	// activity is the one the channel is logged in as now: only the live
	// account can see new messages. Bot names are stored per contact, so take
	// any known name for each account.
	currentBot := map[string]string{}
	currentAt := map[string]time.Time{}
	botNames := map[string]string{}
	for _, r := range all {
		if r.target.BotAccount == "" {
			continue
		}
		if r.target.BotName != "" {
			botNames[r.target.BotAccount] = r.target.BotName
		}
		if at, ok := currentAt[r.target.Channel]; !ok || r.lastSeen.After(at) {
			currentAt[r.target.Channel] = r.lastSeen
			currentBot[r.target.Channel] = r.target.BotAccount
		}
	}

	// A person's primary account is the one linked first. Accounts are told
	// apart by their stable platform key when there is one (the same account
	// seen from two bot accounts is still one account), else by chat ID.
	type personKey struct{ channel, person string }
	primary := map[personKey]string{}
	primaryAt := map[personKey]time.Time{}
	keyOf := func(r row) string {
		if r.accountKey != "" {
			return r.accountKey
		}
		return r.target.ChatID
	}
	for _, r := range all {
		if !r.personable {
			continue
		}
		pk := personKey{r.target.Channel, r.target.Person}
		if at, ok := primaryAt[pk]; !ok || r.firstSeen.Before(at) {
			primaryAt[pk] = r.firstSeen
			primary[pk] = keyOf(r)
		}
	}

	targets := make([]store.DeliveryTarget, 0, len(all))
	personTargetUsed := map[personKey]bool{}
	for _, r := range all {
		t := r.target
		if t.BotAccount != "" {
			if t.BotName == "" {
				t.BotName = botNames[t.BotAccount]
			}
			t.BotCurrent = currentBot[t.Channel] == t.BotAccount
		}
		if r.personable {
			pk := personKey{t.Channel, t.Person}
			if primary[pk] == keyOf(r) {
				t.NickRole = "primary"
				// Address the primary account by person on the live bot account:
				// the channel then picks the right ID itself, so the choice
				// survives a change of bot account.
				if t.BotCurrent && !personTargetUsed[pk] {
					personTargetUsed[pk] = true
					t.ChatID = store.PersonTargetPrefix + t.Person
				}
			} else {
				t.NickRole = "secondary"
			}
		}
		targets = append(targets, t)
	}
	// Deliverable targets first, then those of a bot account no longer in use.
	sort.SliceStable(targets, func(a, b int) bool {
		return targets[a].BotCurrent && !targets[b].BotCurrent
	})
	return targets, nil
}
