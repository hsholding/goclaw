package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Config type constants for agent_config_permissions.config_type column.
const (
	ConfigTypeFileWriter   = "file_writer"   // Group file write access
	ConfigTypeHeartbeat    = "heartbeat"     // Heartbeat config access
	ConfigTypeCron         = "cron"          // Cron job management access
	ConfigTypeContextFiles = "context_files" // Context file write access
	ConfigTypeExec         = "exec"          // Making the agent run shell commands from chat
	ConfigTypeSkills       = "skills"        // Creating, changing or deleting skills from chat
	ConfigTypeMemory       = "memory"        // Changing the agent's curated memory (knowledge, lessons)
	ConfigTypeWildcard     = "*"             // Any config type
)

// ConfigPermission represents an allow/deny rule for agent configuration.
type ConfigPermission struct {
	ID         uuid.UUID       `json:"id" db:"id"`
	AgentID    uuid.UUID       `json:"agentId" db:"agent_id"`
	Scope      string          `json:"scope" db:"scope"`            // "agent" | "group:telegram:-100456" | "group:*" | "*"
	ConfigType string          `json:"configType" db:"config_type"` // "heartbeat" | "cron" | "context_files" | "file_writer" | "*"
	UserID     string          `json:"userId" db:"user_id"`
	Permission string          `json:"permission" db:"permission"` // "allow" | "deny"
	GrantedBy  *string         `json:"grantedBy,omitempty" db:"granted_by"`
	Metadata   json.RawMessage `json:"metadata,omitempty" db:"metadata"`
	CreatedAt  time.Time       `json:"createdAt" db:"created_at"`
	UpdatedAt  time.Time       `json:"updatedAt" db:"updated_at"`
}

// ConfigPermissionDecision is a compact, UI-safe explanation of an effective
// permission check.
type ConfigPermissionDecision struct {
	Allowed    bool   `json:"allowed"`
	AgentID    string `json:"agentId"`
	Scope      string `json:"scope"`
	ConfigType string `json:"configType"`
	UserID     string `json:"userId"`
	Reason     string `json:"reason"`
}

// ValidConfigPermission reports whether permission is an accepted value.
func ValidConfigPermission(permission string) bool {
	return permission == "allow" || permission == "deny"
}

// ValidConfigType reports whether configType is supported by the generic
// agent_config_permissions evaluator.
func ValidConfigType(configType string) bool {
	switch configType {
	case ConfigTypeFileWriter, ConfigTypeHeartbeat, ConfigTypeCron, ConfigTypeContextFiles, ConfigTypeExec,
		ConfigTypeSkills, ConfigTypeMemory, ConfigTypeWildcard:
		return true
	default:
		return false
	}
}

// ValidConfigScope reports whether scope is understood by the generic
// agent_config_permissions evaluator and current UI matrix.
func ValidConfigScope(scope string) bool {
	return scope == "agent" ||
		scope == "*" ||
		scope == "group:*" ||
		strings.HasPrefix(scope, "group:") ||
		strings.HasPrefix(scope, "guild:")
}

// CheckConfigPermissionDecision wraps CheckPermission with a stable response
// shape that the UI can render before and after granting a rule.
func CheckConfigPermissionDecision(ctx context.Context, permStore ConfigPermissionStore, agentID uuid.UUID, scope, configType, userID string) (ConfigPermissionDecision, error) {
	decision := ConfigPermissionDecision{
		AgentID:    agentID.String(),
		Scope:      scope,
		ConfigType: configType,
		UserID:     userID,
	}
	if permStore == nil {
		decision.Reason = "permission store unavailable"
		return decision, nil
	}
	allowed, err := permStore.CheckPermission(ctx, agentID, scope, configType, userID)
	if err != nil {
		decision.Reason = "permission check failed"
		return decision, err
	}
	decision.Allowed = allowed
	if allowed {
		decision.Reason = "matched an allow rule"
	} else {
		decision.Reason = "no matching allow rule or a deny rule has precedence"
	}
	return decision, nil
}

