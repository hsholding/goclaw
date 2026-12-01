package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/sessions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Session metadata keys holding a per-conversation model choice made with
// /swmodel. They are stored on the session rather than on the agent so that
// one person switching model in their own chat does not change the model for
// everyone else talking to the same bot.
const (
	sessionMetaModelOverride    = "model_override"
	sessionMetaProviderOverride = "provider_override"
)

// maxModelChoices bounds the numbered list /model prints. A chat reply that
// runs past a screen is not a menu any more.
const maxModelChoices = 9

// handleChatCommand runs a slash command the channel recognised and answers
// it directly. It returns true when the message was a command, so the caller
// skips the agent entirely.
//
// Commands are handled here, before the inbound debouncer, for two reasons: a
// command must not be merged with the message typed just before it, and its
// answer must come from the registry rather than from the model, which used to
// invent commands that did not exist when asked for help.
func handleChatCommand(msg bus.InboundMessage, deps *ConsumerDeps) bool {
	name := msg.Metadata[chatcmd.MetaCommand]
	if name == "" {
		return false
	}
	ctx := inboundMessageTenantContext(context.Background(), msg)
	locale := commandLocale(deps.Cfg)
	args := strings.TrimSpace(msg.Metadata[chatcmd.MetaCommandArgs])

	// Every command is the owner's. The check comes first, before the name is
	// even looked up, so anyone else gets the same answer for /help, /viec and
	// a mistyped word alike — and learns nothing about which commands exist.
	caller := resolveCommandCaller(ctx, msg, deps)
	if !isCommandOwner(caller) {
		who := "an unverified sender"
		if caller != nil {
			who = caller.UserID
		}
		slog.Warn("security.chat_command.denied",
			"command", name, "channel", msg.Channel, "caller", who, "sender_id", msg.SenderID)
		replyToCommand(msg, deps, i18n.T(locale, i18n.MsgCmdOwnerOnly))
		return true
	}

	if name == chatcmd.Unknown {
		replyToCommand(msg, deps, i18n.T(locale, i18n.MsgCmdUnknown, args))
		return true
	}
	cmd, found := chatcmd.Lookup(name)
	if !found {
		replyToCommand(msg, deps, i18n.T(locale, i18n.MsgCmdUnknown, name))
		return true
	}

	agentID, sessionKey := inboundCommandTarget(msg, deps)
	slog.Info("inbound: chat command",
		"command", cmd.Name, "channel", msg.Channel, "session", sessionKey, "args", args)

	switch cmd.Name {
	case chatcmd.CmdHelp:
		replyToCommand(msg, deps, commandHelpText(locale))
	case chatcmd.CmdModel:
		replyToCommand(msg, deps, runModelCommand(ctx, deps, locale, agentID, sessionKey, args, false))
	case chatcmd.CmdSwModel:
		replyToCommand(msg, deps, runModelCommand(ctx, deps, locale, agentID, sessionKey, args, true))
	case chatcmd.CmdNew:
		resetChatSession(ctx, deps, sessionKey)
		replyToCommand(msg, deps, i18n.T(locale, i18n.MsgCmdNewDone))
	case chatcmd.CmdStop:
		if deps.Sched != nil && deps.Sched.CancelSession(sessionKey) {
			replyToCommand(msg, deps, i18n.T(locale, i18n.MsgCmdStopDone))
		} else {
			replyToCommand(msg, deps, i18n.T(locale, i18n.MsgCmdStopNothing))
		}
	case chatcmd.CmdWork, chatcmd.CmdWorkGiven, chatcmd.CmdWorkOverdue:
		replyToCommand(msg, deps, runWorkCommand(
			commandAgentContext(ctx, deps, agentID), locale, caller, cmd.Name, args, msg.PeerKind == "group"))
	case chatcmd.CmdStatus:
		replyToCommand(msg, deps, runStatusCommand(ctx, deps, locale, msg, agentID, sessionKey))
	case chatcmd.CmdCheck, chatcmd.CmdActivate, chatcmd.CmdRevoke:
		runStaffCommand(ctx, deps, locale, msg, caller, cmd.Name, args)
	case chatcmd.CmdFun:
		replyToCommand(msg, deps, runFunCommand(ctx, deps, locale, msg, caller, args))
	default:
		replyToCommand(msg, deps, i18n.T(locale, i18n.MsgCmdUnavailable))
	}
	return true
}

