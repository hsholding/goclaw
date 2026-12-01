package i18n

// Messages of the customer-care score (carescore): the lines added to the
// 20:00 marketing report and the weekly table. Kept in their own file like
// the pending digest.
const (
	MsgCareSectionTitle  = "carescore.section.title"  // "🧮 **Customer-care score** · trial, not used to share out numbers"
	MsgCareSectionLine   = "carescore.section.line"   // "• **%s**: today %s · yesterday %s · 7 days %s"
	MsgCareOverdue       = "carescore.overdue"        // " · {red}%d overdue{/red}"
	MsgCareStuck         = "carescore.stuck"          // " · %d left in \"Mới\" over a day"
	MsgCareOff           = "carescore.off"            // "off"
	MsgCareNone          = "carescore.none"           // "—"
	MsgCareSectionFooter = "carescore.section.footer" // how the score is made
	MsgCareWeeklyTitle   = "carescore.weekly.title"   // "📊 **Weekly customer-care table** · %s – %s"
	MsgCareWeeklyTrial   = "carescore.weekly.trial"   // trial note
	MsgCareWeeklyLine    = "carescore.weekly.line"    // "• **%s**: **%s** points%s · weakest: %s · %d overdue now → %s"
	MsgCareWeeklyTrend   = "carescore.weekly.trend"   // " (week before %s)"
	MsgCareWeeklyEmpty   = "carescore.weekly.empty"   // "No scores in the past week."
	MsgCareTierTop       = "carescore.tier.top"
	MsgCareTierNormal    = "carescore.tier.normal"
	MsgCareTierHalf      = "carescore.tier.half"
	MsgCareTierLeader    = "carescore.tier.leader"
	MsgCareTierGate      = "carescore.tier.gate"
	MsgCareTierNone      = "carescore.tier.none"
	MsgCareMetricSpeed   = "carescore.metric.speed"
	MsgCareMetricRhythm  = "carescore.metric.rhythm"
	MsgCareMetricNotes   = "carescore.metric.notes"
	MsgCareMetricStages  = "carescore.metric.stages"
	MsgCareMetricProgr   = "carescore.metric.progress"
)

