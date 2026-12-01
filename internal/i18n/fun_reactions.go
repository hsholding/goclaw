package i18n

// Messages of the owner's /vui command: "chế độ vui", where the bot now and
// then drops a reaction on group messages that did not address it. Kept in
// their own file, like the staff commands, so the feature can be added or
// dropped without touching the large catalogs.
const (
	MsgCmdDescFun = "cmd.desc.fun"

	MsgFunUnavailable = "fun.unavailable"
	MsgFunUsage       = "fun.usage"
	MsgFunOn          = "fun.on"            // group name, level, level description
	MsgFunLevelSet    = "fun.level_set"     // group name, level, level description
	MsgFunAlreadyOn   = "fun.already_on"    // group name, level
	MsgFunOff         = "fun.off"           // group name
	MsgFunAlreadyOff  = "fun.already_off"   // group name
	MsgFunStatusOn    = "fun.status_on"     // group name, level, level description
	MsgFunListTitle   = "fun.list_title"    //
	MsgFunListItem    = "fun.list_item"     // group name, level
	MsgFunListEmpty   = "fun.list_empty"    //
	MsgFunNoGroup     = "fun.no_group"      // what was typed
	MsgFunManyGroups  = "fun.many_groups"   // what was typed, the candidates
	MsgFunNoGroupList = "fun.no_group_list" // the channel could not list its groups
	MsgFunSaveFailed  = "fun.save_failed"   // error
	MsgFunRules       = "fun.rules"         // what every level has in common

	MsgFunLevelLow    = "fun.level.low"
	MsgFunLevelMedium = "fun.level.medium"
	MsgFunLevelHigh   = "fun.level.high"
	MsgFunPaceLow     = "fun.pace.low"
	MsgFunPaceMedium  = "fun.pace.medium"
	MsgFunPaceHigh    = "fun.pace.high"
)

