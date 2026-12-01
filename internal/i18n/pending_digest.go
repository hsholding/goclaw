package i18n

// Messages of `goclaw pending`, the digest of what waits for the owner's
// decision. Kept in their own file so the digest can be added or dropped
// without touching the large catalogs.
const (
	MsgPendingTitle      = "pending.title"       // "🔔 **Waiting for your decision** · %s"
	MsgPendingQueue      = "pending.queue"       // "📝 **To approve: %d**"
	MsgPendingEvolution  = "pending.evolution"   // "🧬 **Improvement suggestions: %d**"
	MsgPendingSkillIdeas = "pending.skill_ideas" // "🧩 **Skill change suggestions: %d**"
	MsgPendingCronErrors = "pending.cron_errors" // "⏰ **Failing scheduled jobs: %d**"
	MsgPendingErrors     = "pending.errors"      // "⚠️ **Errors in the last 24 hours: %d runs**"
	MsgPendingStuck      = "pending.stuck"       // "⏳ **Runs stuck for over an hour: %d**"
	MsgPendingPairing    = "pending.pairing"     // "🔗 **Pairing requests waiting: %d**"
	MsgPendingDisk       = "pending.disk"        // "💽 **Disk %d%% full** (%s free)"
	MsgPendingMore       = "pending.more"        // "… and %d more"
	MsgPendingFooter     = "pending.footer"      // "Reply to approve, drop, or ask about any item."
	MsgPendingNothing    = "pending.nothing"     // "✅ Nothing is waiting for your decision."
)

func init() {
	register(LocaleEN, map[string]string{
		MsgPendingTitle:      "🔔 **Waiting for your decision** · %s",
		MsgPendingQueue:      "📝 **To approve: %d**",
		MsgPendingEvolution:  "🧬 **Improvement suggestions: %d**",
		MsgPendingSkillIdeas: "🧩 **Skill change suggestions: %d**",
		MsgPendingCronErrors: "⏰ **Failing scheduled jobs: %d**",
		MsgPendingErrors:     "⚠️ **Errors in the last 24 hours: %d runs**",
		MsgPendingStuck:      "⏳ **Runs stuck for over an hour: %d**",
		MsgPendingPairing:    "🔗 **Pairing requests waiting: %d**",
		MsgPendingDisk:       "💽 **Disk %d%% full** (%s free)",
		MsgPendingMore:       "… and %d more",
		MsgPendingFooter:     "Reply to approve, drop, or ask about any item.",
		MsgPendingNothing:    "✅ Nothing is waiting for your decision.",
	})
	register(LocaleVI, map[string]string{
		MsgPendingTitle:      "🔔 **Việc chờ quyết định** · %s",
		MsgPendingQueue:      "📝 **Chờ duyệt: %d**",
		MsgPendingEvolution:  "🧬 **Gợi ý cải tiến bot: %d**",
		MsgPendingSkillIdeas: "🧩 **Gợi ý sửa kỹ năng: %d**",
		MsgPendingCronErrors: "⏰ **Lịch tự động bị lỗi: %d**",
		MsgPendingErrors:     "⚠️ **Lỗi trong 24 giờ qua: %d lượt**",
		MsgPendingStuck:      "⏳ **Việc treo quá 1 giờ: %d**",
		MsgPendingPairing:    "🔗 **Yêu cầu kết nối đang chờ: %d**",
		MsgPendingDisk:       "💽 **Ổ đĩa đã dùng %d%%** (còn trống %s)",
		MsgPendingMore:       "… và %d mục khác",
		MsgPendingFooter:     "Trả lời để duyệt, bỏ, hoặc hỏi chi tiết từng mục.",
		MsgPendingNothing:    "✅ Không có việc nào đang chờ quyết định.",
	})
	register(LocaleZH, map[string]string{
		MsgPendingTitle:      "🔔 **待你决定的事项** · %s",
		MsgPendingQueue:      "📝 **待审核：%d**",
		MsgPendingEvolution:  "🧬 **改进建议：%d**",
		MsgPendingSkillIdeas: "🧩 **技能修改建议：%d**",
		MsgPendingCronErrors: "⏰ **出错的定时任务：%d**",
		MsgPendingErrors:     "⚠️ **过去 24 小时的错误：%d 次运行**",
		MsgPendingStuck:      "⏳ **卡住超过 1 小时的运行：%d**",
		MsgPendingPairing:    "🔗 **待处理的配对请求：%d**",
		MsgPendingDisk:       "💽 **磁盘已用 %d%%**（剩余 %s）",
		MsgPendingMore:       "… 还有 %d 项",
		MsgPendingFooter:     "回复即可批准、放弃或询问任一事项的详情。",
		MsgPendingNothing:    "✅ 目前没有待你决定的事项。",
	})
}

// MsgRunStuck replaces the loop detector's diagnostic when a run is stopped
// for repeating itself: the person gets a plain sentence, the log the detail.
// MsgRunStuckTail follows an answer the run had already written before it
// was stopped, so that answer still reaches the person.
const (
	MsgRunStuck     = "run.stuck"
	MsgRunStuckTail = "run.stuck_tail"
)

func init() {
	register(LocaleEN, map[string]string{
		MsgRunStuck:     "I could not finish this: I kept repeating the same step without getting anywhere. Could you put it another way, or give me a bit more detail?",
		MsgRunStuckTail: "(I stopped here because one step kept repeating. The above is what is done; tell me if you need the rest.)",
	})
	register(LocaleVI, map[string]string{
		MsgRunStuck:     "Dạ em làm tới làm lui một bước mà chưa ra kết quả nên xin dừng ở đây ạ. Anh/chị nói rõ hơn giúp em, hoặc diễn đạt cách khác để em làm lại nhé.",
		MsgRunStuckTail: "(Em dừng ở đây vì có một bước cứ lặp lại. Phần trên là việc em đã làm xong; anh/chị nhắn em nếu cần làm nốt phần còn lại ạ.)",
	})
	register(LocaleZH, map[string]string{
		MsgRunStuck:     "抱歉，我一直在重复同一步骤而没有进展，只好先停下。请换个说法或再补充一些细节，我再试一次。",
		MsgRunStuckTail: "（有一个步骤一直重复，我先停在这里。以上是已完成的部分；需要我继续请告诉我。）",
	})
}
