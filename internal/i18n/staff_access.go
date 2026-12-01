package i18n

// Messages of the owner's /check, /kichhoat and /thuhoi commands: who in the
// company can chat with the bot, giving that to somebody (the bot writes to
// them first), and taking it away. Kept in their own file, like the pending
// digest, so the feature can be added or dropped without touching the large
// catalogs.
const (
	MsgCmdDescCheck    = "cmd.desc.check"    // "who in the company can chat with the bot"
	MsgCmdDescActivate = "cmd.desc.activate" // "let people chat with the bot; it writes to them first"
	MsgCmdDescRevoke   = "cmd.desc.revoke"   // "stop people chatting with the bot"

	MsgStaffDMOnly    = "staff.dm_only"
	MsgStaffNoChannel = "staff.no_channel"
	MsgStaffCRMDown   = "staff.crm_down"

	MsgStaffCheckTitle       = "staff.check.title"
	MsgStaffCheckActive      = "staff.check.active"
	MsgStaffCheckInactive    = "staff.check.inactive"
	MsgStaffCheckCRMOnly     = "staff.check.crm_only"
	MsgStaffCheckExternal    = "staff.check.external"
	MsgStaffCheckPhone       = "staff.check.phone"
	MsgStaffCheckNoPhone     = "staff.check.no_phone"
	MsgStaffCheckNotInCRM    = "staff.check.not_in_crm"
	MsgStaffCheckFooter      = "staff.check.footer"
	MsgStaffUsageActivate    = "staff.usage.activate"
	MsgStaffUsageRevoke      = "staff.usage.revoke"
	MsgStaffNothingPending   = "staff.pending.none"
	MsgStaffCancelled        = "staff.pending.cancelled"
	MsgStaffPlanning         = "staff.plan.working"
	MsgStaffPlanTitle        = "staff.plan.title"
	MsgStaffPlanByPhone      = "staff.plan.by_phone"
	MsgStaffPlanByGroup      = "staff.plan.by_group"
	MsgStaffPlanNewPerson    = "staff.plan.new_person"
	MsgStaffPlanSkipped      = "staff.plan.skipped"
	MsgStaffPlanIsActive     = "staff.plan.is_active"
	MsgStaffPlanIsOwner      = "staff.plan.is_owner"
	MsgStaffPlanIsExternal   = "staff.plan.is_external"
	MsgStaffPlanNotFound     = "staff.plan.not_found"
	MsgStaffPlanManyPeople   = "staff.plan.many_people"
	MsgStaffPlanNoAccount    = "staff.plan.no_account"
	MsgStaffPlanLookupFailed = "staff.plan.lookup_failed"
	MsgStaffPlanManyNicks    = "staff.plan.many_nicks"
	MsgStaffPlanNamesake     = "staff.plan.namesake"
	MsgStaffPlanTaken        = "staff.plan.taken"
	MsgStaffPlanWillSend     = "staff.plan.will_send"
	MsgStaffPlanConfirm      = "staff.plan.confirm"
	MsgStaffPlanNobody       = "staff.plan.nobody"
	MsgStaffPlanCapped       = "staff.plan.capped"
	MsgStaffRunStarted       = "staff.run.started"
	MsgStaffRunTitle         = "staff.run.title"
	MsgStaffRunOK            = "staff.run.ok"
	MsgStaffRunMsgFailed     = "staff.run.msg_failed"
	MsgStaffRunFailed        = "staff.run.failed"
	MsgStaffRunCRMCode       = "staff.run.crm_code"
	MsgStaffFriendSent       = "staff.friend.sent"
	MsgStaffFriendAlready    = "staff.friend.already"
	MsgStaffFriendAccepted   = "staff.friend.accepted"
	MsgStaffFriendFailed     = "staff.friend.failed"
	MsgStaffRevokeTitle      = "staff.revoke.title"
	MsgStaffRevokeItem       = "staff.revoke.item"
	MsgStaffRevokeInactive   = "staff.revoke.inactive"
	MsgStaffRevokeSkipped    = "staff.revoke.skipped"
	MsgStaffRevokeNotFound   = "staff.revoke.not_found"
	MsgStaffRevokeNote       = "staff.revoke.note"
	MsgStaffRevokeConfirm    = "staff.revoke.confirm"
	MsgStaffRevokeNobody     = "staff.revoke.nobody"
	MsgStaffRevokeDoneTitle  = "staff.revoke.done_title"
	MsgStaffRevokeDone       = "staff.revoke.done"
	MsgStaffHonorific        = "staff.honorific" // how somebody is addressed when the owner did not say
	MsgStaffWelcome          = "staff.welcome"   // default first message; a template file overrides it
	MsgStaffFriendNote       = "staff.friend_note"
)