// inboundCommandTarget resolves which agent answers a chat and which session
// key holds that conversation. Commands act on the same session the agent
// would have used, so /moi clears the history the next message would have
// been added to and /swmodel changes the model that message will run on.
func inboundCommandTarget(msg bus.InboundMessage, deps *ConsumerDeps) (agentID, sessionKey string) {
	agentID = msg.AgentID
	if agentID == "" {
		ctx := inboundMessageTenantContext(context.Background(), msg)
		agentID = resolveAgentRouteForInbound(ctx, deps.Cfg, deps.AgentStore, msg.Channel, msg.ChatID, msg.PeerKind)
	}
	peerKind := msg.PeerKind
	if peerKind == "" {
		peerKind = string(sessions.PeerDirect)
	}
	sessionKey = sessions.BuildScopedSessionKey(agentID, msg.Channel, sessions.PeerKind(peerKind), msg.ChatID)

	// Forum topics and DM threads each get their own conversation.
	if msg.Metadata[tools.MetaIsForum] == "true" && peerKind == string(sessions.PeerGroup) {
		var topicID int
		fmt.Sscanf(msg.Metadata[tools.MetaMessageThreadID], "%d", &topicID)
		if topicID > 0 {
			sessionKey = sessions.BuildGroupTopicSessionKey(agentID, msg.Channel, msg.ChatID, topicID)
		}
	}
	if msg.Metadata[tools.MetaDMThreadID] != "" && peerKind == string(sessions.PeerDirect) {
		var threadID int
		fmt.Sscanf(msg.Metadata[tools.MetaDMThreadID], "%d", &threadID)
		if threadID > 0 {
			sessionKey = sessions.BuildDMThreadSessionKey(agentID, msg.Channel, msg.ChatID, threadID)
		}
	}
	return agentID, sessionKey
}

// commandLocale picks the language command replies are written in. It is the
// operator's configured default (system_messages.default_locale), not the
// sender's: the reply is the gateway speaking, and a bot serving one company
// answers everyone in that company's language.
func commandLocale(cfg *config.Config) string {
	if cfg != nil {
		if l := strings.TrimSpace(cfg.Messages.DefaultLocale); l != "" {
			return l
		}
	}
	return i18n.LocaleEN
}

// replyToCommand sends the command's answer back to the chat it came from.
func replyToCommand(msg bus.InboundMessage, deps *ConsumerDeps, text string) {
	if text == "" || deps.MsgBus == nil {
		return
	}
	deps.MsgBus.PublishOutbound(bus.OutboundMessage{
		Channel:  msg.Channel,
		ChatID:   msg.ChatID,
		Content:  text,
		Metadata: msg.Metadata,
	})
}

// resolveCommandCaller resolves the sender to the person they are linked to in
// the tenant directory. The identity comes from the platform's sender ID, never
// from the message text or a display name.
func resolveCommandCaller(ctx context.Context, msg bus.InboundMessage, deps *ConsumerDeps) *store.VerifiedPerson {
	if deps.ContactCollector == nil || msg.SenderID == "" || bus.IsInternalSender(msg.SenderID) {
		return nil
	}
	senderNumeric := msg.SenderID
	if idx := strings.IndexByte(senderNumeric, '|'); idx > 0 {
		senderNumeric = senderNumeric[:idx]
	}
	chType := msg.Channel
	if deps.ChannelMgr != nil {
		if t := deps.ChannelMgr.ChannelTypeForName(msg.Channel); t != "" {
			chType = t
		}
	}
	person, err := deps.ContactCollector.ResolveTenantPerson(ctx, chType, senderNumeric)
	if err != nil || person == nil || person.UserID == "" {
		return nil
	}
	return person
}

// isCommandOwner reports whether the caller may run chat commands at all. It
// reuses the same level set that guards granting directory access, so "who
// administers the bot" is one setting, not two.
func isCommandOwner(p *store.VerifiedPerson) bool {
	return p != nil && tools.IsDirectoryGrantLevel(p.Level)
}

// commandHelpText renders the registry. Only the owner gets this far, so it
// lists every command.
func commandHelpText(locale string) string {
	var b strings.Builder
	b.WriteString(i18n.T(locale, i18n.MsgCmdHelpTitle))
	for _, c := range chatcmd.All() {
		b.WriteString("\n• ")
		b.WriteString(c.Usage)
		b.WriteString(" — ")
		b.WriteString(i18n.T(locale, c.DescKey))
	}
	b.WriteString("\n\n")
	b.WriteString(i18n.T(locale, i18n.MsgCmdHelpHint))
	return b.String()
}

// modelChoice is one entry of the numbered model list.
type modelChoice struct {
	Provider string
	Model    string
}