// ConfigPermissionStore manages agent configuration permissions with wildcard scope matching.
type ConfigPermissionStore interface {
	// CheckPermission checks if a user has permission for a given config action.
	// Evaluates deny rules first, then allow rules, using Go-level wildcard matching.
	CheckPermission(ctx context.Context, agentID uuid.UUID, scope, configType, userID string) (bool, error)

	Grant(ctx context.Context, perm *ConfigPermission) error
	Revoke(ctx context.Context, agentID uuid.UUID, scope, configType, userID string) error
	// List returns permissions for agentID+configType. If scope != "" only rows with that scope are returned.
	List(ctx context.Context, agentID uuid.UUID, configType, scope string) ([]ConfigPermission, error)
	// ListFileWriters returns cached file_writer allow permissions for a given agentID+scope (hot-path).
	ListFileWriters(ctx context.Context, agentID uuid.UUID, scope string) ([]ConfigPermission, error)
}

// ConfigPermissionMultiChecker is an optional ConfigPermissionStore extension
// that evaluates one caller known by several IDs at once — typically the
// platform sender ID plus the person code (tenant user) that sender is linked
// to. A rule keyed by any of the IDs counts as an individual rule, so a grant
// made to the person covers every account they use, and a deny on either ID
// still wins over any allow.
type ConfigPermissionMultiChecker interface {
	CheckPermissionAny(ctx context.Context, agentID uuid.UUID, scope, configType string, userIDs []string) (bool, error)
}

// CheckCallerPermission checks configType for the calling sender in scope. When
// the sender is linked to a person (VerifiedPerson in ctx) and the store
// supports it, grants and denials keyed by the person code apply too, so
// access follows the person rather than one platform account.
func CheckCallerPermission(ctx context.Context, permStore ConfigPermissionStore, agentID uuid.UUID, scope, configType, senderNumericID string) (bool, error) {
	if p := VerifiedPersonFromContext(ctx); p != nil && p.UserID != "" && p.UserID != senderNumericID {
		if multi, ok := permStore.(ConfigPermissionMultiChecker); ok {
			return multi.CheckPermissionAny(ctx, agentID, scope, configType, []string{senderNumericID, p.UserID})
		}
	}
	return permStore.CheckPermission(ctx, agentID, scope, configType, senderNumericID)
}

// DirectChatScope is the permission scope of a direct (1:1) chat, as opposed
// to "group:{channel}:{chatID}". Rules scoped "*" also cover it.
const DirectChatScope = "agent"

// PermissionVerdict is the outcome of evaluating the rules of one config type.
type PermissionVerdict int

const (
	PermissionNoRule PermissionVerdict = iota // no rule matched the caller
	PermissionAllow
	PermissionDeny
)

// ConfigPermissionVerdictChecker is an optional ConfigPermissionStore
// extension that tells an explicit deny apart from "no rule matched"
// (CheckPermission reports both as false). Same precedence as
// CheckPermissionAny.
type ConfigPermissionVerdictChecker interface {
	PermissionVerdictAny(ctx context.Context, agentID uuid.UUID, scope, configType string, userIDs []string) (PermissionVerdict, error)
}

// CallerPermissionVerdict is CheckCallerPermission that also reports whether
// any rule matched. Stores without ConfigPermissionVerdictChecker report a
// refusal as PermissionNoRule.
func CallerPermissionVerdict(ctx context.Context, permStore ConfigPermissionStore, agentID uuid.UUID, scope, configType, senderNumericID string) (PermissionVerdict, error) {
	if vc, ok := permStore.(ConfigPermissionVerdictChecker); ok {
		ids := []string{senderNumericID}
		if p := VerifiedPersonFromContext(ctx); p != nil && p.UserID != "" && p.UserID != senderNumericID {
			ids = append(ids, p.UserID)
		}
		return vc.PermissionVerdictAny(ctx, agentID, scope, configType, ids)
	}
	allowed, err := CheckCallerPermission(ctx, permStore, agentID, scope, configType, senderNumericID)
	if err != nil || !allowed {
		return PermissionNoRule, err
	}
	return PermissionAllow, nil
}

