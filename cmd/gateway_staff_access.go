package cmd

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/sessions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// staffAccessCmd runs /check, /kichhoat and /thuhoi. Set when the directory tool
// is wired; nil leaves the commands answering that they are not available.
var staffAccessCmd *tools.StaffAccess

// Files in the data directory that override the built-in first message and
// friend-request note, so a company can write them in its own words (and
// name itself and its owner) without a rebuild. Read on every use.
const (
	staffWelcomeFile    = "staff-welcome.txt"
	staffFriendNoteFile = "staff-friend-note.txt"
)

func newStaffAccess(deps tools.DirectoryAccessDeps, channelMgr *channels.Manager, dataDir string, record func(ctx context.Context, channel, chatID, text string)) *tools.StaffAccess {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dataDir, name))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	return tools.NewStaffAccess(deps, tools.StaffAccessDeps{
		ListGroups:        channelMgr.ListGroups,
		SendFriendRequest: channelMgr.SendFriendRequest,
		SendDirect:        channelMgr.SendToChannel,
		RecordSent:        record,
		Templates: func() (string, string) {
			return read(staffWelcomeFile), read(staffFriendNoteFile)
		},
	})
}

// runStaffCommand answers /check, /kichhoat and /thuhoi. Looking accounts up
// and writing to people takes seconds to a minute, so the work runs off the
// inbound path and the answer is sent when it is ready.
func runStaffCommand(ctx context.Context, deps *ConsumerDeps, locale string, msg bus.InboundMessage, caller *store.VerifiedPerson, command, args string) {
	reply := func(text string) { replyToCommand(msg, deps, text) }
	if staffAccessCmd == nil {
		reply(i18n.T(locale, i18n.MsgStaffNoChannel))
		return
	}
	// The answers carry people's names and Zalo accounts: not for a group.
	if msg.PeerKind == "group" {
		reply(i18n.T(locale, i18n.MsgStaffDMOnly))
		return
	}
	channelType := msg.Channel
	if deps.ChannelMgr != nil {
		if t := deps.ChannelMgr.ChannelTypeForName(msg.Channel); t != "" {
			channelType = t
		}
	}
	req := tools.StaffRequest{
		ChannelType: channelType, Channel: msg.Channel, Caller: caller, Locale: locale,
		Loc: commandLocation(deps.Cfg),
	}
	background := func(f func() string) {
		deps.BgWg.Go(func() { reply(f()) })
	}

	switch command {
	case chatcmd.CmdCheck:
		background(func() string { return staffAccessCmd.Check(ctx, req) })

	case chatcmd.CmdActivate:
		switch {
		case strings.TrimSpace(args) == "":
			reply(i18n.T(locale, i18n.MsgStaffUsageActivate))
		case tools.StaffAnswer(args) == "ok":
			n := staffAccessCmd.PendingCount(req, tools.StaffKindActivate)
			if n == 0 {
				reply(i18n.T(locale, i18n.MsgStaffNothingPending, "/kichhoat"))
				return
			}
			reply(i18n.T(locale, i18n.MsgStaffRunStarted, n))
			background(func() string { return staffAccessCmd.ConfirmActivate(ctx, req) })
		case tools.StaffAnswer(args) == "cancel":
			reply(staffAccessCmd.Cancel(ctx, req, tools.StaffKindActivate))
		default:
			if n := tools.StaffTargetCount(args); n > 1 || tools.IsStaffAll(args) {
				if tools.IsStaffAll(args) {
					n = 0
				}
				if n > 0 {
					reply(i18n.T(locale, i18n.MsgStaffPlanning, n))
				}
			}
			background(func() string { return staffAccessCmd.PlanActivate(ctx, req, args) })
		}

	case chatcmd.CmdRevoke:
		switch {
		case strings.TrimSpace(args) == "":
			reply(i18n.T(locale, i18n.MsgStaffUsageRevoke))
		case tools.StaffAnswer(args) == "ok":
			background(func() string { return staffAccessCmd.ConfirmRevoke(ctx, req) })
		case tools.StaffAnswer(args) == "cancel":
			reply(staffAccessCmd.Cancel(ctx, req, tools.StaffKindRevoke))
		default:
			background(func() string { return staffAccessCmd.PlanRevoke(ctx, req, args) })
		}
	}
}

// commandLocation is the time zone command replies show times in: the
// configured default for scheduled jobs, else the server's own.
func commandLocation(cfg *config.Config) *time.Location {
	if cfg != nil {
		if tz := strings.TrimSpace(cfg.Cron.DefaultTimezone); tz != "" {
			if loc, err := time.LoadLocation(tz); err == nil {
				return loc
			}
		}
	}
	return time.Local
}

// staffSessionRecorder writes a message the bot sent on its own into the
// recipient's direct-chat session. Without it their reply ("ok em", "dạ em
// cảm ơn") starts a conversation the agent knows nothing about, and the agent
// goes searching other sessions and the files for what it is being answered
// about — minutes of tool calls for a two-word message.
//
// A short note in the user's turn comes first, so the history opens with a
// user message as every provider expects, and says why the bot spoke first.
func staffSessionRecorder(cfg *config.Config, agents store.AgentStore, sess store.SessionStore, channelMgr *channels.Manager) func(ctx context.Context, channel, chatID, text string) {
	if sess == nil || channelMgr == nil {
		return nil
	}
	return func(ctx context.Context, channel, chatID, text string) {
		agentID := ""
		if ch, ok := channelMgr.GetChannel(channel); ok {
			if a, ok := ch.(interface{ AgentID() string }); ok {
				agentID = a.AgentID()
			}
		}
		if agentID == "" {
			agentID = resolveAgentRouteForInbound(ctx, cfg, agents, channel, chatID, string(sessions.PeerDirect))
		}
		key := sessions.BuildScopedSessionKey(agentID, channel, sessions.PeerDirect, chatID)
		sess.AddMessage(ctx, key, providers.Message{Role: "user", Content: "[System note: the owner asked the bot to write to this person first. " +
			"This person has not written anything yet; their next message is most likely a reply to the bot's message below.]"})
		sess.AddMessage(ctx, key, providers.Message{Role: "assistant", Content: text})
		if err := sess.Save(ctx, key); err != nil {
			slog.Warn("staff_access.record_session_failed", "session", key, "error", err)
		}
	}
}