func init() {
	register(LocaleEN, map[string]string{
		MsgCmdDescCheck:    "who in the company can chat with the bot",
		MsgCmdDescActivate: "let people chat with the bot — it writes to them first",
		MsgCmdDescRevoke:   "stop people chatting with the bot",

		MsgStaffDMOnly:    "This command lists people and their Zalo accounts, so it only works in a private chat with the bot.",
		MsgStaffNoChannel: "This command is not available on this gateway.",
		MsgStaffCRMDown:   "⚠️ Ant CRM did not answer, so phone numbers and CRM-only staff are missing below.",

		MsgStaffCheckTitle:       "👥 **Who can chat with the bot** · %s",
		MsgStaffCheckActive:      "✅ **Can chat: %d**",
		MsgStaffCheckInactive:    "⬜ **Not activated: %d**",
		MsgStaffCheckCRMOnly:     "🆕 **In Ant CRM, not in the bot's directory: %d**",
		MsgStaffCheckExternal:    "🤝 **Outside the company, with access: %d**",
		MsgStaffCheckPhone:       "phone in CRM",
		MsgStaffCheckNoPhone:     "no phone in CRM",
		MsgStaffCheckNotInCRM:    "not in CRM",
		MsgStaffCheckFooter:      "Activate: /kichhoat Name A, Name B · everyone not active yet: /kichhoat tatca · revoke: /thuhoi Name",
		MsgStaffUsageActivate:    "Name the people, separated by commas: /kichhoat anh Tạ Văn Thảo, chị Nguyễn Quỳnh Trâm\nEveryone not active yet: /kichhoat tatca\nA particular Zalo nick: /kichhoat Tạ Văn Thảo = Tạ Thảo",
		MsgStaffUsageRevoke:      "Name the people, separated by commas: /thuhoi Tạ Văn Thảo, Nguyễn Quỳnh Trâm",
		MsgStaffNothingPending:   "Nothing is waiting for your confirmation. Start again with %s.",
		MsgStaffCancelled:        "Cancelled. Nothing was sent or changed.",
		MsgStaffPlanning:         "Looking up the Zalo accounts of %d people…",
		MsgStaffPlanTitle:        "🔑 **Activate %d people** — nothing sent yet",
		MsgStaffPlanByPhone:      "%d. %s — nick \"%s\" (found by the phone number in Ant CRM)",
		MsgStaffPlanByGroup:      "%d. %s — nick \"%s\" (in the group %s with you)",
		MsgStaffPlanNewPerson:    "   ↳ added to the bot's directory as %s, staff level",
		MsgStaffPlanSkipped:      "**Not activated:**",
		MsgStaffPlanIsActive:     "• %s — can already chat with the bot",
		MsgStaffPlanIsOwner:      "• %s — the owner",
		MsgStaffPlanIsExternal:   "• %s — outside the company; not activated with this command",
		MsgStaffPlanNotFound:     "• \"%s\" — not in the bot's directory or in Ant CRM",
		MsgStaffPlanManyPeople:   "• \"%s\" — several people match: %s. Type the full name.",
		MsgStaffPlanNoAccount:    "• %s — no Zalo nick found: the phone number in Ant CRM finds nobody, and they are in no group with you and the bot",
		MsgStaffPlanLookupFailed: "• %s — could not look their Zalo account up just now (Zalo returned an error). Try again in a few minutes.",
		MsgStaffPlanManyNicks:    "• %s — several nicks could be theirs: %s. Pick one: /kichhoat %s = nick name",
		MsgStaffPlanNamesake:     "• %s — the nick \"%s\" belongs to the phone number of %s, not this person",
		MsgStaffPlanTaken:        "• %s — the nick \"%s\" is already linked to %s",
		MsgStaffPlanWillSend:     "Each of them gets a friend request and this message (shown for the first):",
		MsgStaffPlanConfirm:      "Type /kichhoat ok to send, /kichhoat huy to cancel. This expires in %d minutes.",
		MsgStaffPlanNobody:       "Nobody to activate.",
		MsgStaffPlanCapped:       "Only the first %d are taken this time, to stay under Zalo's limits. Run the command again for the others.",
		MsgStaffRunStarted:       "Activating %d people, one at a time. I will report when it is done.",
		MsgStaffRunTitle:         "🔑 **Activation done**",
		MsgStaffRunOK:            "✅ %s — can chat now · friend request %s · welcome message sent",
		MsgStaffRunMsgFailed:     "⚠️ %s — can chat now · friend request %s · the welcome message failed: %s",
		MsgStaffRunFailed:        "❌ %s — not activated: %s",
		MsgStaffRunCRMCode:       "Remember to give %s the code %s in Ant CRM, so task notices reach them.",
		MsgStaffFriendSent:       "sent",
		MsgStaffFriendAlready:    "not needed (already friends)",
		MsgStaffFriendAccepted:   "accepted (they had asked first)",
		MsgStaffFriendFailed:     "failed (%s)",
		MsgStaffRevokeTitle:      "🚫 **Revoke %d people** — nothing changed yet",
		MsgStaffRevokeItem:       "%d. %s — nick %s",
		MsgStaffRevokeInactive:   "• %s — not activated",
		MsgStaffRevokeSkipped:    "**Not revoked:**",
		MsgStaffRevokeNotFound:   "• \"%s\" — not in the bot's directory",
		MsgStaffRevokeNote:       "After this the bot no longer answers them. It does not tell them.",
		MsgStaffRevokeConfirm:    "Type /thuhoi ok to revoke, /thuhoi huy to cancel. This expires in %d minutes.",
		MsgStaffRevokeNobody:     "Nobody to revoke.",
		MsgStaffRevokeDoneTitle:  "🚫 **Revoked**",
		MsgStaffRevokeDone:       "✅ %s — no longer chats with the bot",
		MsgStaffHonorific:        "",
		MsgStaffWelcome: "Hello {ten}, I am the company's assistant. I have been set up to help you with your daily work.\n\n" +
			"Message me here whenever you need:\n" +
			"• Task reminders: tasks given to you, and those due soon or overdue.\n" +
			"• Customer care: the customers you look after, and what to write to them.\n" +
			"• Your work: see your tasks and update their progress right here.\n" +
			"• Appointments: a reminder before each meeting with a customer.\n" +
			"• Projects: policies, prices, available units and legal papers.\n\n" +
			"To start, try \"my tasks today\". Please accept my friend request so my messages do not end up among messages from strangers.",
		MsgStaffFriendNote: "I am the company's assistant, set up to help you with your daily work.",
	})
	register(LocaleVI, map[string]string{
		MsgCmdDescCheck:    "xem ai trong công ty đang nhắn được với bot",
		MsgCmdDescActivate: "kích hoạt người nhắn với bot — bot chủ động nhắn trước",
		MsgCmdDescRevoke:   "thu hồi, không cho nhắn với bot nữa",

		MsgStaffDMOnly:    "Lệnh này liệt kê người và nick Zalo của họ nên chỉ dùng trong tin nhắn riêng với bot.",
		MsgStaffNoChannel: "Lệnh này chưa bật trên máy chủ này.",
		MsgStaffCRMDown:   "⚠️ Ant CRM chưa trả lời nên phần số điện thoại và người chỉ có trên CRM đang thiếu.",

		MsgStaffCheckTitle:       "👥 **Ai đang nhắn được với bot** · %s",
		MsgStaffCheckActive:      "✅ **Đang nhắn được: %d**",
		MsgStaffCheckInactive:    "⬜ **Chưa kích hoạt: %d**",
		MsgStaffCheckCRMOnly:     "🆕 **Có trên Ant CRM, chưa có trong danh bạ bot: %d**",
		MsgStaffCheckExternal:    "🤝 **Người ngoài công ty đã liên kết: %d**",
		MsgStaffCheckPhone:       "có SĐT trên CRM",
		MsgStaffCheckNoPhone:     "CRM chưa có SĐT",
		MsgStaffCheckNotInCRM:    "không có trên CRM",
		MsgStaffCheckFooter:      "Kích hoạt: /kichhoat Tên A, Tên B · tất cả người chưa kích hoạt: /kichhoat tatca · thu hồi: /thuhoi Tên",
		MsgStaffUsageActivate:    "Gõ tên người cần kích hoạt, cách nhau bằng dấu phẩy: /kichhoat anh Tạ Văn Thảo, chị Nguyễn Quỳnh Trâm\nTất cả người chưa kích hoạt: /kichhoat tatca\nChọn đúng một nick Zalo: /kichhoat Tạ Văn Thảo = Tạ Thảo",
		MsgStaffUsageRevoke:      "Gõ tên người cần thu hồi, cách nhau bằng dấu phẩy: /thuhoi Tạ Văn Thảo, Nguyễn Quỳnh Trâm",
		MsgStaffNothingPending:   "Không có gì đang chờ anh xác nhận. Anh bắt đầu lại bằng %s.",
		MsgStaffCancelled:        "Đã huỷ, chưa gửi hay thay đổi gì.",
		MsgStaffPlanning:         "Em đang tìm nick Zalo của %d người…",
		MsgStaffPlanTitle:        "🔑 **Kích hoạt %d người** — chưa gửi gì",
		MsgStaffPlanByPhone:      "%d. %s — nick \"%s\" (tìm theo SĐT trên Ant CRM)",
		MsgStaffPlanByGroup:      "%d. %s — nick \"%s\" (trong nhóm %s có anh)",
		MsgStaffPlanNewPerson:    "   ↳ thêm vào danh bạ bot với mã %s, cấp nhân viên",
		MsgStaffPlanSkipped:      "**Không kích hoạt:**",
		MsgStaffPlanIsActive:     "• %s — đã nhắn được với bot rồi",
		MsgStaffPlanIsOwner:      "• %s — là chủ",
		MsgStaffPlanIsExternal:   "• %s — người ngoài công ty, không kích hoạt bằng lệnh này",
		MsgStaffPlanNotFound:     "• \"%s\" — không có trong danh bạ bot lẫn Ant CRM",
		MsgStaffPlanManyPeople:   "• \"%s\" — khớp nhiều người: %s. Anh gõ đủ họ tên giúp em.",
		MsgStaffPlanNoAccount:    "• %s — không tìm được nick Zalo: SĐT trên Ant CRM không ra nick nào, và không thấy trong nhóm nào có anh và bot",
		MsgStaffPlanLookupFailed: "• %s — chưa tra được nick Zalo lúc này (Zalo báo lỗi khi tìm). Anh thử lại sau ít phút.",
		MsgStaffPlanManyNicks:    "• %s — nhiều nick có thể là của người này: %s. Anh chọn một: /kichhoat %s = tên nick",
		MsgStaffPlanNamesake:     "• %s — nick \"%s\" là của SĐT %s, không phải người này",
		MsgStaffPlanTaken:        "• %s — nick \"%s\" đang gắn cho %s",
		MsgStaffPlanWillSend:     "Mỗi người sẽ nhận lời mời kết bạn và tin nhắn này (mẫu của người đầu tiên):",
		MsgStaffPlanConfirm:      "Gõ /kichhoat ok để gửi, /kichhoat huy để bỏ. Hết hạn sau %d phút.",
		MsgStaffPlanNobody:       "Không có ai để kích hoạt.",
		MsgStaffPlanCapped:       "Lần này em chỉ lấy %d người đầu để không vượt giới hạn của Zalo. Anh chạy lại lệnh cho những người còn lại.",
		MsgStaffRunStarted:       "Em đang kích hoạt %d người, lần lượt từng người. Xong em báo anh.",
		MsgStaffRunTitle:         "🔑 **Kích hoạt xong**",
		MsgStaffRunOK:            "✅ %s — đã nhắn được · lời mời kết bạn: %s · đã gửi tin chào",
		MsgStaffRunMsgFailed:     "⚠️ %s — đã nhắn được · lời mời kết bạn: %s · tin chào chưa gửi được: %s",
		MsgStaffRunFailed:        "❌ %s — chưa kích hoạt: %s",
		MsgStaffRunCRMCode:       "Anh nhớ gắn mã %[2]s cho %[1]s bên Ant CRM để thông báo việc tới được người này.",
		MsgStaffFriendSent:       "đã gửi",
		MsgStaffFriendAlready:    "không cần (đã là bạn)",
		MsgStaffFriendAccepted:   "đã đồng ý (họ mời trước)",
		MsgStaffFriendFailed:     "lỗi (%s)",
		MsgStaffRevokeTitle:      "🚫 **Thu hồi %d người** — chưa thay đổi gì",
		MsgStaffRevokeItem:       "%d. %s — nick %s",
		MsgStaffRevokeInactive:   "• %s — chưa kích hoạt",
		MsgStaffRevokeSkipped:    "**Không thu hồi:**",
		MsgStaffRevokeNotFound:   "• \"%s\" — không có trong danh bạ bot",
		MsgStaffRevokeNote:       "Sau khi thu hồi, họ nhắn bot sẽ không được trả lời. Bot không báo gì cho họ.",
		MsgStaffRevokeConfirm:    "Gõ /thuhoi ok để thu hồi, /thuhoi huy để bỏ. Hết hạn sau %d phút.",
		MsgStaffRevokeNobody:     "Không có ai để thu hồi.",
		MsgStaffRevokeDoneTitle:  "🚫 **Đã thu hồi**",
		MsgStaffRevokeDone:       "✅ %s — không nhắn với bot được nữa",
		MsgStaffHonorific:        "anh/chị",
		MsgStaffWelcome: "Dạ em chào {ten}, em là trợ lý của công ty. Em được kết nối với {xung_ho} để hỗ trợ công việc hằng ngày.\n\n" +
			"Khi cần, {xung_ho} cứ nhắn em ngay tại đây:\n" +
			"• Nhắc việc: việc được giao, việc sắp tới hạn và quá hạn.\n" +
			"• Chăm khách hàng: tra khách {xung_ho} đang chăm, gợi ý nội dung nhắn khách.\n" +
			"• Tra cứu công việc: xem việc của {xung_ho} và cập nhật tiến độ ngay trong chat.\n" +
			"• Nhắc hẹn: báo trước lịch hẹn với khách.\n" +
			"• Thông tin dự án: chính sách, giá, giỏ hàng, pháp lý.\n\n" +
			"Để bắt đầu, {xung_ho} thử nhắn em \"việc của em hôm nay\" nhé. Nhớ đồng ý lời mời kết bạn giúp em để tin nhắn không bị chìm vào mục tin người lạ ạ.",
		MsgStaffFriendNote: "Em là trợ lý của công ty, được kết nối với {xung_ho} để hỗ trợ công việc hằng ngày ạ.",
	})
	register(LocaleZH, map[string]string{
		MsgCmdDescCheck:    "查看公司里谁可以和机器人聊天",
		MsgCmdDescActivate: "开通与机器人的聊天 — 机器人主动先发消息",
		MsgCmdDescRevoke:   "收回，不再允许与机器人聊天",

		MsgStaffDMOnly:    "此命令会列出人员及其 Zalo 账号，只能在与机器人的私聊中使用。",
		MsgStaffNoChannel: "此网关未启用该命令。",
		MsgStaffCRMDown:   "⚠️ Ant CRM 没有响应，以下缺少电话号码和仅在 CRM 中的员工。",

		MsgStaffCheckTitle:       "👥 **谁可以和机器人聊天** · %s",
		MsgStaffCheckActive:      "✅ **可以聊天：%d**",
		MsgStaffCheckInactive:    "⬜ **尚未开通：%d**",
		MsgStaffCheckCRMOnly:     "🆕 **在 Ant CRM 中、但不在机器人通讯录中：%d**",
		MsgStaffCheckExternal:    "🤝 **已关联的公司外部人员：%d**",
		MsgStaffCheckPhone:       "CRM 有电话",
		MsgStaffCheckNoPhone:     "CRM 无电话",
		MsgStaffCheckNotInCRM:    "不在 CRM 中",
		MsgStaffCheckFooter:      "开通：/kichhoat 姓名A, 姓名B · 全部未开通的人：/kichhoat tatca · 收回：/thuhoi 姓名",
		MsgStaffUsageActivate:    "输入要开通的人，用逗号分隔：/kichhoat anh Tạ Văn Thảo, chị Nguyễn Quỳnh Trâm\n全部未开通的人：/kichhoat tatca\n指定某个 Zalo 账号：/kichhoat Tạ Văn Thảo = Tạ Thảo",
		MsgStaffUsageRevoke:      "输入要收回的人，用逗号分隔：/thuhoi Tạ Văn Thảo, Nguyễn Quỳnh Trâm",
		MsgStaffNothingPending:   "没有等待您确认的事项。请用 %s 重新开始。",
		MsgStaffCancelled:        "已取消，未发送也未更改任何内容。",
		MsgStaffPlanning:         "正在查找 %d 人的 Zalo 账号……",
		MsgStaffPlanTitle:        "🔑 **开通 %d 人** — 尚未发送",
		MsgStaffPlanByPhone:      "%d. %s — 账号 \"%s\"（按 Ant CRM 中的电话找到）",
		MsgStaffPlanByGroup:      "%d. %s — 账号 \"%s\"（在有您的群 %s 中）",
		MsgStaffPlanNewPerson:    "   ↳ 以编号 %s、员工级别加入机器人通讯录",
		MsgStaffPlanSkipped:      "**未开通：**",
		MsgStaffPlanIsActive:     "• %s — 已经可以和机器人聊天",
		MsgStaffPlanIsOwner:      "• %s — 所有者",
		MsgStaffPlanIsExternal:   "• %s — 公司外部人员，不用此命令开通",
		MsgStaffPlanNotFound:     "• \"%s\" — 不在机器人通讯录中，也不在 Ant CRM 中",
		MsgStaffPlanManyPeople:   "• \"%s\" — 匹配多人：%s。请输入全名。",
		MsgStaffPlanNoAccount:    "• %s — 找不到 Zalo 账号：Ant CRM 中的电话查不到，也不在有您和机器人的群里",
		MsgStaffPlanLookupFailed: "• %s — 暂时无法查到其 Zalo 账号（Zalo 返回错误）。请几分钟后再试。",
		MsgStaffPlanManyNicks:    "• %s — 可能是其账号的有多个：%s。请选一个：/kichhoat %s = 账号名",
		MsgStaffPlanNamesake:     "• %s — 账号 \"%s\" 属于 %s 的电话，不是此人",
		MsgStaffPlanTaken:        "• %s — 账号 \"%s\" 已关联给 %s",
		MsgStaffPlanWillSend:     "每人将收到好友请求和这条消息（以第一人为例）：",
		MsgStaffPlanConfirm:      "输入 /kichhoat ok 发送，/kichhoat huy 取消。%d 分钟后失效。",
		MsgStaffPlanNobody:       "没有可开通的人。",
		MsgStaffPlanCapped:       "为不超过 Zalo 的限制，本次只处理前 %d 人。其余的请再次运行命令。",
		MsgStaffRunStarted:       "正在逐个开通 %d 人，完成后告诉您。",
		MsgStaffRunTitle:         "🔑 **开通完成**",
		MsgStaffRunOK:            "✅ %s — 已可聊天 · 好友请求：%s · 已发送欢迎消息",
		MsgStaffRunMsgFailed:     "⚠️ %s — 已可聊天 · 好友请求：%s · 欢迎消息发送失败：%s",
		MsgStaffRunFailed:        "❌ %s — 未开通：%s",
		MsgStaffRunCRMCode:       "请记得在 Ant CRM 中给 %s 填上编号 %s，任务通知才能送达。",
		MsgStaffFriendSent:       "已发送",
		MsgStaffFriendAlready:    "无需（已是好友）",
		MsgStaffFriendAccepted:   "已接受（对方先发了请求）",
		MsgStaffFriendFailed:     "失败（%s）",
		MsgStaffRevokeTitle:      "🚫 **收回 %d 人** — 尚未更改",
		MsgStaffRevokeItem:       "%d. %s — 账号 %s",
		MsgStaffRevokeInactive:   "• %s — 尚未开通",
		MsgStaffRevokeSkipped:    "**未收回：**",
		MsgStaffRevokeNotFound:   "• \"%s\" — 不在机器人通讯录中",
		MsgStaffRevokeNote:       "收回后机器人不再回复他们，也不会通知他们。",
		MsgStaffRevokeConfirm:    "输入 /thuhoi ok 收回，/thuhoi huy 取消。%d 分钟后失效。",
		MsgStaffRevokeNobody:     "没有可收回的人。",
		MsgStaffRevokeDoneTitle:  "🚫 **已收回**",
		MsgStaffRevokeDone:       "✅ %s — 不能再和机器人聊天",
		MsgStaffHonorific:        "",
		MsgStaffWelcome: "{ten}您好，我是公司的助理，负责协助您的日常工作。\n\n" +
			"需要时请直接在这里给我发消息：\n" +
			"• 任务提醒：分配给您的任务，以及即将到期和已逾期的任务。\n" +
			"• 客户关怀：查询您负责的客户，建议给客户的消息内容。\n" +
			"• 工作查询：查看您的任务，并在聊天中更新进度。\n" +
			"• 约见提醒：与客户见面前提醒您。\n" +
			"• 项目信息：政策、价格、房源和法律文件。\n\n" +
			"可以先试着发“我今天的任务”。请接受我的好友请求，以免消息被归入陌生人消息。",
		MsgStaffFriendNote: "我是公司的助理，负责协助您的日常工作。",
	})
}
