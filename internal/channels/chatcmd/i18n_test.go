package chatcmd_test

import (
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
)

// TestEveryDescriptionIsTranslated guards the one failure this registry can
// produce silently: a command added without its description key, which would
// then print the raw key ("cmd.desc.whatever") to the person reading /help.
func TestEveryDescriptionIsTranslated(t *testing.T) {
	locales := []string{i18n.LocaleEN, i18n.LocaleVI, i18n.LocaleZH}
	for _, c := range chatcmd.All() {
		for _, locale := range locales {
			if got := i18n.T(locale, c.DescKey); got == c.DescKey {
				t.Errorf("/%s: no %s translation for %q", c.Name, locale, c.DescKey)
			}
		}
	}
}

// TestCommandRepliesAreTranslated covers the reply templates the same way.
func TestCommandRepliesAreTranslated(t *testing.T) {
	keys := []string{
		i18n.MsgCmdHelpTitle,
		i18n.MsgCmdHelpHint,
		i18n.MsgCmdUnknown,
		i18n.MsgCmdOwnerOnly,
		i18n.MsgCmdModelCurrent,
		i18n.MsgCmdModelListTitle,
		i18n.MsgCmdModelNoList,
		i18n.MsgCmdModelBadPick,
		i18n.MsgCmdModelSwitched,
		i18n.MsgCmdModelSame,
		i18n.MsgCmdModelReset,
		i18n.MsgCmdModelPickWhich,
		i18n.MsgCmdNewDone,
		i18n.MsgCmdStopDone,
		i18n.MsgCmdStopNothing,
		i18n.MsgCmdStatusTitle,
		i18n.MsgCmdStatusAgent,
		i18n.MsgCmdStatusModel,
		i18n.MsgCmdStatusMessages,
		i18n.MsgCmdStatusTokens,
		i18n.MsgCmdStatusChannel,
		i18n.MsgCmdUnavailable,
		i18n.MsgStaffDMOnly,
		i18n.MsgStaffCheckTitle,
		i18n.MsgStaffUsageActivate,
		i18n.MsgStaffUsageRevoke,
		i18n.MsgStaffPlanTitle,
		i18n.MsgStaffPlanConfirm,
		i18n.MsgStaffRunTitle,
		i18n.MsgStaffRevokeTitle,
		i18n.MsgStaffRevokeConfirm,
		i18n.MsgStaffWelcome,
		i18n.MsgStaffFriendNote,
		i18n.MsgFunUsage,
		i18n.MsgFunOn,
		i18n.MsgFunLevelSet,
		i18n.MsgFunOff,
		i18n.MsgFunListTitle,
		i18n.MsgFunRules,
		i18n.MsgFunPaceHigh,
	}
	for _, locale := range []string{i18n.LocaleEN, i18n.LocaleVI, i18n.LocaleZH} {
		for _, key := range keys {
			if got := i18n.T(locale, key); got == key {
				t.Errorf("no %s translation for %q", locale, key)
			}
		}
	}
}
