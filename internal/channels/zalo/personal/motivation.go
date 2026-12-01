package personal

import (
	"context"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

// This file is the channel's side of the "tạo động lực" feature (see package
// motivation). The channel knows three things nothing else does: when people
// last wrote in a group, what somebody said without addressing the bot, and
// how to turn "@Name" in an outgoing message into a real Zalo tag.

// noteGroupActivity records that a person wrote in a group just now. Every
// message counts, addressed to the bot or not: the question it answers is
// "has this chat gone quiet", not "has anybody talked to me".
func (c *Channel) noteGroupActivity(threadID string) {
	c.groupActivity.Store(threadID, time.Now())
}

// GroupLastActivity reports when a person last wrote in a group, as far as
// this process has seen.
func (c *Channel) GroupLastActivity(chatID string) (time.Time, bool) {
	v, ok := c.groupActivity.Load(chatID)
	if !ok {
		return time.Time{}, false
	}
	at, ok := v.(time.Time)
	return at, ok
}

// comfortEvery is the least time between two unprompted answers in one
// group. Three people grumbling in a row is one moment, not three.
const comfortEvery = 30 * time.Minute

// comfortNote is appended to a message the bot was not addressed in but is
// answering because its sender sounds discouraged. It tells the agent why it
// is being shown this message, and — as important — that it may decline.
const comfortNote = "\n\n[Hệ thống — nhóm này đang bật \"tạo động lực\". Tin trên KHÔNG tag bot; bot được xem vì người gửi có vẻ đang nản hoặc mệt. " +
	"Dùng skill `tao-dong-luc` mục \"Khi có người nản\": đáp MỘT tin ngắn, ấm áp, đúng vào chuyện họ vừa nói. " +
	"Nếu đọc kỹ thấy họ không hề nản (đùa, kể chuyện người khác, nói về khách) thì trả lời đúng một chữ NO_REPLY.]"

// shouldComfort reports whether an unaddressed group message should reach
// the agent anyway: the feature is on for this group, the message reads like
// somebody discouraged, and the bot has not just done this here.
func (c *Channel) shouldComfort(ctx context.Context, threadID, body string) bool {
	if !motivation.SoundsDown(body) || !motivation.On(ctx, c.Name(), threadID) {
		return false
	}
	now := time.Now()
	if v, ok := c.comfortAt.Load(threadID); ok {
		if at, ok := v.(time.Time); ok && now.Sub(at) < comfortEvery {
			return false
		}
	}
	c.comfortAt.Store(threadID, now)
	return true
}

// mentionPlanFor is how long a planned tag waits for the message it belongs
// to. An agent turn with a web search in it can take a couple of minutes.
const mentionPlanFor = 10 * time.Minute

type mentionPlan struct {
	uid, name string
	until     time.Time
}

// PlanMention arranges for the next message sent to a group that contains
// "@<displayName>" to carry a real tag of that account. The name alone is
// not enough to tag by — two members can share one — so whoever chose the
// person passes the account along with it.
func (c *Channel) PlanMention(chatID, uid, displayName string) {
	displayName = strings.TrimSpace(displayName)
	if chatID == "" || uid == "" || displayName == "" {
		return
	}
	c.mentionPlans.Store(chatID, mentionPlan{uid: uid, name: displayName, until: time.Now().Add(mentionPlanFor)})
}

// takeMention returns the tag to attach to text bound for chatID, if one was
// planned and the text names the person. It is used once.
func (c *Channel) takeMention(chatID, text string) []protocol.OutMention {
	v, ok := c.mentionPlans.Load(chatID)
	if !ok {
		return nil
	}
	plan, ok := v.(mentionPlan)
	if !ok || time.Now().After(plan.until) {
		c.mentionPlans.Delete(chatID)
		return nil
	}
	label := "@" + plan.name
	idx := strings.Index(text, label)
	if idx < 0 {
		return nil
	}
	c.mentionPlans.Delete(chatID)
	// Offsets are UTF-16 code units, as Zalo clients count them.
	return []protocol.OutMention{{
		UID: plan.uid,
		Pos: len(utf16.Encode([]rune(text[:idx]))),
		Len: len(utf16.Encode([]rune(label))),
	}}
}
