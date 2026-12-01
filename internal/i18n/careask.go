package i18n

// Messages of "Hỏi thăm khách" (package careask): the question posted in a
// group, the private reminder to a salesperson who did not answer in time,
// the evening round-up in the group, the private table for managers, and a
// salesperson's request for help.
const (
	MsgAskHead            = "careask.head"             // "🔔 **Customer check-in** · %s"
	MsgAskCustomer        = "careask.customer"         // "@%s, customer **%s** (%s, %s)."
	MsgAskLastToday       = "careask.last.today"       // "updated today"
	MsgAskLastDays        = "careask.last.days"        // "last update %s, %d days ago"
	MsgAskLastYesterday   = "careask.last.yesterday"   // "last update yesterday"
	MsgAskNeverSince      = "careask.never.since"      // "no update since you took them on %s"
	MsgAskNever           = "careask.never"            // "no update yet"
	MsgAskQHot            = "careask.q.hot"            // question for a "Nóng" customer
	MsgAskQWarm           = "careask.q.warm"           // "Ấm", "Tiếp cận" and anything else
	MsgAskQNew            = "careask.q.new"            // "Mới"
	MsgAskQCold           = "careask.q.cold"           // "Lạnh"
	MsgAskQUnreached      = "careask.q.unreached"      // "Chưa" / "Không liên lạc được"
	MsgAskQApptPast       = "careask.q.appt.past"      // an appointment that has passed
	MsgAskQApptNext       = "careask.q.appt.next"      // an appointment to come
	MsgAskHelpOffer       = "careask.help.offer"       // "Anything you need help with, tell me."
	MsgAskDeadline        = "careask.deadline"         // "⏰ Answer here in the group within %d minutes."
	MsgAskLink            = "careask.link"             // "{small}Customer profile: %s{/small}"
	MsgAskRemind          = "careask.remind"           // private reminder after the deadline
	MsgAskRemindAgain     = "careask.remind.again"     // "Here it is again: %s"
	MsgAskRemindTail      = "careask.remind.tail"      // late answers still count
	MsgAskDayTitle        = "careask.day.title"        // evening round-up in the group
	MsgAskDayTop          = "careask.day.top"          // "%s **%s**: %d points"
	MsgAskDayTail         = "careask.day.tail"         // "%d of %d check-ins answered today…"
	MsgAskDayNobody       = "careask.day.nobody"       // nobody scored today
	MsgAskReportTitle     = "careask.report.title"     // private table title
	MsgAskReportLine      = "careask.report.line"      // one person in the private table
	MsgAskReportMissed    = "careask.report.missed"    // "Customers nobody answered about:"
	MsgAskReportMissedRow = "careask.report.missedrow" // one unanswered customer
	MsgAskHelpDM          = "careask.help.dm"          // a salesperson asks for help
)