// CallerMayChangeConfig decides whether a sender may change agent config of
// configType (context_files, cron) in scope. A rule for configType itself
// decides first, and an explicit deny is NOT overridden by file_writer — that
// is how an operator lets people write files without letting them edit the
// agent's rules or schedules. With no rule for configType: in a group the
// sender needs file_writer (file writers historically had full mutation
// access); in a direct chat the change is allowed, as it always was.
func CallerMayChangeConfig(ctx context.Context, permStore ConfigPermissionStore, agentID uuid.UUID, scope, configType, senderNumericID string, inGroup bool) (bool, error) {
	verdict, err := CallerPermissionVerdict(ctx, permStore, agentID, scope, configType, senderNumericID)
	if err != nil {
		return false, err
	}
	switch verdict {
	case PermissionAllow:
		return true, nil
	case PermissionDeny:
		return false, nil
	}
	if !inGroup {
		return true, nil
	}
	return CheckCallerPermission(ctx, permStore, agentID, scope, ConfigTypeFileWriter, senderNumericID)
}

// checkConfigChange is the shared gate behind CheckContextFilePermission and
// CheckCronPermission. Group/guild context keeps the #915 sender policy
// (tenant required, synthetic or missing sender denied). Direct context only
// enforces an explicit deny rule for configType, so deployments without such
// a rule behave exactly as before.
type configChangeGate struct {
	configType string
	what       string // "modify …" — completes "not allowed to …"
	noTenant   string // group context without a tenant
	noSender   string // group context without a real sender
}

func checkConfigChange(ctx context.Context, permStore ConfigPermissionStore, g configChangeGate) error {
	if permStore == nil {
		return nil
	}
	agentID := AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return nil // no agent context
	}
	userID := UserIDFromContext(ctx)
	inGroup := strings.HasPrefix(userID, "group:") || strings.HasPrefix(userID, "guild:")
	if inGroup && TenantIDFromContext(ctx) == uuid.Nil {
		return errors.New(g.noTenant)
	}
	if isAdminRole(ctx) {
		return nil // RBAC bypass (admin/operator/owner)
	}
	senderID := SenderIDFromContext(ctx)
	if senderID == "" || isSyntheticSender(senderID) {
		if !inGroup {
			return nil // cron-direct / HTTP / system turn outside a group
		}
		return errors.New(g.noSender)
	}
	numericID := strings.SplitN(senderID, "|", 2)[0]
	scope := userID
	if !inGroup {
		scope = DirectChatScope
	}
	allowed, err := CallerMayChangeConfig(ctx, permStore, agentID, scope, g.configType, numericID, inGroup)
	if err != nil {
		return fmt.Errorf("permission denied: %s permission check failed: %w", g.configType, err)
	}
	if !allowed {
		return fmt.Errorf("permission denied: this person is not allowed to %s; only the workspace owner can grant it", g.what)
	}
	return nil
}

// CheckFileWriterPermission returns an error if the caller is in a group context
// and is not a file writer. Returns nil if write is allowed.
//
// Policy in group/guild context (#915):
//   - empty SenderID        → DENY  (system turn lost the real user — security gap if allowed)
//   - synthetic SenderID    → DENY  (subagent:, notification:, teammate:, system:, ticker:, session_send_tool)
//   - real numeric SenderID → DB lookup; deny if no grant
//   - missing tenant / DB errors → DENY (permission boundary must fail closed)
//
// Outside group/guild context (DM, HTTP, cron-direct): always allow — no per-user
// writer gate applies.
//
// Upstream callers should propagate the real acting sender through wrappers
// (subagent announce, delegate announce, teammate dispatch) so legitimate
// re-ingress turns carry the original user's sender.
func CheckFileWriterPermission(ctx context.Context, permStore ConfigPermissionStore) error {
	if permStore == nil {
		return nil
	}
	userID := UserIDFromContext(ctx)
	if !strings.HasPrefix(userID, "group:") && !strings.HasPrefix(userID, "guild:") {
		return nil // not a group context
	}
	agentID := AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return nil // no agent context
	}
	if TenantIDFromContext(ctx) == uuid.Nil {
		return fmt.Errorf("permission denied: tenant context is required for group file writes")
	}
	// RBAC bypass: admin / operator / owner roles are pre-authenticated by
	// the tenant RBAC system (dashboard users, tenant admins). File-writer
	// grants exist to gate random group members; authenticated admins
	// shouldn't trip over them when dispatching work that writes files.
	if isAdminRole(ctx) {
		return nil
	}
	senderID := SenderIDFromContext(ctx)
	if senderID == "" || isSyntheticSender(senderID) {
		return fmt.Errorf("permission denied: system context cannot write files in group chats. If this is a legitimate user action, ensure the acting sender is preserved through the tool chain")
	}
	numericID := strings.SplitN(senderID, "|", 2)[0]
	allowed, err := CheckCallerPermission(ctx, permStore, agentID, userID, ConfigTypeFileWriter, numericID)
	if err != nil {
		return fmt.Errorf("permission denied: file writer permission check failed: %w", err)
	}
	if !allowed {
		return fmt.Errorf("permission denied: only file writers can modify files in this group; ask the workspace owner to grant file-writer access for this group")
	}
	return nil
}