func (m modelChoice) same(other modelChoice) bool {
	return m.Provider == other.Provider && m.Model == other.Model
}

// commandModelChoices returns the models this agent may run, in menu order.
// The first entry is always the agent's configured default; the rest are the
// fallback candidates already configured for it, so /swmodel can only pick a
// model an operator has set up — never an arbitrary string from a chat.
func commandModelChoices(ctx context.Context, deps *ConsumerDeps, agentID string) []modelChoice {
	ag := lookupAgentData(ctx, deps, agentID)
	if ag == nil {
		return nil
	}
	choices := []modelChoice{{Provider: ag.Provider, Model: ag.Model}}
	if fb := ag.ParseModelFallback(); fb != nil {
		for _, c := range fb.Candidates {
			cand := modelChoice{Provider: c.Provider, Model: c.Model}
			dup := false
			for _, existing := range choices {
				if existing.same(cand) {
					dup = true
					break
				}
			}
			if !dup {
				choices = append(choices, cand)
			}
		}
	}
	if len(choices) > maxModelChoices {
		choices = choices[:maxModelChoices]
	}
	return choices
}

// lookupAgentData fetches the agent by UUID or by key, whichever the routing
// produced.
func lookupAgentData(ctx context.Context, deps *ConsumerDeps, agentID string) *store.AgentData {
	if deps.AgentStore == nil || agentID == "" {
		return nil
	}
	var (
		ag  *store.AgentData
		err error
	)
	if id, parseErr := uuid.Parse(agentID); parseErr == nil {
		ag, err = deps.AgentStore.GetByID(ctx, id)
	} else {
		ag, err = deps.AgentStore.GetByKey(ctx, agentID)
	}
	if err != nil || ag == nil {
		return nil
	}
	return ag
}

// sessionModelOverride reads the model chosen for this conversation, if any.
func sessionModelOverride(ctx context.Context, deps *ConsumerDeps, sessionKey string) (modelChoice, bool) {
	if deps.SessStore == nil || sessionKey == "" {
		return modelChoice{}, false
	}
	data := deps.SessStore.Get(ctx, sessionKey)
	if data == nil || len(data.Metadata) == 0 {
		return modelChoice{}, false
	}
	model := data.Metadata[sessionMetaModelOverride]
	if model == "" {
		return modelChoice{}, false
	}
	return modelChoice{Provider: data.Metadata[sessionMetaProviderOverride], Model: model}, true
}

// sessionModelRunOverrides turns the model stored on a session by /swmodel
// into the per-request overrides a run takes.
//
// The provider is resolved here rather than stored as an object because a
// gateway restart or a credential change rebuilds the registry: the session
// holds the provider's name, and the live provider is looked up each turn. A
// name that no longer resolves falls back to the agent's own provider instead
// of failing the turn — the model name alone is still an improvement on
// ignoring the choice.
func sessionModelRunOverrides(ctx context.Context, deps *ConsumerDeps, sessionKey string, tenantID uuid.UUID) (string, providers.Provider) {
	override, ok := sessionModelOverride(ctx, deps, sessionKey)
	if !ok {
		return "", nil
	}
	if override.Provider == "" || deps.ProviderReg == nil {
		return override.Model, nil
	}
	prov, err := deps.ProviderReg.GetForTenant(tenantID, override.Provider)
	if err != nil {
		slog.Warn("chat command: the model chosen for this chat names a provider that is no longer configured",
			"session", sessionKey, "provider", override.Provider, "model", override.Model, "error", err)
		return override.Model, nil
	}
	return override.Model, prov
}