func init() {
	register(LocaleEN, map[string]string{
		MsgAskHead:            "🔔 **Customer check-in** · %s",
		MsgAskCustomer:        "@%s, customer **%s** (%s, %s).",
		MsgAskLastToday:       "updated today",
		MsgAskLastDays:        "last update %s, %d days ago",
		MsgAskLastYesterday:   "last update yesterday",
		MsgAskNeverSince:      "no update since you took them on %s",
		MsgAskNever:           "no update yet",
		MsgAskQHot:            "They are hot: how close are you to closing, and is anything in the way?",
		MsgAskQWarm:           "How are they doing lately? What are they interested in, and what is your next step?",
		MsgAskQNew:            "Have you contacted them yet? What do they need?",
		MsgAskQCold:           "We have not heard about them for a while: have you been back in touch, and are they still interested?",
		MsgAskQUnreached:      "Still not reachable? Have you tried calling or messaging them on Zalo again lately?",
		MsgAskQApptPast:       "How did the appointment on %s go?",
		MsgAskQApptNext:       "They have an appointment on %s: how is your preparation going?",
		MsgAskHelpOffer:       "If anything is in the way and you need help, tell me.",
		MsgAskDeadline:        "⏰ Please answer here in the group within %d minutes.",
		MsgAskLink:            "{small}Customer profile: %s{/small}",
		MsgAskRemind:          "⏰ %s, at %s I asked about customer **%s** in **%s** and you forgot to answer in the group ({red}%d points{/red}).",
		MsgAskRemindAgain:     "Here it is again: %s",
		MsgAskRemindTail:      "Answer me right here: a late answer still earns +%d points, and I will put it in the CRM for you.",
		MsgAskDayTitle:        "🌙 **Today's customer check-ins**",
		MsgAskDayTop:          "%s **%s**: %d points",
		MsgAskDayTail:         "%d of %d check-ins answered today. Thank you all, we play again tomorrow! 💪",
		MsgAskDayNobody:       "Nobody scored today. Let's do better tomorrow! 💪",
		MsgAskReportTitle:     "📋 **Customer check-ins** · %s · **%s**",
		MsgAskReportLine:      "• **%s**: %d asked · on time %d · late %d · missed %d · **%d** points",
		MsgAskReportMissed:    "Customers nobody answered about:",
		MsgAskReportMissedRow: "• %s: customer %s (%s) %s",
		MsgAskHelpDM:          "🆘 **%s** needs help with customer **%s** (customer check-in, %s):\n%s",
	})
	register(LocaleVI, map[string]string{
		MsgAskHead:            "🔔 **Hỏi thăm khách** · lượt %s",
		MsgAskCustomer:        "@%s ơi, khách **%s** (%s, %s).",
		MsgAskLastToday:       "vừa cập nhật hôm nay",
		MsgAskLastDays:        "cập nhật gần nhất ngày %s, cách đây %d ngày",
		MsgAskLastYesterday:   "cập nhật gần nhất hôm qua",
		MsgAskNeverSince:      "chưa có cập nhật nào từ khi nhận khách ngày %s",
		MsgAskNever:           "chưa có cập nhật nào",
		MsgAskQHot:            "Khách đang nóng, mình chốt tới đâu rồi, còn vướng gì không?",
		MsgAskQWarm:           "Dạo này khách sao rồi, khách đang quan tâm gì và bước tiếp theo mình định làm gì?",
		MsgAskQNew:            "Mình đã liên hệ khách chưa, khách đang cần gì?",
		MsgAskQCold:           "Lâu rồi chưa nghe tin khách này, mình liên hệ lại chưa, khách còn quan tâm không?",
		MsgAskQUnreached:      "Khách vẫn chưa liên lạc được à? Gần đây mình đã thử gọi hay nhắn Zalo lại chưa?",
		MsgAskQApptPast:       "Lịch hẹn ngày %s với khách kết quả thế nào rồi?",
		MsgAskQApptNext:       "Khách có lịch hẹn ngày %s, mình chuẩn bị tới đâu rồi?",
		MsgAskHelpOffer:       "Có vướng gì cần hỗ trợ thì nói em nhé.",
		MsgAskDeadline:        "⏰ Mình trả lời ngay trong nhóm trong %d phút nhé.",
		MsgAskLink:            "{small}Hồ sơ khách: %s{/small}",
		MsgAskRemind:          "⏰ %s ơi, lúc %s em hỏi thăm khách **%s** trong nhóm **%s** mà mình quên trả lời trong nhóm rồi ({red}%d điểm{/red}).",
		MsgAskRemindAgain:     "Em hỏi lại nhé: %s",
		MsgAskRemindTail:      "Mình trả lời em ngay ở đây nhé: trả lời muộn vẫn được +%d điểm, và em ghi vào CRM giúp mình.",
		MsgAskDayTitle:        "🌙 **Tổng kết Hỏi thăm khách hôm nay**",
		MsgAskDayTop:          "%s **%s**: %d điểm",
		MsgAskDayTail:         "Hôm nay cả nhà đã trả lời %d/%d lượt hỏi thăm. Cảm ơn mọi người, mai mình chơi tiếp nhé! 💪",
		MsgAskDayNobody:       "Hôm nay chưa ai có điểm. Mai mình cố gắng hơn nhé! 💪",
		MsgAskReportTitle:     "📋 **Hỏi thăm khách** · %s · nhóm **%s**",
		MsgAskReportLine:      "• **%s**: %d lượt · đúng giờ %d · muộn %d · bỏ lỡ %d · **%d** điểm",
		MsgAskReportMissed:    "Khách chưa ai trả lời:",
		MsgAskReportMissedRow: "• %s: khách %s (%s) %s",
		MsgAskHelpDM:          "🆘 **%s** cần hỗ trợ khách **%s** (game Hỏi thăm khách, nhóm %s):\n%s",
	})
	register(LocaleZH, map[string]string{
		MsgAskHead:            "🔔 **客户回访** · %s",
		MsgAskCustomer:        "@%s，客户 **%s**（%s，%s）。",
		MsgAskLastToday:       "今天刚更新",
		MsgAskLastDays:        "最近一次更新 %s，已过 %d 天",
		MsgAskLastYesterday:   "最近一次更新是昨天",
		MsgAskNeverSince:      "自 %s 接手以来尚无更新",
		MsgAskNever:           "尚无更新",
		MsgAskQHot:            "客户正热，成交进展到哪一步了，还有什么阻碍吗？",
		MsgAskQWarm:           "客户最近怎么样？关注什么，你下一步打算做什么？",
		MsgAskQNew:            "你联系客户了吗？客户需要什么？",
		MsgAskQCold:           "这位客户很久没有消息了，你重新联系过吗，客户还有兴趣吗？",
		MsgAskQUnreached:      "客户还是联系不上吗？最近有再打电话或发 Zalo 消息吗？",
		MsgAskQApptPast:       "%s 与客户的约见结果如何？",
		MsgAskQApptNext:       "客户在 %s 有约见，你准备得怎么样了？",
		MsgAskHelpOffer:       "如有困难需要支持，请告诉我。",
		MsgAskDeadline:        "⏰ 请在 %d 分钟内直接在群里回复。",
		MsgAskLink:            "{small}客户档案：%s{/small}",
		MsgAskRemind:          "⏰ %[1]s，%[2]s 我在 **%[4]s** 群里问了客户 **%[3]s** 的情况，你忘了在群里回复（{red}%[5]d 分{/red}）。",
		MsgAskRemindAgain:     "再问一次：%s",
		MsgAskRemindTail:      "请直接在这里回复我：晚回复仍可得 +%d 分，我会帮你记录到 CRM。",
		MsgAskDayTitle:        "🌙 **今日客户回访总结**",
		MsgAskDayTop:          "%s **%s**：%d 分",
		MsgAskDayTail:         "今天大家回复了 %d/%d 次回访。谢谢大家，明天继续！💪",
		MsgAskDayNobody:       "今天还没有人得分。明天加油！💪",
		MsgAskReportTitle:     "📋 **客户回访** · %s · **%s**",
		MsgAskReportLine:      "• **%s**：%d 次 · 准时 %d · 迟到 %d · 错过 %d · **%d** 分",
		MsgAskReportMissed:    "无人回复的客户：",
		MsgAskReportMissedRow: "• %s：客户 %s（%s）%s",
		MsgAskHelpDM:          "🆘 **%s** 需要客户 **%s** 的支持（客户回访，%s）：\n%s",
	})
}