// CheckContextFilePermission returns an error if the caller may not write a
// protected context file (the agent's rules, persona, heartbeat checklist).
// In a group it needs context_files, or file_writer when no context_files
// rule matches; an explicit context_files deny wins over file_writer and
// also applies in direct chats. See checkConfigChange.
func CheckContextFilePermission(ctx context.Context, permStore ConfigPermissionStore) error {
	return checkConfigChange(ctx, permStore, configChangeGate{
		configType: ConfigTypeContextFiles,
		what:       "modify the agent's context files (rules, persona, heartbeat checklist)",
		noTenant:   "permission denied: tenant context is required for group context file writes",
		noSender:   "permission denied: system context cannot write files in group chats. If this is a legitimate user action, ensure the acting sender is preserved through the tool chain",
	})
}

// CheckExecPermission returns an error if the person talking to the agent may
// not make it run shell commands (the exec tool). Only an explicit exec deny
// rule blocks — without exec rules nothing changes. Runs with no human sender
// (cron, heartbeat, system notifications) are not blocked, so background jobs
// keep their shell. A subagent inherits the requester's sender, so it is
// checked as that person.
func CheckExecPermission(ctx context.Context, permStore ConfigPermissionStore) error {
	if permStore == nil {
		return nil
	}
	agentID := AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return nil
	}
	if isAdminRole(ctx) {
		return nil // RBAC bypass (admin/operator/owner)
	}
	senderID := SenderIDFromContext(ctx)
	if senderID == "" || isSyntheticSender(senderID) {
		return nil // background run, no person asked for this
	}
	userID := UserIDFromContext(ctx)
	scope := DirectChatScope
	if strings.HasPrefix(userID, "group:") || strings.HasPrefix(userID, "guild:") {
		scope = userID
	}
	numericID := strings.SplitN(senderID, "|", 2)[0]
	verdict, err := CallerPermissionVerdict(ctx, permStore, agentID, scope, ConfigTypeExec, numericID)
	if err != nil {
		return fmt.Errorf("permission denied: exec permission check failed: %w", err)
	}
	if verdict == PermissionDeny {
		return errors.New("permission denied: this person may not make the agent run shell commands; only the workspace owner can. " +
			"Do not retry with exec. Answer with the other tools instead (read_file, list_files; export_excel for spreadsheets), " +
			"or say that this needs the owner")
	}
	return nil
}

// isAdminRole reports whether ctx carries an elevated RBAC role
// (admin / operator / owner) that should bypass per-user file-writer
// grants. Tenant-authenticated identities pre-pass RBAC at the gateway
// edge; re-checking per-channel grants here is redundant and blocks
// legitimate dashboard-dispatched work (#915).
func isAdminRole(ctx context.Context) bool {
	switch RoleFromContext(ctx) {
	case "admin", "operator", RoleOwner:
		return true
	}
	return false
}

// IsElevatedRole is isAdminRole for callers outside this package that must
// make the same bypass decision as the permission gates (e.g. the prompt
// section that tells the model whether the sender may write).
func IsElevatedRole(ctx context.Context) bool { return isAdminRole(ctx) }

// isSyntheticSender reports whether senderID is an internal system component
// (not a real user). Mirrors bus.IsInternalSender — kept here to avoid the
// store→bus import dependency. If prefixes change, update both.
func isSyntheticSender(senderID string) bool {
	return strings.HasPrefix(senderID, "system:") ||
		strings.HasPrefix(senderID, "notification:") ||
		strings.HasPrefix(senderID, "teammate:") ||
		strings.HasPrefix(senderID, "ticker:") ||
		strings.HasPrefix(senderID, "subagent:") ||
		senderID == "session_send_tool"
}

