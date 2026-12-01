package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
)

// Every chat command is the owner's. Someone who is not — here a sender the
// directory cannot resolve — gets the same fixed refusal for /help, for a
// command that would only touch their own chat, and for a mistyped word.
func TestChatCommandsRefuseEveryoneButTheOwner(t *testing.T) {
	want := i18n.T(i18n.LocaleEN, i18n.MsgCmdOwnerOnly)
	for _, name := range []string{chatcmd.CmdHelp, chatcmd.CmdWork, chatcmd.CmdNew, chatcmd.CmdStop, chatcmd.Unknown} {
		mb := bus.New()
		deps := &ConsumerDeps{MsgBus: mb}
		msg := bus.InboundMessage{
			Channel:  "zalo-test",
			ChatID:   "chat-1",
			SenderID: "12345",
			Metadata: map[string]string{chatcmd.MetaCommand: name, chatcmd.MetaCommandArgs: "abc"},
		}
		if !handleChatCommand(msg, deps) {
			t.Fatalf("/%s: not handled as a command", name)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		out, ok := mb.SubscribeOutbound(ctx)
		cancel()
		if !ok {
			t.Fatalf("/%s: no reply", name)
		}
		if out.Content != want {
			t.Errorf("/%s: reply %q, want the refusal %q", name, out.Content, want)
		}
	}
}

// The refusal must not name a command: it would tell a stranger which
// commands exist.
func TestOwnerOnlyRefusalNamesNoCommand(t *testing.T) {
	for _, loc := range []string{i18n.LocaleEN, i18n.LocaleVI, i18n.LocaleZH} {
		text := i18n.T(loc, i18n.MsgCmdOwnerOnly)
		if strings.Contains(text, "%") || strings.Contains(text, "help") {
			t.Errorf("%s refusal %q names a command or has a format verb", loc, text)
		}
	}
}

// Only the owner reaches /help, so it lists every registered command.
func TestCommandHelpListsEveryCommand(t *testing.T) {
	text := commandHelpText(i18n.LocaleEN)
	for _, c := range chatcmd.All() {
		if !strings.Contains(text, c.Usage) {
			t.Errorf("help is missing %s", c.Usage)
		}
	}
}
