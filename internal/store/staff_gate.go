package store

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// LevelFormerStaff is the level a person keeps after leaving the company.
const LevelFormerStaff = "nghi-viec"

// ErrNotInternalStaff is returned by CheckInternalStaff for a sender who is
// not one of the organisation's current people.
var ErrNotInternalStaff = errors.New("not internal staff")

// CheckInternalStaff gates tools that reach the organisation's own files
// (documents sent to the bot, the shared Google Drive) to its current people.
//
// It allows:
//   - runs outside an agent, and dashboard/API callers with an elevated role;
//   - background runs that no person asked for (cron, heartbeat, subagents);
//   - a verified internal person whose level is not "nghi-viec".
//
// It refuses an unverified sender, a person filed as external, and a former
// colleague. Identity comes only from the system's contact merge, never from
// the message.
func CheckInternalStaff(ctx context.Context) error {
	if AgentIDFromContext(ctx) == uuid.Nil {
		return nil
	}
	if isAdminRole(ctx) {
		return nil
	}
	senderID := SenderIDFromContext(ctx)
	if senderID == "" || isSyntheticSender(senderID) {
		return nil
	}
	p := VerifiedPersonFromContext(ctx)
	if !p.Internal() || strings.EqualFold(p.Level, LevelFormerStaff) {
		return ErrNotInternalStaff
	}
	return nil
}

// IsBackgroundRun reports a run inside an agent that no person asked for:
// cron, heartbeat, subagents and system notices. Tools that let an unattended
// job do a narrow part of an owner-only job use it.
func IsBackgroundRun(ctx context.Context) bool {
	if AgentIDFromContext(ctx) == uuid.Nil {
		return false
	}
	senderID := SenderIDFromContext(ctx)
	return senderID == "" || isSyntheticSender(senderID)
}
