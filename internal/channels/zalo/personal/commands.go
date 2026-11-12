package personal

import (
	"log/slog"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// dispatchCommand recognises a slash command and forwards it to the gateway
// as a command rather than as something to answer.
//
// It reports whether the message was a command. The caller stops its normal
// handling when it was: a command must not be quoted, must not pull media
// down, must not show a typing indicator, and must not join the conversation
// history the model is later shown.
//
// Recognising the command here — in code, against a fixed registry — is the
// point of the exercise. The model used to be handed "/help" like any other
// message and answered from its own imagination, listing commands that did
// not exist. Now the registry is the only source of what the bot will answer.
func (c *Channel) dispatchCommand(text, senderID, threadID, messageID, senderName string, threadType protocol.ThreadType) bool {
	name, args, ok := chatcmd.Parse(text)
	if !ok {
		return false
	}

	peerKind := "direct"
	metadata := map[string]string{
		"message_id":            messageID,
		"platform":              channels.TypeZaloPersonal,
		"display_name":          channels.SanitizeDisplayName(senderName),
		chatcmd.MetaCommand:     name,
		chatcmd.MetaCommandArgs: args,
		chatcmd.MetaCommandRaw:  text,
	}
	if threadType == protocol.ThreadTypeGroup {
		peerKind = "group"
		metadata["group_id"] = threadID
	}

	slog.Info("zalo_personal: chat command",
		"command", name, "sender", senderID, "thread", threadID, "peer_kind", peerKind)

	// The access policy has already been enforced by the caller.
	c.HandleAuthorizedMessage(senderID, threadID, text, nil, metadata, peerKind)
	return true
}