// CheckCronPermission returns an error if the caller may not create, change
// or remove cron jobs. In a group it needs cron, or file_writer when no cron
// rule matches; an explicit cron deny wins over file_writer and also applies
// in direct chats. Same sender policy as CheckFileWriterPermission in groups.
func CheckCronPermission(ctx context.Context, permStore ConfigPermissionStore) error {
	return checkConfigChange(ctx, permStore, configChangeGate{
		configType: ConfigTypeCron,
		what:       "create, change or remove cron jobs",
		noTenant:   "permission denied: tenant context is required for group cron permissions",
		noSender:   "permission denied: system context cannot manage cron jobs in group chats",
	})
}

// CheckSkillsPermission returns an error if the caller may not create, change
// or delete skills (skill_manage, publish_skill). Same gate as
// CheckCronPermission: in a group it needs skills, or file_writer when no
// skills rule matches; an explicit skills deny wins and also applies in
// direct chats; runs with no person sender are not blocked.
func CheckSkillsPermission(ctx context.Context, permStore ConfigPermissionStore) error {
	return checkConfigChange(ctx, permStore, configChangeGate{
		configType: ConfigTypeSkills,
		what:       "create, change or delete skills",
		noTenant:   "permission denied: tenant context is required for group skill changes",
		noSender:   "permission denied: system context cannot change skills in group chats",
	})
}

// CheckMemoryPermission returns an error if the caller may not change the
// agent's curated memory (knowledge notes, lessons, MEMORY.md). Same gate as
// CheckCronPermission. Callers decide which memory paths are curated; daily
// notes written by the pre-compaction flush are not.
func CheckMemoryPermission(ctx context.Context, permStore ConfigPermissionStore) error {
	return checkConfigChange(ctx, permStore, configChangeGate{
		configType: ConfigTypeMemory,
		what:       "change the agent's shared knowledge and lessons",
		noTenant:   "permission denied: tenant context is required for group memory changes",
		noSender:   "permission denied: system context cannot change shared knowledge in group chats",
	})
}

// CallerHoldsDirectGrant reports whether the person talking to the agent holds
// an allow rule that NAMES them (their sender ID or their person code) for
// exactly configType, in a direct chat — or is a dashboard caller with an
// elevated RBAC role. It is stricter than the change gates above on purpose:
// it widens what the caller can reach (every cron job of the agent, every
// skill granted to it, the agent's own rules), so
//   - a wildcard user rule ("user_id=*") or a wildcard type rule
//     ("config_type=*") never counts — those are meant to relax group gates,
//     not to make everyone the owner;
//   - an individual deny on either ID (for the type or for "*") wins;
//   - it never applies in a group, where other members read the replies, nor
//     to synthetic senders (subagents, announces, tickers), even when an
//     elevated role was carried along with them.
func CallerHoldsDirectGrant(ctx context.Context, permStore ConfigPermissionStore, configType string) bool {
	if permStore == nil || configType == "" || configType == ConfigTypeWildcard {
		return false
	}
	agentID := AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return false
	}
	userID := UserIDFromContext(ctx)
	if strings.HasPrefix(userID, "group:") || strings.HasPrefix(userID, "guild:") {
		return false
	}
	senderID := SenderIDFromContext(ctx)
	if isSyntheticSender(senderID) {
		return false
	}
	if isAdminRole(ctx) {
		return true
	}
	if senderID == "" {
		return false
	}
	ids := map[string]bool{strings.SplitN(senderID, "|", 2)[0]: true}
	if p := VerifiedPersonFromContext(ctx); p != nil && p.UserID != "" {
		ids[p.UserID] = true
	}
	allowed := false
	for _, ct := range []string{configType, ConfigTypeWildcard} {
		rules, err := permStore.List(ctx, agentID, ct, "")
		if err != nil {
			slog.Warn("security.config_grant_check_failed", "config_type", ct, "error", err)
			return false
		}
		for _, r := range rules {
			if !ids[r.UserID] || (r.Scope != "*" && r.Scope != DirectChatScope) {
				continue
			}
			switch r.Permission {
			case "deny":
				return false
			case "allow":
				if ct == configType {
					allowed = true
				}
			}
		}
	}
	return allowed
}