// runModelCommand implements both /model and /swmodel.
//
// They are the same command seen from two sides: /model shows what is in use
// and lists the alternatives, /swmodel switches. Either accepts a number, so
// nobody has to remember which word takes the argument.
func runModelCommand(ctx context.Context, deps *ConsumerDeps, locale, agentID, sessionKey, args string, switching bool) string {
	choices := commandModelChoices(ctx, deps, agentID)
	if len(choices) == 0 {
		return i18n.T(locale, i18n.MsgCmdUnavailable)
	}
	current := choices[0]
	if override, ok := sessionModelOverride(ctx, deps, sessionKey); ok {
		current = override
	}

	if args == "" {
		if switching {
			return modelListText(locale, choices, current) + "\n" + i18n.T(locale, i18n.MsgCmdModelPickWhich)
		}
		return modelListText(locale, choices, current)
	}

	pick, err := strconv.Atoi(strings.TrimSpace(args))
	if err != nil || pick < 1 || pick > len(choices) {
		return i18n.T(locale, i18n.MsgCmdModelBadPick, args)
	}
	target := choices[pick-1]
	if target.same(current) {
		return i18n.T(locale, i18n.MsgCmdModelSame, target.Model)
	}

	// Entry 1 is the agent's own default: choosing it clears the override
	// rather than pinning the same value, so the conversation goes back to
	// following the agent's configuration.
	meta := map[string]string{sessionMetaModelOverride: "", sessionMetaProviderOverride: ""}
	if pick > 1 {
		meta[sessionMetaModelOverride] = target.Model
		meta[sessionMetaProviderOverride] = target.Provider
	}
	if deps.SessStore == nil {
		return i18n.T(locale, i18n.MsgCmdUnavailable)
	}
	deps.SessStore.SetSessionMetadata(ctx, sessionKey, meta)
	if err := deps.SessStore.Save(ctx, sessionKey); err != nil {
		slog.Warn("chat command: could not save the model choice", "session", sessionKey, "error", err)
	}
	slog.Info("chat command: model switched",
		"session", sessionKey, "provider", target.Provider, "model", target.Model, "default", pick == 1)

	if pick == 1 {
		return i18n.T(locale, i18n.MsgCmdModelReset, target.Model, target.Provider)
	}
	return i18n.T(locale, i18n.MsgCmdModelSwitched, target.Model, target.Provider)
}

// modelListText renders the current model and the numbered alternatives.
func modelListText(locale string, choices []modelChoice, current modelChoice) string {
	var b strings.Builder
	b.WriteString(i18n.T(locale, i18n.MsgCmdModelCurrent, current.Model, current.Provider))
	if len(choices) < 2 {
		b.WriteString("\n\n")
		b.WriteString(i18n.T(locale, i18n.MsgCmdModelNoList))
		return b.String()
	}
	b.WriteString("\n\n")
	b.WriteString(i18n.T(locale, i18n.MsgCmdModelListTitle))
	for i, c := range choices {
		b.WriteString(fmt.Sprintf("\n%d. %s (%s)", i+1, c.Model, c.Provider))
		if c.same(current) {
			b.WriteString(" ✅")
		}
	}
	return b.String()
}

// runStatusCommand reports what the bot is actually running right now: which
// agent answers this chat, on which model, and how long the conversation has
// grown. It reads live state rather than asking the model to describe itself.
func runStatusCommand(ctx context.Context, deps *ConsumerDeps, locale string, msg bus.InboundMessage, agentID, sessionKey string) string {
	var b strings.Builder
	b.WriteString(i18n.T(locale, i18n.MsgCmdStatusTitle))

	agentName := agentID
	if ag := lookupAgentData(ctx, deps, agentID); ag != nil {
		agentName = ag.AgentKey
		if ag.DisplayName != "" {
			agentName = ag.DisplayName
		}
	}
	b.WriteString("\n• ")
	b.WriteString(i18n.T(locale, i18n.MsgCmdStatusAgent, agentName))

	if choices := commandModelChoices(ctx, deps, agentID); len(choices) > 0 {
		current := choices[0]
		if override, ok := sessionModelOverride(ctx, deps, sessionKey); ok {
			current = override
		}
		b.WriteString("\n• ")
		b.WriteString(i18n.T(locale, i18n.MsgCmdStatusModel, current.Model, current.Provider))
	}

	b.WriteString("\n• ")
	b.WriteString(i18n.T(locale, i18n.MsgCmdStatusChannel, msg.Channel))

	if deps.SessStore != nil {
		if data := deps.SessStore.Get(ctx, sessionKey); data != nil {
			b.WriteString("\n• ")
			b.WriteString(i18n.T(locale, i18n.MsgCmdStatusMessages, len(data.Messages)))
			b.WriteString("\n• ")
			b.WriteString(i18n.T(locale, i18n.MsgCmdStatusTokens,
				strconv.FormatInt(data.InputTokens, 10), strconv.FormatInt(data.OutputTokens, 10)))
		}
	}
	return b.String()
}

// resetChatSession clears the conversation behind a session key.
func resetChatSession(ctx context.Context, deps *ConsumerDeps, sessionKey string) {
	if deps.SessStore == nil || sessionKey == "" {
		return
	}
	deps.SessStore.Reset(ctx, sessionKey)
	if err := deps.SessStore.Save(ctx, sessionKey); err != nil {
		slog.Warn("chat command: could not save the reset session", "session", sessionKey, "error", err)
	}
	providers.ResetCLISession("", sessionKey)
}