func init() {
	register(LocaleEN, map[string]string{
		MsgCmdDescFun: "fun mode: the bot drops a reaction now and then in a group",

		MsgFunUnavailable: "Fun mode is not set up on this server.",
		MsgFunUsage: "How to use /vui:\n" +
			"• In a group, tag the bot: /vui bat [it|vua|nhieu] to turn it on, /vui tat to turn it off, /vui to see its state.\n" +
			"• In a direct chat: /vui bat <group name> [level], /vui tat <group name>, /vui to list the groups it is on in.",
		MsgFunOn:          "Fun mode is on in %s, level %s: %s.",
		MsgFunLevelSet:    "Fun mode in %s is now level %s: %s.",
		MsgFunAlreadyOn:   "Fun mode is already on in %s, level %s.",
		MsgFunOff:         "Fun mode is off in %s.",
		MsgFunAlreadyOff:  "Fun mode is not on in %s.",
		MsgFunStatusOn:    "Fun mode is on in %s, level %s: %s.",
		MsgFunListTitle:   "Fun mode is on in:",
		MsgFunListItem:    "• %s — level %s",
		MsgFunListEmpty:   "Fun mode is not on in any group.",
		MsgFunNoGroup:     "No group the bot is in is called \"%s\".",
		MsgFunManyGroups:  "Several groups match \"%s\": %s. Type more of the name.",
		MsgFunNoGroupList: "Could not list the bot's groups just now; try again in a moment.",
		MsgFunSaveFailed:  "Could not save that: %s",
		MsgFunRules:       "Only on messages from the company's own people that do not tag the bot, 07:00–23:00; no teasing reactions on the owner's messages.",

		MsgFunLevelLow:    "low",
		MsgFunLevelMedium: "medium",
		MsgFunLevelHigh:   "high",
		MsgFunPaceLow:     "about 1 message in 10, at least 30 minutes apart, at most 5 a day",
		MsgFunPaceMedium:  "about 1 message in 5, at least 15 minutes apart, at most 10 a day",
		MsgFunPaceHigh:    "about 1 message in 3, at least 5 minutes apart, at most 20 a day",
	})

	register(LocaleVI, map[string]string{
		MsgCmdDescFun: "chế độ vui: bot thả cảm xúc ngẫu nhiên trong nhóm",

		MsgFunUnavailable: "Chế độ vui chưa được cài trên máy chủ này.",
		MsgFunUsage: "Cách dùng /vui:\n" +
			"• Trong nhóm, tag bot rồi gõ: /vui bat [it|vua|nhieu] để bật, /vui tat để tắt, /vui để xem đang bật hay tắt.\n" +
			"• Nhắn riêng: /vui bat <tên nhóm> [mức], /vui tat <tên nhóm>, /vui để xem các nhóm đang bật.",
		MsgFunOn:          "Đã bật chế độ vui cho nhóm %s, mức %s: %s.",
		MsgFunLevelSet:    "Đã đổi chế độ vui của nhóm %s sang mức %s: %s.",
		MsgFunAlreadyOn:   "Nhóm %s đang bật chế độ vui sẵn rồi, mức %s.",
		MsgFunOff:         "Đã tắt chế độ vui cho nhóm %s.",
		MsgFunAlreadyOff:  "Nhóm %s chưa bật chế độ vui.",
		MsgFunStatusOn:    "Nhóm %s đang bật chế độ vui, mức %s: %s.",
		MsgFunListTitle:   "Chế độ vui đang bật ở:",
		MsgFunListItem:    "• %s — mức %s",
		MsgFunListEmpty:   "Chưa nhóm nào bật chế độ vui.",
		MsgFunNoGroup:     "Em không thấy nhóm nào tên \"%s\" mà bot đang ở trong.",
		MsgFunManyGroups:  "Có nhiều nhóm khớp \"%s\": %s. Anh gõ rõ tên hơn giúp em.",
		MsgFunNoGroupList: "Em chưa lấy được danh sách nhóm, anh thử lại sau ít phút nhé.",
		MsgFunSaveFailed:  "Em chưa lưu được: %s",
		MsgFunRules:       "Bot chỉ thả vào tin của nhân sự công ty không tag bot, từ 07:00 đến 23:00; tin của chủ bot chỉ nhận loại khen, không nhận loại trêu.",

		MsgFunLevelLow:    "ít",
		MsgFunLevelMedium: "vừa",
		MsgFunLevelHigh:   "nhiều",
		MsgFunPaceLow:     "khoảng 1/10 số tin, cách nhau ít nhất 30 phút, tối đa 5 lần một ngày",
		MsgFunPaceMedium:  "khoảng 1/5 số tin, cách nhau ít nhất 15 phút, tối đa 10 lần một ngày",
		MsgFunPaceHigh:    "khoảng 1/3 số tin, cách nhau ít nhất 5 phút, tối đa 20 lần một ngày",
	})

	register(LocaleZH, map[string]string{
		MsgCmdDescFun: "娱乐模式：机器人在群里偶尔给消息点表情",

		MsgFunUnavailable: "此服务器未启用娱乐模式。",
		MsgFunUsage: "/vui 用法：\n" +
			"• 在群里 @机器人：/vui bat [it|vua|nhieu] 开启，/vui tat 关闭，/vui 查看状态。\n" +
			"• 私聊：/vui bat <群名> [级别]，/vui tat <群名>，/vui 列出已开启的群。",
		MsgFunOn:          "已在 %s 开启娱乐模式，级别 %s：%s。",
		MsgFunLevelSet:    "%s 的娱乐模式已改为级别 %s：%s。",
		MsgFunAlreadyOn:   "%s 已开启娱乐模式，级别 %s。",
		MsgFunOff:         "已在 %s 关闭娱乐模式。",
		MsgFunAlreadyOff:  "%s 未开启娱乐模式。",
		MsgFunStatusOn:    "%s 已开启娱乐模式，级别 %s：%s。",
		MsgFunListTitle:   "已开启娱乐模式的群：",
		MsgFunListItem:    "• %s — 级别 %s",
		MsgFunListEmpty:   "没有群开启娱乐模式。",
		MsgFunNoGroup:     "机器人所在的群中没有名为“%s”的群。",
		MsgFunManyGroups:  "有多个群匹配“%s”：%s。请输入更完整的群名。",
		MsgFunNoGroupList: "暂时无法获取群列表，请稍后再试。",
		MsgFunSaveFailed:  "保存失败：%s",
		MsgFunRules:       "只对公司员工未 @机器人 的消息点表情，时间 07:00–23:00；对机器人主人的消息只用夸奖类表情。",

		MsgFunLevelLow:    "少",
		MsgFunLevelMedium: "中",
		MsgFunLevelHigh:   "多",
		MsgFunPaceLow:     "约每 10 条消息 1 次，间隔至少 30 分钟，每天最多 5 次",
		MsgFunPaceMedium:  "约每 5 条消息 1 次，间隔至少 15 分钟，每天最多 10 次",
		MsgFunPaceHigh:    "约每 3 条消息 1 次，间隔至少 5 分钟，每天最多 20 次",
	})
}
