package cmd

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/funreact"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// funReactionsFile, in the data directory, replaces the built-in reaction
// list of "chế độ vui" when present. Same JSON as Ant CRM's list.
const funReactionsFile = "fun-reactions.json"

// setupFunReactions installs the per-group switch of "chế độ vui" for the
// channel to read. It is off in every group until the owner turns it on, so
// there is no gateway-wide switch to set first.
func setupFunReactions(configs store.SystemConfigStore, dataDir string) {
	if configs == nil {
		return
	}
	funreact.Setup(funreact.NewStore(masterKV{configs}), tools.IsDirectoryGrantLevel, filepath.Join(dataDir, funReactionsFile))
}

// runFunCommand answers /vui. In a group (the bot tagged) it acts on that
// group; in a direct chat it takes the group's name.
func runFunCommand(ctx context.Context, deps *ConsumerDeps, locale string, msg bus.InboundMessage, caller *store.VerifiedPerson, args string) string {
	st := funreact.Active()
	if st == nil {
		return i18n.T(locale, i18n.MsgFunUnavailable)
	}
	words := strings.Fields(args)
	action := ""
	if len(words) > 0 {
		action = strings.TrimSpace(motivation.Fold(words[0]))
		words = words[1:]
	}
	var level funreact.Level
	if len(words) > 0 {
		if l, ok := funreact.ParseLevel(words[len(words)-1]); ok {
			level = l
			words = words[:len(words)-1]
		}
	}
	// "/vui nhieu" alone: on, at that level.
	if l, ok := funreact.ParseLevel(action); ok && len(words) == 0 {
		action, level = "bat", l
	}
	query := strings.Join(words, " ")
	inGroup := msg.PeerKind == "group"

	var on bool
	switch action {
	case "":
		if !inGroup {
			return funList(ctx, st, locale)
		}
	case "bat", "on", "mo":
		on = true
	case "tat", "off", "dung", "ngung":
	default:
		return i18n.T(locale, i18n.MsgFunUsage)
	}

	chatID, name, problem := funTarget(ctx, deps, st, locale, msg, query)
	if problem != "" {
		return problem
	}
	current, isOn := st.Get(ctx, msg.Channel, chatID)

	if action == "" { // the state of this group
		if !isOn {
			return i18n.T(locale, i18n.MsgFunAlreadyOff, name)
		}
		return i18n.T(locale, i18n.MsgFunStatusOn, name, funLevelName(locale, current.Level), funPace(locale, current.Level))
	}

	if on && level == "" {
		level = funreact.LevelMedium
		if isOn {
			level = current.Level
		}
	}
	by := ""
	if caller != nil {
		by = caller.UserID
	}
	g := funreact.Group{Channel: msg.Channel, ChatID: chatID, Name: name, Level: level, By: by, Since: time.Now()}
	change, err := st.Set(ctx, g, on)
	if err != nil {
		return i18n.T(locale, i18n.MsgFunSaveFailed, err.Error())
	}
	switch change {
	case funreact.TurnedOn:
		return i18n.T(locale, i18n.MsgFunOn, name, funLevelName(locale, level), funPace(locale, level)) +
			"\n" + i18n.T(locale, i18n.MsgFunRules)
	case funreact.LevelChanged:
		return i18n.T(locale, i18n.MsgFunLevelSet, name, funLevelName(locale, level), funPace(locale, level))
	case funreact.TurnedOff:
		return i18n.T(locale, i18n.MsgFunOff, name)
	}
	if on {
		return i18n.T(locale, i18n.MsgFunAlreadyOn, name, funLevelName(locale, current.Level))
	}
	return i18n.T(locale, i18n.MsgFunAlreadyOff, name)
}

// funTarget finds the group a /vui command is about: the group it was typed
// in, or the one whose name was given. The groups are the bot's current ones
// plus any still switched on (so a group the bot has left can be turned off).
// On failure the third value is the reply to send.
func funTarget(ctx context.Context, deps *ConsumerDeps, st *funreact.Store, locale string, msg bus.InboundMessage, query string) (chatID, name, problem string) {
	type cand struct{ id, name string }
	var cands []cand
	seen := map[string]bool{}
	listed := false
	if deps.ChannelMgr != nil {
		if groups, err := deps.ChannelMgr.ListGroups(ctx, msg.Channel); err == nil {
			listed = true
			for _, g := range groups {
				cands = append(cands, cand{g.GroupID, g.Name})
				seen[g.GroupID] = true
			}
		}
	}
	if stored, err := st.List(ctx); err == nil {
		for _, g := range stored {
			if g.Channel == msg.Channel && !seen[g.ChatID] {
				cands = append(cands, cand{g.ChatID, g.Name})
				seen[g.ChatID] = true
			}
		}
	}

	if msg.PeerKind == "group" && strings.TrimSpace(query) == "" {
		name := msg.Metadata["chat_title"]
		for _, c := range cands {
			if c.id == msg.ChatID && c.name != "" {
				name = c.name
			}
		}
		if name == "" {
			name = msg.ChatID
		}
		return msg.ChatID, name, ""
	}
	if strings.TrimSpace(query) == "" {
		return "", "", i18n.T(locale, i18n.MsgFunUsage)
	}
	if !listed && len(cands) == 0 {
		return "", "", i18n.T(locale, i18n.MsgFunNoGroupList)
	}

	fq := motivation.Fold(query)
	var hits []cand
	for _, c := range cands {
		fn := motivation.Fold(c.name)
		if fn == fq {
			return c.id, c.name, "" // the exact name wins over partial matches
		}
		if strings.TrimSpace(fq) != "" && strings.Contains(fn, fq) {
			hits = append(hits, c)
		}
	}
	switch len(hits) {
	case 0:
		return "", "", i18n.T(locale, i18n.MsgFunNoGroup, query)
	case 1:
		return hits[0].id, hits[0].name, ""
	}
	names := make([]string, 0, 5)
	for i, h := range hits {
		if i == 5 {
			names = append(names, "…")
			break
		}
		names = append(names, h.name)
	}
	return "", "", i18n.T(locale, i18n.MsgFunManyGroups, query, strings.Join(names, "; "))
}

func funList(ctx context.Context, st *funreact.Store, locale string) string {
	groups, err := st.List(ctx)
	if err != nil {
		return i18n.T(locale, i18n.MsgFunSaveFailed, err.Error())
	}
	if len(groups) == 0 {
		return i18n.T(locale, i18n.MsgFunListEmpty)
	}
	var b strings.Builder
	b.WriteString(i18n.T(locale, i18n.MsgFunListTitle))
	for _, g := range groups {
		name := g.Name
		if name == "" {
			name = g.ChatID
		}
		b.WriteString("\n")
		b.WriteString(i18n.T(locale, i18n.MsgFunListItem, name, funLevelName(locale, g.Level)))
	}
	return b.String()
}

func funLevelName(locale string, l funreact.Level) string {
	switch l {
	case funreact.LevelLow:
		return i18n.T(locale, i18n.MsgFunLevelLow)
	case funreact.LevelHigh:
		return i18n.T(locale, i18n.MsgFunLevelHigh)
	default:
		return i18n.T(locale, i18n.MsgFunLevelMedium)
	}
}

func funPace(locale string, l funreact.Level) string {
	switch l {
	case funreact.LevelLow:
		return i18n.T(locale, i18n.MsgFunPaceLow)
	case funreact.LevelHigh:
		return i18n.T(locale, i18n.MsgFunPaceHigh)
	default:
		return i18n.T(locale, i18n.MsgFunPaceMedium)
	}
}