func init() {
	register(LocaleEN, map[string]string{
		MsgCareSectionTitle:  "🧮 **Customer-care score** · trial, not used to share out numbers",
		MsgCareSectionLine:   "• **%s**: today %s · yesterday %s · 7 days %s",
		MsgCareOverdue:       " · {red}%d overdue{/red}",
		MsgCareStuck:         " · %d left in \"Mới\" over a day",
		MsgCareOff:           "off",
		MsgCareNone:          "—",
		MsgCareSectionFooter: "{small}Score = 75% discipline (acting on new numbers 30 · on-time care 40 · notes 15 · stages 15) + 25% progress against the team.{/small}",
		MsgCareWeeklyTitle:   "📊 **Weekly customer-care table** · %s – %s",
		MsgCareWeeklyTrial:   "{small}Trial: not applied to sharing out numbers yet. The last column is what the rotation would do once it is.{/small}",
		MsgCareWeeklyLine:    "• **%s**: **%s** points%s · weakest: %s · %d overdue now → %s",
		MsgCareWeeklyTrend:   " (week before %s)",
		MsgCareWeeklyEmpty:   "No scores in the past week.",
		MsgCareTierTop:       "first pick of hot/VIP numbers",
		MsgCareTierNormal:    "normal turn",
		MsgCareTierHalf:      "one turn in two",
		MsgCareTierLeader:    "only numbers a leader names them for",
		MsgCareTierGate:      "no new numbers until the overdue customers are looked after",
		MsgCareTierNone:      "not enough data",
		MsgCareMetricSpeed:   "acting on new numbers",
		MsgCareMetricRhythm:  "on-time care",
		MsgCareMetricNotes:   "notes",
		MsgCareMetricStages:  "stage updates",
		MsgCareMetricProgr:   "progress",
	})
	register(LocaleVI, map[string]string{
		MsgCareSectionTitle:  "🧮 **Điểm chăm khách** · chấm thử, chưa dùng để chia số",
		MsgCareSectionLine:   "• **%s**: hôm nay %s · hôm qua %s · 7 ngày %s",
		MsgCareOverdue:       " · {red}%d khách quá hạn{/red}",
		MsgCareStuck:         " · %d khách để ở \"Mới\" quá 1 ngày",
		MsgCareOff:           "nghỉ",
		MsgCareNone:          "—",
		MsgCareSectionFooter: "{small}Điểm = 75% kỷ luật (tốc độ nhận số 30 · chăm đúng nhịp 40 · ghi chú 15 · trạng thái 15) + 25% tiến triển so với cả đội.{/small}",
		MsgCareWeeklyTitle:   "📊 **Bảng điểm chăm khách tuần** · %s – %s",
		MsgCareWeeklyTrial:   "{small}Chấm thử: chưa áp dụng vào chia số. Cột cuối là cách chia số nếu đã bật.{/small}",
		MsgCareWeeklyLine:    "• **%s**: **%s** điểm%s · yếu nhất: %s · đang quá hạn %d khách → %s",
		MsgCareWeeklyTrend:   " (tuần trước %s)",
		MsgCareWeeklyEmpty:   "Tuần qua chưa có điểm nào.",
		MsgCareTierTop:       "ưu tiên số Nóng/VIP",
		MsgCareTierNormal:    "nhận bình thường",
		MsgCareTierHalf:      "2 vòng nhận 1 lượt",
		MsgCareTierLeader:    "chỉ nhận số leader chỉ định",
		MsgCareTierGate:      "tạm ngừng nhận số tới khi chăm xong khách quá hạn",
		MsgCareTierNone:      "chưa đủ dữ liệu",
		MsgCareMetricSpeed:   "tốc độ nhận số",
		MsgCareMetricRhythm:  "chăm đúng nhịp",
		MsgCareMetricNotes:   "ghi chú",
		MsgCareMetricStages:  "cập nhật trạng thái",
		MsgCareMetricProgr:   "tiến triển",
	})
	register(LocaleZH, map[string]string{
		MsgCareSectionTitle:  "🧮 **客户跟进评分** · 试运行，暂不用于分配号码",
		MsgCareSectionLine:   "• **%s**：今天 %s · 昨天 %s · 7 天 %s",
		MsgCareOverdue:       " · {red}%d 位客户逾期{/red}",
		MsgCareStuck:         " · %d 位客户停在“Mới”超过一天",
		MsgCareOff:           "休息",
		MsgCareNone:          "—",
		MsgCareSectionFooter: "{small}评分 = 75% 纪律（新号码响应 30 · 按时跟进 40 · 备注 15 · 状态 15）+ 25% 相对团队的进展。{/small}",
		MsgCareWeeklyTitle:   "📊 **每周客户跟进评分表** · %s – %s",
		MsgCareWeeklyTrial:   "{small}试运行：尚未用于分配号码。最后一列是启用后的分配方式。{/small}",
		MsgCareWeeklyLine:    "• **%s**：**%s** 分%s · 最弱：%s · 当前逾期 %d 位 → %s",
		MsgCareWeeklyTrend:   "（上周 %s）",
		MsgCareWeeklyEmpty:   "过去一周还没有评分。",
		MsgCareTierTop:       "优先获得热门/VIP 号码",
		MsgCareTierNormal:    "正常轮流",
		MsgCareTierHalf:      "两轮分一次",
		MsgCareTierLeader:    "只接收组长指定的号码",
		MsgCareTierGate:      "跟进完逾期客户前暂停分配新号码",
		MsgCareTierNone:      "数据不足",
		MsgCareMetricSpeed:   "新号码响应",
		MsgCareMetricRhythm:  "按时跟进",
		MsgCareMetricNotes:   "备注",
		MsgCareMetricStages:  "状态更新",
		MsgCareMetricProgr:   "进展",
	})
}
