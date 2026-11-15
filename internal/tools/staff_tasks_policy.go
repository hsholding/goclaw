package tools

import (
	"os"
	"strings"
)

// defaultTaskOverseerLevels are the directory levels that may read everyone's
// work. Everyone else sees only the tasks they gave or were given.
//
// The list is deliberately a configured set rather than something inferred
// from job titles: who may look over the whole company is a decision the
// business makes, not one a bot should derive from a free-text title.
const defaultTaskOverseerLevels = "chu,owner,ceo,quan-ly"

// TaskOverseerLevelsEnv overrides the levels that may see all tasks.
const TaskOverseerLevelsEnv = "GOCLAW_TASK_OVERSEER_LEVELS"

func taskOverseerLevels() map[string]struct{} {
	raw := strings.TrimSpace(os.Getenv(TaskOverseerLevelsEnv))
	if raw == "" {
		raw = defaultTaskOverseerLevels
	}
	out := map[string]struct{}{}
	for lvl := range strings.SplitSeq(raw, ",") {
		if lvl = strings.ToLower(strings.TrimSpace(lvl)); lvl != "" {
			out[lvl] = struct{}{}
		}
	}
	return out
}

// IsTaskOverseer reports whether a directory level may read the tasks of
// people other than themselves.
//
// An empty level is never an overseer: a person the system has not placed in
// the hierarchy gets the narrow view, so a missing field can only ever lose
// visibility, never grant it.
func IsTaskOverseer(level string) bool {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" {
		return false
	}
	_, ok := taskOverseerLevels()[level]
	return ok
}

// taskVisibilityFence returns the person code a query must be fenced to, or
// "" when the caller may see everyone's work. It is the single place that
// decides whose tasks a person may read; every list and count passes through
// it so the rule cannot be applied in one place and forgotten in another.
func taskVisibilityFence(caller DirectoryPerson) string {
	if IsTaskOverseer(caller.Level) {
		return ""
	}
	return caller.Code
}
