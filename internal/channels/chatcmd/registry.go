// Package chatcmd is the catalogue of slash commands a person can type at the
// bot in a chat channel.
//
// It exists so that the commands the bot advertises and the commands the
// gateway actually runs are the same list. Before it, a channel had a couple
// of hard-coded commands and the model was left to answer "/help" from its own
// imagination — which it did, inventing commands that never existed. Every
// command the bot will answer is registered here; anything else gets a short
// "no such command" reply instead of reaching the model.
//
// Every command is reserved for the bot's owner — a person holding a grant
// level (GOCLAW_DIRECTORY_GRANT_LEVELS, default "chu,owner"). Anyone else who
// types one, /help included, gets a fixed refusal from the gateway and is told
// to write normally. There is no per-command switch: one rule for all of them
// is a rule nobody has to remember the exceptions to.
package chatcmd

import "strings"

// Metadata keys set on an inbound message that was recognised as a command.
// The channel sets them; the gateway consumer reads them and runs the command
// instead of scheduling an agent turn.
const (
	// MetaCommand holds the canonical command name, without the slash.
	MetaCommand = "chat_command"
	// MetaCommandArgs holds everything after the command name, trimmed.
	MetaCommandArgs = "chat_command_args"
	// MetaCommandRaw holds the text the person actually typed, for logging
	// and for the "no such command" reply.
	MetaCommandRaw = "chat_command_raw"
)

// Unknown is the canonical name used when the text looked like a command but
// matched nothing in the registry. It is handled like any other command so
// that the reply comes from the gateway, never from the model.
const Unknown = "unknown"

// Command is one slash command.
type Command struct {
	// Name is the canonical form, without the slash.
	Name string
	// Aliases are other spellings that reach the same command. Vietnamese and
	// English spellings both appear here so neither has to be memorised.
	Aliases []string
	// Usage is shown in the help list, including the slash.
	Usage string
	// DescKey is the i18n key of the one-line description.
	DescKey string
}

// Command names. Referenced by the gateway's dispatcher.
const (
	CmdHelp        = "help"
	CmdModel       = "model"
	CmdSwModel     = "swmodel"
	CmdNew         = "moi"
	CmdStop        = "dung"
	CmdStatus      = "tinhtrang"
	CmdWork        = "viec"
	CmdWorkGiven   = "viecgiao"
	CmdWorkOverdue = "viectre"
	CmdCheck       = "check"
	CmdActivate    = "kichhoat"
	CmdRevoke      = "thuhoi"
	CmdFun         = "vui"
)

// commands is the registry, in the order /help lists them.
var commands = []Command{
	{
		Name:    CmdHelp,
		Aliases: []string{"?", "lenh", "trogiup", "giupdo"},
		Usage:   "/help",
		DescKey: "cmd.desc.help",
	},
	{
		Name:    CmdModel,
		Aliases: []string{"models", "m"},
		Usage:   "/model [1-9]",
		DescKey: "cmd.desc.model",
	},
	{
		Name:    CmdSwModel,
		Aliases: []string{"sw", "doimodel", "switch"},
		Usage:   "/swmodel [1-9]",
		DescKey: "cmd.desc.swmodel",
	},
	{
		Name:    CmdNew,
		Aliases: []string{"new", "reset", "moichat"},
		Usage:   "/moi",
		DescKey: "cmd.desc.new",
	},
	{
		Name:    CmdStop,
		Aliases: []string{"stop", "huy", "ngung"},
		Usage:   "/dung",
		DescKey: "cmd.desc.stop",
	},
	{
		// The three lists are three commands rather than one command with a
		// word after it, so every one of them is a single thing to type. A
		// command with an argument is a command people get wrong.
		Name:    CmdWork,
		Aliases: []string{"congviec", "task", "tasks", "viecs"},
		Usage:   "/viec",
		DescKey: "cmd.desc.work",
	},
	{
		Name:    CmdWorkGiven,
		Aliases: []string{"giaoviec", "viecdagiao", "taskgiao"},
		Usage:   "/viecgiao",
		DescKey: "cmd.desc.work_given",
	},
	{
		Name:    CmdWorkOverdue,
		Aliases: []string{"viectrehan", "trehan", "tasktre"},
		Usage:   "/viectre",
		DescKey: "cmd.desc.work_overdue",
	},
	{
		// Who in the company can chat with the bot, and changing that. The
		// two that change something take names and then wait for "ok".
		Name:    CmdCheck,
		Aliases: []string{"kiemtra", "nhansu", "ketnoi"},
		Usage:   "/check",
		DescKey: "cmd.desc.check",
	},
	{
		Name:    CmdActivate,
		Aliases: []string{"activate", "kichhoatsale"},
		Usage:   "/kichhoat <tên>, <tên>",
		DescKey: "cmd.desc.activate",
	},
	{
		Name:    CmdRevoke,
		Aliases: []string{"revoke", "thuhoisale"},
		Usage:   "/thuhoi <tên>, <tên>",
		DescKey: "cmd.desc.revoke",
	},
	{
		// "Chế độ vui": the bot drops a reaction now and then on group
		// messages that did not address it. Switched per group.
		Name:    CmdFun,
		Aliases: []string{"funmode", "camxuc", "thacamxuc"},
		Usage:   "/vui bat|tat [it|vua|nhieu]",
		DescKey: "cmd.desc.fun",
	},
	{
		Name:    CmdStatus,
		Aliases: []string{"status", "trangthai"},
		Usage:   "/tinhtrang",
		DescKey: "cmd.desc.status",
	},
}

// byName resolves a canonical name or alias to its command.
var byName = func() map[string]*Command {
	m := make(map[string]*Command, len(commands)*3)
	for i := range commands {
		c := &commands[i]
		m[c.Name] = c
		for _, a := range c.Aliases {
			m[a] = c
		}
	}
	return m
}()

// All returns the registry in help order. The slice is a copy, so a caller
// cannot reorder the registry for everyone else.
func All() []Command {
	out := make([]Command, len(commands))
	copy(out, commands)
	return out
}

// Lookup resolves a typed name (without the slash, any case) to a command.
func Lookup(name string) (*Command, bool) {
	c, ok := byName[strings.ToLower(strings.TrimSpace(name))]
	return c, ok
}
