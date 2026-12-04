package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	httpapi "github.com/nextlevelbuilder/goclaw/internal/http"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Environment switches for staff tasks — work people in the company give each
// other, as opposed to work a team lead hands to its agents.
const (
	// StaffTasksEnabledEnv turns the feature on. It is off by default: a
	// gateway that does not want a shared task list should not grow a team
	// row or an extra tool in every agent's prompt.
	StaffTasksEnabledEnv = "GOCLAW_STAFF_TASKS"
	// StaffTaskTeamNameEnv names the container the tasks are filed under.
	StaffTaskTeamNameEnv = "GOCLAW_STAFF_TASK_TEAM_NAME"
	// StaffTaskNotifyEnv lets the bot message a person when work is assigned
	// to them. Separate from the feature switch, and off by default, because
	// messaging somebody unprompted is a decision the owner makes once and
	// explicitly — recording a task is not permission to go talk to people.
	StaffTaskNotifyEnv = "GOCLAW_STAFF_TASK_NOTIFY"
)

const defaultStaffTaskTeamName = "Staff Tasks"

func envIsTrue(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// staffTasksEnabled reports whether the shared person-to-person task list is
// switched on for this gateway.
func staffTasksEnabled() bool { return envIsTrue(StaffTasksEnabledEnv) }

func staffTaskTeamName() string {
	if n := strings.TrimSpace(os.Getenv(StaffTaskTeamNameEnv)); n != "" {
		return n
	}
	return defaultStaffTaskTeamName
}

// staffTeamResolver finds, and on first use creates, the team that person
// tasks are filed under — one per tenant.
//
// The table requires every task to name a team, but people are not members of
// one: the team is only a container. Resolution is serialised so that two
// conversations starting at the same moment cannot create two containers and
// split the company's task list in half.
type staffTeamResolver struct {
	teams    store.TeamStore
	mu       sync.Mutex
	byTenant map[uuid.UUID]uuid.UUID
}

func newStaffTeamResolver(teams store.TeamStore) *staffTeamResolver {
	return &staffTeamResolver{teams: teams, byTenant: map[uuid.UUID]uuid.UUID{}}
}

func (r *staffTeamResolver) resolve(ctx context.Context) (uuid.UUID, error) {
	tenantID := store.TenantIDFromContext(ctx)
	agentID := store.AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return uuid.Nil, fmt.Errorf("no agent in context")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if id, ok := r.byTenant[tenantID]; ok {
		return id, nil
	}

	// Reuse whatever team this agent already belongs to rather than adding a
	// second one beside it.
	if team, err := r.teams.GetTeamForAgent(ctx, agentID); err == nil && team != nil {
		r.byTenant[tenantID] = team.ID
		return team.ID, nil
	}

	team := &store.TeamData{
		Name:        staffTaskTeamName(),
		LeadAgentID: agentID,
		Description: "Work people in the company give each other.",
		Status:      store.TeamStatusActive,
	}
	if err := r.teams.CreateTeam(ctx, team); err != nil {
		return uuid.Nil, fmt.Errorf("create the task container: %w", err)
	}
	slog.Info("staff tasks: created the task container",
		"team_id", team.ID, "name", team.Name, "tenant_id", tenantID)
	r.byTenant[tenantID] = team.ID
	return team.ID, nil
}

// StaffTaskAccess is everything needed to read the shared task list outside
// the agent loop — the /viec chat command answers from it directly, so a
// person asking what is on their plate does not spend a model turn on it.
type StaffTaskAccess struct {
	Teams       store.TeamStore
	ListPeople  func(ctx context.Context, tenantID uuid.UUID) ([]store.TenantUserData, error)
	ResolveTeam func(ctx context.Context) (uuid.UUID, error)
}

// staffAccess is set once while tools are registered and read by the chat
// command handler. It is nil whenever the feature is switched off, which is
// how every reader tells that there is no task list to consult.
var staffAccess atomic.Pointer[StaffTaskAccess]

func setStaffTaskAccess(a *StaffTaskAccess) { staffAccess.Store(a) }

func currentStaffTaskAccess() *StaffTaskAccess { return staffAccess.Load() }

// sharedStaffTeamResolver returns the one resolver for this process, so the
// tool and the chat command cannot each create a container team of their own
// and split the company's task list in two.
var (
	staffTeamOnce   sync.Once
	staffTeamShared *staffTeamResolver
)

func sharedStaffTeamResolver(teams store.TeamStore) *staffTeamResolver {
	staffTeamOnce.Do(func() { staffTeamShared = newStaffTeamResolver(teams) })
	return staffTeamShared
}

// staffTaskNotifier returns the function that tells a person they have been
// given work, or nil when the gateway is configured to stay quiet.
//
// The message goes out on the channel the task was recorded on, addressed to
// the person rather than to a platform ID, so it still reaches them if the
// bot's own account changes. Channels that cannot resolve a person are not
// messaged at all rather than guessed at.
func staffTaskNotifier(msgBus *bus.MessageBus) func(context.Context, string, string) error {
	if msgBus == nil || !envIsTrue(StaffTaskNotifyEnv) {
		return nil
	}
	return func(ctx context.Context, personCode, text string) error {
		channel := tools.ToolChannelFromCtx(ctx)
		channelType := tools.ToolChannelTypeFromCtx(ctx)
		if channel == "" || !store.SupportsPersonTarget(channelType) {
			return fmt.Errorf("cannot reach a person on channel type %q", channelType)
		}
		ok := msgBus.TryPublishOutbound(bus.OutboundMessage{
			Channel:  channel,
			ChatID:   store.PersonTargetPrefix + personCode,
			Content:  text,
			TenantID: store.TenantIDFromContext(ctx),
		})
		if !ok {
			return fmt.Errorf("the outbound queue is full")
		}
		return nil
	}
}

// AntCRMWebhookSecretEnv holds the shared secret Ant CRM signs its webhook
// deliveries with. Without it the receiver is not mounted at all: an endpoint
// that can only refuse is worse than none, because it looks available.
const AntCRMWebhookSecretEnv = "GOCLAW_ANTCRM_WEBHOOK_SECRET"

// Ant CRM read access. Both must be set for the CRM tool to be registered;
// without them Khởi Tâm simply has no CRM tool, which is clearer than one
// that fails on every call.
const (
	AntCRMBaseURLEnv = "GOCLAW_ANTCRM_BASE_URL"
	AntCRMAPIKeyEnv  = "GOCLAW_ANTCRM_API_KEY"
)

// newAntCRMClient builds the CRM client, or nil when this gateway is not
// connected to a CRM.
func newAntCRMClient() *antcrm.Client {
	base := strings.TrimSpace(os.Getenv(AntCRMBaseURLEnv))
	key := strings.TrimSpace(os.Getenv(AntCRMAPIKeyEnv))
	if base == "" || key == "" {
		return nil
	}
	if !antcrm.SafeBaseURL(base) {
		// Refused rather than warned about: every call would carry the API
		// key over a connection anybody on the path can read.
		slog.Error("security.antcrm.unsafe_base_url",
			"reason", "the CRM base URL must be https (http is allowed only to localhost); CRM tools are off")
		return nil
	}
	return antcrm.NewClient(base, key)
}

// antCRMPersonSender returns a function that messages a person on Zalo by
// their HS code, for notices that did not come from any conversation.
//
// The channel is resolved at SEND time, not here. Channels start after the
// HTTP wiring runs, and a channel can reconnect under a new instance later —
// resolving once at start-up produced a sender that silently reached nobody.
func antCRMPersonSender(msgBus *bus.MessageBus, channelMgr *channels.Manager) antcrm.SendFunc {
	if msgBus == nil || channelMgr == nil {
		return nil
	}
	return func(ctx context.Context, personCode, text string) error {
		if personCode == "" || strings.TrimSpace(text) == "" {
			return fmt.Errorf("nothing to send")
		}
		names := channelMgr.NamesByType(channels.TypeZaloPersonal)
		if len(names) == 0 {
			return fmt.Errorf("no zalo_personal channel is running")
		}
		channel := names[0]
		tenantID, _ := channelMgr.ChannelTenantID(channel)
		// Queuing is not delivering. The channel works out who "person:HS…"
		// is only when it sends, and a failure there is logged and seen by
		// nobody — so the person who made the change was told "đã nhắn" about
		// a message that went nowhere. Ask the channel before queuing.
		if ch, ok := channelMgr.GetChannel(channel); ok {
			if r, ok := ch.(interface {
				CanReachPerson(context.Context, string) error
			}); ok {
				if err := r.CanReachPerson(ctx, personCode); err != nil {
					return unreachableReason(err)
				}
			}
		}
		if !msgBus.TryPublishOutbound(bus.OutboundMessage{
			Channel:  channel,
			ChatID:   store.PersonTargetPrefix + personCode,
			Content:  text,
			TenantID: tenantID,
		}) {
			return fmt.Errorf("hàng đợi gửi đang đầy")
		}
		return nil
	}
}

// unreachableReason words a failed reachability check for the person who
// will read it in a chat — it ends up after "Chưa nhắn được <tên>".
func unreachableReason(err error) error {
	switch {
	case errors.Is(err, store.ErrPersonNoAccount):
		return fmt.Errorf("chưa nối nick Zalo với bot")
	case errors.Is(err, store.ErrPersonNotSeenHere):
		return fmt.Errorf("chưa từng nhắn cho nick bot hiện tại")
	default:
		return fmt.Errorf("không tìm được nick Zalo")
	}
}

// wireAntCRMNotices completes the webhook receiver once the channel manager
// exists.
//
// It is a separate step, not part of the HTTP wiring, because channels are
// created after the HTTP handlers are. Doing it in one place produced a
// receiver that accepted deliveries and told nobody — and said nothing about
// it, which is the worst shape for a bug to have.
func wireAntCRMNotices(h *httpapi.AntCRMWebhookHandler, msgBus *bus.MessageBus, channelMgr *channels.Manager, contacts store.ContactStore) {
	if h == nil {
		return
	}
	send := antCRMPersonSender(msgBus, channelMgr)
	if send == nil {
		slog.Warn("ant crm: no message bus or channel manager; CRM notices will not be delivered")
		return
	}
	ownKey := ""
	var nextTask func(context.Context, string, string) *antcrm.Task
	if crm := newAntCRMClient(); crm != nil {
		if id, err := crm.Probe(context.Background()); err == nil {
			ownKey = id.APIKey.ID
			warnExcessAntCRMScopes(id)
			if antCRMTasksReady(id) {
				// After somebody finishes a task on the CRM screen, point
				// them at the next one — read as that person, so it is
				// their own list and nobody else's.
				nextTask = func(ctx context.Context, person, finishedID string) *antcrm.Task {
					d, err := crm.Digest(ctx, person, "")
					if err != nil {
						slog.Warn("ant crm: cannot read what comes next", "person", person, "error", err)
						return nil
					}
					return d.Next(finishedID)
				}
			}
		} else {
			// Without it the gateway cannot tell its own work from a person's,
			// and would answer the person who just gave it an order.
			slog.Warn("ant crm: cannot read own key id; own-work detection is off", "error", err)
		}
	}
	notifier := antcrm.NewNotifier(send, ownKey)
	// Asking goes through the agent, so the question and the answer stay in
	// the salesperson's own conversation.
	notifier.Ask = antCRMAsker(msgBus, channelMgr, contacts)
	notifier.NextTask = nextTask
	h.SetProcessor(func(ctx context.Context, _ string, payload []byte) {
		notifier.Handle(ctx, payload)
	})
	slog.Info("ant crm notices wired", "own_key_known", ownKey != "")
}

// startAntCRMReminder runs the soft appointment nudge.
//
// It reuses the webhook delivery ledger to remember what it has already sent:
// the loop wakes every few minutes and the same appointment keeps coming
// back, so "already reminded" has to outlive both the tick and a restart.
// The key carries the appointment's time, so moving one earns a fresh nudge
// while leaving it alone never fires twice.
func startAntCRMReminder(ctx context.Context, pgStores *store.Stores, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	crm := newAntCRMClient()
	if crm == nil || pgStores == nil || pgStores.DB == nil || pgStores.Tenants == nil {
		return
	}
	send := antCRMPersonSender(msgBus, channelMgr)
	if send == nil {
		return
	}
	deliveries := pg.NewAntCRMDeliveryStore(pgStores.DB)

	claim := func(ctx context.Context, key, label string) (bool, error) {
		return deliveries.Claim(ctx, store.AntCRMDelivery{DeliveryID: key, Event: label})
	}
	// Only people in the directory can be nudged; the CRM refuses the rest
	// anyway, and the reminder skips those quietly.
	people := func(ctx context.Context) []string {
		rows, err := pgStores.Tenants.ListUsers(ctx, store.MasterTenantID)
		if err != nil {
			slog.Warn("antcrm reminder: cannot read the directory", "error", err)
			return nil
		}
		out := make([]string, 0, len(rows))
		for _, r := range rows {
			if code := strings.TrimSpace(r.UserID); code != "" {
				out = append(out, code)
			}
		}
		return out
	}

	reminder := antcrm.NewReminder(crm, send, claim, people)
	reminder.Release = deliveries.Release
	go reminder.Run(ctx)
}

// Task nudge times, HH:MM in company time. The morning mark is not here: it
// follows the plan deadline set in Ant CRM.
const (
	TaskNudgeAfternoonEnv = "GOCLAW_TASK_NUDGE_AFTERNOON" // default 14:00
	TaskNudgeEveningEnv   = "GOCLAW_TASK_NUDGE_EVENING"   // default 17:30
	// TaskEscalateToEnv is the person code told about somebody's backlog
	// when Ant CRM does not say who they report to. Unset: nobody is told.
	TaskEscalateToEnv = "GOCLAW_TASK_ESCALATE_TO"
)

// startAntCRMTaskReminder runs the task nudges once tasks live in Ant CRM.
// It shares the appointment reminder's ledger, so "already said" survives a
// restart the same way.
func startAntCRMTaskReminder(ctx context.Context, pgStores *store.Stores, msgBus *bus.MessageBus, channelMgr *channels.Manager) {
	crm := newAntCRMClient()
	if crm == nil || pgStores == nil || pgStores.DB == nil {
		return
	}
	id, err := crm.Probe(ctx)
	if err != nil || !antCRMTasksReady(id) {
		return
	}
	send := antCRMPersonSender(msgBus, channelMgr)
	if send == nil {
		return
	}
	deliveries := pg.NewAntCRMDeliveryStore(pgStores.DB)
	reminder := antcrm.NewTaskReminder(crm, send, func(ctx context.Context, key, label string) (bool, error) {
		return deliveries.Claim(ctx, store.AntCRMDelivery{DeliveryID: key, Event: label})
	})
	reminder.Release = deliveries.Release
	if pgStores.Tenants != nil {
		reminder.People = func(ctx context.Context) []string {
			rows, err := pgStores.Tenants.ListUsers(ctx, store.MasterTenantID)
			if err != nil {
				slog.Warn("antcrm task reminder: cannot read the directory", "error", err)
				return nil
			}
			out := make([]string, 0, len(rows))
			for _, r := range rows {
				if code := strings.TrimSpace(r.UserID); code != "" {
					out = append(out, code)
				}
			}
			return out
		}
	}
	reminder.EscalateTo = strings.TrimSpace(os.Getenv(TaskEscalateToEnv))
	if m, ok := clockEnv(TaskNudgeAfternoonEnv); ok {
		reminder.Afternoon = m
	}
	if m, ok := clockEnv(TaskNudgeEveningEnv); ok {
		reminder.Evening = m
	}
	// Looked at every minute, so the nudge at a deadline lands on the minute
	// rather than up to five minutes late. Every other message is claimed in
	// the ledger, so looking more often never repeats one.
	reminder.Every = time.Minute
	reminder.MorningPlan = morningPlanFromEnv()
	go reminder.Run(ctx)
}

// clockEnv reads an HH:MM setting as minutes past midnight.
func clockEnv(key string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	t, err := time.Parse("15:04", raw)
	if err != nil {
		slog.Warn("ignoring a task nudge time that is not HH:MM", "setting", key, "value", raw)
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// usedAntCRMScopes are the permissions this gateway's code actually calls on.
var usedAntCRMScopes = map[string]bool{
	"crm:read": true, "crm:write": true, "crm:gate": true, "users:read": true,
	antcrm.ScopeTasksRead: true, antcrm.ScopeTasksWrite: true,
	// Adding staff from chat: the account, then the code tied to it.
	antcrm.ScopeUsersWrite: true, antcrm.ScopeActorsPropose: true, antcrm.ScopeActorsLink: true,
}

// AntCRMTasksEnv moves the company task list into Ant CRM. It is a switch of
// its own, not a consequence of the key having the scopes, because turning it
// on also turns the local task list off — a change of where people's work
// lives should be made on purpose, not by a permission being granted.
const AntCRMTasksEnv = "GOCLAW_ANTCRM_TASKS"

// antCRMTasksReady reports whether tasks should be served from Ant CRM: the
// switch is on and the key can actually read and write them. A switch that is
// on without the scopes is said out loud and ignored, so the bot keeps the
// list it has rather than losing both.
func antCRMTasksReady(id *antcrm.Identity) bool {
	if !envIsTrue(AntCRMTasksEnv) {
		return false
	}
	if id == nil || !id.HasScope(antcrm.ScopeTasksRead) || !id.HasScope(antcrm.ScopeTasksWrite) {
		slog.Warn("ant crm: " + AntCRMTasksEnv + " is on but the key lacks tasks:read / tasks:write; keeping the local task list")
		return false
	}
	return true
}

// antCRMTaskClient is set when tasks are served from Ant CRM, and read by the
// /viec chat command.
var antCRMTaskClient atomic.Pointer[antcrm.Client]

func setAntCRMTaskClient(c *antcrm.Client) { antCRMTaskClient.Store(c) }

func currentAntCRMTaskClient() *antcrm.Client { return antCRMTaskClient.Load() }

// warnExcessAntCRMScopes says so when the API key can do more than the code
// ever asks of it. A key is only as safe as the place it is stored; one that
// can also create staff turns a leaked key into a leaked company.
func warnExcessAntCRMScopes(id *antcrm.Identity) {
	var extra []string
	for _, s := range id.Scopes {
		if !usedAntCRMScopes[s] {
			extra = append(extra, s)
		}
	}
	if len(extra) > 0 {
		slog.Warn("security.antcrm.excess_scopes",
			"unused", strings.Join(extra, ","),
			"advice", "remove these from the key in the CRM's API settings until the gateway uses them")
	}
}

// startAntCRMMaintenance runs the two background jobs the webhook ledger
// needs: finishing deliveries a restart cut short, and dropping old rows.
func startAntCRMMaintenance(ctx context.Context, h *httpapi.AntCRMWebhookHandler) {
	if h == nil {
		return
	}
	go func() {
		// Wait for the Zalo channel to log in. Recovering sooner would find
		// nobody reachable and mark every interrupted delivery as done.
		select {
		case <-ctx.Done():
			return
		case <-time.After(90 * time.Second):
		}
		h.Recover(ctx)
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			h.Sweep(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// antCRMAsker returns the function that puts a question to a member of staff
// through the agent, rather than sending it straight out.
//
// Going through the agent matters: a question the bot does not remember
// asking cannot be followed up on. Published as an inbound message, the
// question and the answer land in the same conversation the agent reads, so
// when the salesperson says how the meeting went the agent still knows which
// meeting, which customer, and what to do with the answer.
func antCRMAsker(msgBus *bus.MessageBus, channelMgr *channels.Manager, contacts store.ContactStore) antcrm.AskFunc {
	if msgBus == nil || channelMgr == nil || contacts == nil {
		return nil
	}
	senders, ok := contacts.(store.ContactPersonSenders)
	if !ok {
		return nil
	}
	return func(ctx context.Context, personCode, instruction string) error {
		names := channelMgr.NamesByType(channels.TypeZaloPersonal)
		if len(names) == 0 {
			return fmt.Errorf("no zalo_personal channel is running")
		}
		channel := names[0]
		tenantID, _ := channelMgr.ChannelTenantID(channel)
		if store.TenantIDFromContext(ctx) == uuid.Nil && tenantID != uuid.Nil {
			ctx = store.WithTenantID(ctx, tenantID)
		}

		// An inbound message needs the account the person actually talks
		// from: "person:HS0011" addresses an outgoing message, but it would
		// make a session of its own on the way in.
		accounts, err := senders.ListSendersByPerson(ctx, channels.TypeZaloPersonal, personCode)
		if err != nil {
			return fmt.Errorf("look up %s: %w", personCode, err)
		}
		if len(accounts) == 0 {
			return fmt.Errorf("%s has no Zalo account linked", personCode)
		}
		chatID := accounts[0].SenderID // most recently seen first

		if !msgBus.TryPublishInbound(bus.InboundMessage{
			Channel: channel,
			// An internal sender, so no contact row is recorded for it and it
			// can never be mistaken for — or linked as — a person's account.
			SenderID: "notification:antcrm",
			ChatID:   chatID,
			UserID:   personCode,
			PeerKind: "direct",
			Content:  instruction,
			TenantID: tenantID,
			Metadata: map[string]string{"run_kind": tools.RunKindNotification},
		}) {
			return fmt.Errorf("the inbound queue is full")
		}
		return nil
	}
}

// Morning plan trial (owner approved 04/12/2026, item CD-2611-0819): every
// morning Monday to Saturday each person is asked for the day's plan, and
// the boss gets the managers' plans. It runs until _UNTIL and is off when
// _AT or _UNTIL is unset.
const (
	TaskMorningPlanAtEnv       = "GOCLAW_TASK_MORNING_PLAN_AT"
	TaskMorningPlanReportAtEnv = "GOCLAW_TASK_MORNING_PLAN_REPORT_AT"
	TaskMorningPlanFromEnv     = "GOCLAW_TASK_MORNING_PLAN_FROM"
	TaskMorningPlanUntilEnv    = "GOCLAW_TASK_MORNING_PLAN_UNTIL"
	TaskMorningPlanAskOnEnv    = "GOCLAW_TASK_MORNING_PLAN_ASK_ON"
	TaskMorningPlanBossEnv     = "GOCLAW_TASK_MORNING_PLAN_BOSS"
	TaskMorningPlanManagersEnv = "GOCLAW_TASK_MORNING_PLAN_MANAGERS"
	TaskMorningPlanOwnerEnv    = "GOCLAW_TASK_MORNING_PLAN_OWNER"
)

func morningPlanFromEnv() *antcrm.MorningPlan {
	at, ok := clockEnv(TaskMorningPlanAtEnv)
	until := strings.TrimSpace(os.Getenv(TaskMorningPlanUntilEnv))
	if !ok || len(until) != len("2006-01-02") {
		return nil
	}
	m := &antcrm.MorningPlan{
		At:    at,
		From:  strings.TrimSpace(os.Getenv(TaskMorningPlanFromEnv)),
		Until: until,
		AskOn: strings.TrimSpace(os.Getenv(TaskMorningPlanAskOnEnv)),
		Boss:  strings.TrimSpace(os.Getenv(TaskMorningPlanBossEnv)),
		Owner: strings.TrimSpace(os.Getenv(TaskMorningPlanOwnerEnv)),
	}
	m.ReportAt = at + 90
	if r, ok := clockEnv(TaskMorningPlanReportAtEnv); ok {
		m.ReportAt = r
	}
	for code := range strings.SplitSeq(os.Getenv(TaskMorningPlanManagersEnv), ",") {
		if code = strings.TrimSpace(code); code != "" {
			m.Managers = append(m.Managers, code)
		}
	}
	slog.Info("antcrm task reminder: morning plan on", "at", at, "from", m.From, "until", until, "boss", m.Boss, "managers", m.Managers)
	return m
}
