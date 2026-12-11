// Package fbsales holds the rules for answering the HS Holding fan page on
// Messenger: when the bot may speak, when it must leave the conversation to a
// person, when it chases a customer who has gone quiet, and when Meta no longer
// lets the page write at all. It is plain logic over one Conversation record so
// every rule the owner set can be tested at a chosen clock.
//
// The owner's rules (04/12/2026):
//   - A person answering from the page pauses the bot for that customer.
//   - If the customer writes again and no person has answered within 5
//     minutes, the bot answers.
//   - Once the customer has been quiet for 2 hours (and no person has written
//     for 2 hours) the bot chases: every hour in the first 24 hours, never
//     between midnight and 6:00; after that three times a day at random times
//     in the morning, afternoon and evening.
//   - The chase stops when the customer leaves a phone number or asks not to
//     be written to.
//
// Meta's rules bound all of it: the page may write freely for 24 hours after
// the customer's last message, for up to 7 days after a conversation that
// started from a click-to-Messenger ad, and beyond that only to customers who
// opted in to marketing messages, at most once per 24 hours.
package fbsales

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"time"
)

// Rules are the owner's settings. Zero values mean the defaults below.
type Rules struct {
	HumanPause     time.Duration // quiet time after a person writes before chasing resumes
	HumanGap       time.Duration // how long a person has to answer before the bot does
	QuietBeforeRun time.Duration // customer silence before the first chase
	FirstDay       time.Duration // the hourly-chase period, counted from the first message
	FirstDayEvery  time.Duration
	NightFrom      int // hour the chase stops for the night
	NightTo        int // hour it may start again
	// Slots are the daily windows after the first day, as [from, to) hours.
	Slots [][2]int
	// StandardWindow and AdWindow are Meta's messaging windows.
	StandardWindow time.Duration
	AdWindow       time.Duration
	MarketingEvery time.Duration
	Zone           *time.Location
}

// DefaultRules are the owner's numbers of 04/12/2026.
func DefaultRules(zone *time.Location) Rules {
	return Rules{
		HumanPause:     2 * time.Hour,
		HumanGap:       5 * time.Minute,
		QuietBeforeRun: 2 * time.Hour,
		FirstDay:       24 * time.Hour,
		FirstDayEvery:  time.Hour,
		NightFrom:      0,
		NightTo:        6,
		Slots:          [][2]int{{8, 11}, {14, 17}, {19, 21}},
		StandardWindow: 24 * time.Hour,
		AdWindow:       7 * 24 * time.Hour,
		MarketingEvery: 24 * time.Hour,
		Zone:           zone,
	}
}

// AdInfo is the ad a customer clicked, as the team knows it (owner, 10/12:
// "báo được là lấy từ video nào"): the ad's name in Ads Manager, its ad set
// and campaign, and a link to watch the post. Two ads can share a name, so
// the ad set tells them apart.
type AdInfo struct {
	Name     string `json:"name,omitempty"`
	AdSet    string `json:"ad_set,omitempty"`
	Campaign string `json:"campaign,omitempty"`
	Link     string `json:"link,omitempty"`
	Video    bool   `json:"video,omitempty"`
}

// AdLabel names the clicked ad in one line for reports: its name and ad
// set, or its ID while the name is not known yet. Empty when the customer
// did not come from an ad.
func (c *Conversation) AdLabel() string {
	switch {
	case c.Ad.Name != "" && c.Ad.AdSet != "":
		return c.Ad.Name + " (nhóm " + c.Ad.AdSet + ")"
	case c.Ad.Name != "":
		return c.Ad.Name
	case c.AdID != "":
		return "mã QC " + c.AdID
	}
	return ""
}

// Conversation is everything the rules need to know about one customer.
type Conversation struct {
	PageID string `json:"page_id"`
	PSID   string `json:"psid"`
	Name   string `json:"name,omitempty"`
	// Persona is the salesperson's name when it was fixed before the PSID was
	// known (a comment answered by private reply); empty means PersonaFor(PSID).
	Persona string `json:"persona,omitempty"`
	// GivenName is the name to call the customer by ("Tuấn"); Gender is
	// "nam", "nữ" or ""; GenderSource says how it was learnt ("tên" from the
	// display name, "khách tự xưng" when the customer said "anh"/"chị").
	GivenName    string `json:"given_name,omitempty"`
	Gender       string `json:"gender,omitempty"`
	GenderSource string `json:"gender_source,omitempty"`
	// Message counts: what the customer sent, and what the page sent — by the
	// bot and by staff.
	CustomerMsgs int `json:"customer_msgs,omitempty"`
	BotMsgs      int `json:"bot_msgs,omitempty"`
	StaffMsgs    int `json:"staff_msgs,omitempty"`
	// Source is how the conversation began: "ad", "comment" or "inbox".
	Source string `json:"source"`
	AdID   string `json:"ad_id,omitempty"`
	// Ad is the clicked ad in words, read from Meta once by AdID.
	Ad     AdInfo `json:"ad,omitzero"`
	PostID string `json:"post_id,omitempty"`
	// CommentID and PrivateReplyAt are set when the page opened the
	// conversation with its one private reply to a comment. Until the person
	// writes back in Messenger, LastCustomerAt stays zero: Meta allows no
	// further message, so nothing is chased and CanWrite says no.
	CommentID      string    `json:"comment_id,omitempty"`
	PrivateReplyAt time.Time `json:"private_reply_at,omitzero"`

	FirstCustomerAt time.Time `json:"first_customer_at"`
	// AdStartAt is the customer's first message after clicking an ad; Meta's
	// longer window runs from it.
	AdStartAt      time.Time `json:"ad_start_at,omitzero"`
	LastCustomerAt time.Time `json:"last_customer_at"`
	LastHumanAt    time.Time `json:"last_human_at,omitzero"`
	LastBotAt      time.Time `json:"last_bot_at,omitzero"`

	// AnswerAt is when the bot answers a customer message that a person may
	// still pick up; zero when nothing is waiting. Pending holds what the
	// customer wrote meanwhile, to hand to the bot then.
	AnswerAt time.Time `json:"answer_at,omitzero"`
	Pending  string    `json:"pending,omitempty"`
	// PendingMedia are the files (photos, voice notes) sent with Pending.
	PendingMedia []string `json:"pending_media,omitempty"`
	// Reported is set once the phone number has gone to the group.
	Reported bool `json:"reported,omitempty"`
	// Transcript keeps the last lines of the conversation for the report.
	Transcript []string `json:"transcript,omitempty"`

	Phone   string    `json:"phone,omitempty"`
	PhoneAt time.Time `json:"phone_at,omitzero"`
	// ReportedAt is when the number went to the group (zero for reports
	// made before 11/12/2026; Reported still says so).
	ReportedAt time.Time `json:"reported_at,omitzero"`
	// PhoneSource is PhoneFromCustomer or PhoneFromZProfile when zProfile
	// brought the number; Carrier is its network as zProfile gave it.
	PhoneSource string `json:"phone_source,omitempty"`
	Carrier     string `json:"carrier,omitempty"`
	// ZPhone is a number zProfile found for a customer the bot is still
	// chasing: reported, but it does not stop the chase the way a number the
	// customer gave does.
	ZPhone string `json:"z_phone,omitempty"`

	// What the zProfile machine saw (zprofile.go). ZThreadID is the Business
	// Suite selected_item_id, ZThreadLink the link that opens the chat,
	// ZProfileLink the customer's Facebook profile.
	ZThreadID    string    `json:"z_thread_id,omitempty"`
	ZThreadLink  string    `json:"z_thread_link,omitempty"`
	ZUID         string    `json:"z_uid,omitempty"`
	ZProfileLink string    `json:"z_profile_link,omitempty"`
	ZFirstSeenAt time.Time `json:"z_first_seen_at,omitzero"`
	ZSeenAt      time.Time `json:"z_seen_at,omitzero"`
	ZLastMsgAt   time.Time `json:"z_last_msg_at,omitzero"`
	ZMessages    []string  `json:"z_messages,omitempty"`
	ZPageLast    string    `json:"z_page_last,omitempty"`
	// ZMaybeSame is the PSID of a bot customer with the same name who wrote
	// at about the same time: possibly the same person, not merged.
	ZMaybeSame string `json:"z_maybe_same,omitempty"`
	// LinkReportedAt is when the group heard about the customer without a
	// number (staff write via Facebook); ReturnedAt when it heard the
	// customer came back after a month.
	LinkReportedAt time.Time `json:"link_reported_at,omitzero"`
	ReturnedAt     time.Time `json:"returned_at,omitzero"`

	// PhoneButtonAt is when Messenger's share-number button was offered
	// (once per customer).
	PhoneButtonAt time.Time `json:"phone_button_at,omitzero"`
	Stopped       bool      `json:"stopped,omitempty"` // the customer asked not to be written to

	// FBLink is the Business Suite or profile link staff pasted for this
	// customer; FBUserID the real Facebook user ID read from it (Meta's API
	// only gives the page-scoped PSID). Set from the dashboard; see
	// ParseFBLink.
	FBLink   string `json:"fb_link,omitempty"`
	FBUserID string `json:"fb_user_id,omitempty"`
	// MetaLink is the conversation link Meta's API gives
	// (https://www.facebook.com/<page>/inbox/<id>/?section=messages).
	MetaLink string `json:"meta_link,omitempty"`

	// Ant CRM entry (GOCLAW_FB_SALES_CRM=on): set once the phone number has
	// been entered, so a later capture or a retried report never enters it
	// again. CRMClaimAt marks an entry in progress.
	CRMCustomerID string    `json:"crm_customer_id,omitempty"`
	CRMLink       string    `json:"crm_link,omitempty"`
	CRMEnteredAt  time.Time `json:"crm_entered_at,omitzero"`
	CRMClaimAt    time.Time `json:"crm_claim_at,omitzero"`

	// Chase bookkeeping.
	Chases      int            `json:"chases,omitempty"`
	LastChaseAt time.Time      `json:"last_chase_at,omitzero"`
	DaySlots    map[string]int `json:"day_slots,omitempty"` // "2006-01-02" → bitmask of slots used
	NextChaseAt time.Time      `json:"next_chase_at,omitzero"`

	// MarketingToken is set when the customer opted in to marketing messages.
	MarketingToken string    `json:"marketing_token,omitempty"`
	LastMarketing  time.Time `json:"last_marketing,omitzero"`
}

// Decision is what to do with a customer's message.
type Decision int

const (
	AnswerNow   Decision = iota // the bot answers straight away
	AnswerLater                 // a person may answer; the bot answers at AnswerAt if not
	Silent                      // nothing to say (the customer asked to stop)
)

// OnCustomer records a message from the customer and says how to answer it.
func (r Rules) OnCustomer(c *Conversation, text string, now time.Time) Decision {
	if c.FirstCustomerAt.IsZero() {
		c.FirstCustomerAt = now
	}
	if c.Source == "ad" && c.AdStartAt.IsZero() {
		c.AdStartAt = now
	}
	c.LastCustomerAt = now
	c.CustomerMsgs++
	if g := SelfGender(text); g != "" {
		c.Gender, c.GenderSource = g, "khách tự xưng"
	}
	c.Note("Khách", text)
	// A new message from the customer restarts the chase from scratch.
	c.NextChaseAt = time.Time{}
	if phone := FindPhone(text); phone != "" && c.Phone == "" {
		c.Phone, c.PhoneAt = phone, now
	}
	if WantsNoMore(text) {
		c.Stopped = true
		c.AnswerAt = time.Time{}
		c.Pending = ""
		return Silent
	}
	if !c.LastHumanAt.IsZero() && now.Sub(c.LastHumanAt) < r.HumanPause {
		c.AnswerAt = now.Add(r.HumanGap)
		if c.Pending != "" {
			c.Pending += "\n"
		}
		c.Pending += text
		return AnswerLater
	}
	c.AnswerAt = time.Time{}
	c.Pending = ""
	return AnswerNow
}

// OnHuman records a message a person sent from the page. Anything the bot was
// waiting to say is dropped: the person has taken the conversation.
func (r Rules) OnHuman(c *Conversation, now time.Time) {
	c.LastHumanAt = now
	c.StaffMsgs++
	c.AnswerAt = time.Time{}
	c.Pending = ""
	c.PendingMedia = nil
	c.NextChaseAt = time.Time{}
}

// OnBot records a message the bot sent.
func (r Rules) OnBot(c *Conversation, now time.Time) {
	c.LastBotAt = now
	c.BotMsgs++
}

// transcriptLines is how many lines a report carries.
const transcriptLines = 12

// Note appends a line to the transcript, keeping only the last few.
func (c *Conversation) Note(who, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "…"
	}
	c.Transcript = append(c.Transcript, who+": "+text)
	if n := len(c.Transcript); n > transcriptLines {
		c.Transcript = c.Transcript[n-transcriptLines:]
	}
}

// AnswerDue reports whether a deferred answer should go out now: the wait is
// over and no person wrote after the customer.
func (r Rules) AnswerDue(c *Conversation, now time.Time) bool {
	if c.AnswerAt.IsZero() || now.Before(c.AnswerAt) {
		return false
	}
	return c.LastHumanAt.Before(c.LastCustomerAt)
}

// CanWrite reports whether Meta lets the page write to the customer now, and
// whether that is only as a marketing message.
func (r Rules) CanWrite(c *Conversation, now time.Time) (ok, marketing bool) {
	if !c.LastCustomerAt.IsZero() && now.Sub(c.LastCustomerAt) < r.StandardWindow {
		return true, false
	}
	if !c.AdStartAt.IsZero() && now.Sub(c.AdStartAt) < r.AdWindow {
		return true, false
	}
	if c.MarketingToken != "" && (c.LastMarketing.IsZero() || now.Sub(c.LastMarketing) >= r.MarketingEvery) {
		return true, true
	}
	return false, false
}

// Chasing reports whether the customer is still someone to chase at all. A
// conversation the page opened with a private reply to a comment is not, until
// the person writes back: LastCustomerAt is zero until then.
func (r Rules) Chasing(c *Conversation) bool {
	return c.Phone == "" && !c.Stopped && !c.LastCustomerAt.IsZero()
}

// OnPrivateReply records the page's private reply to a comment, sent to the
// commenter's PSID. The customer has not written in Messenger yet, so no
// window opens and no chase starts.
func (r Rules) OnPrivateReply(c *Conversation, postID, commentID string, now time.Time) {
	if c.FirstCustomerAt.IsZero() && c.Source != "ad" {
		c.Source = "comment"
		if postID != "" {
			c.PostID = postID
		}
	}
	c.CommentID = commentID
	c.PrivateReplyAt = now
	c.LastBotAt = now
}

// NextChase is the next time to chase, or zero when there is none. It does
// not change the conversation; MarkChased does once a chase is sent.
func (r Rules) NextChase(c *Conversation, now time.Time) time.Time {
	if !r.Chasing(c) {
		return time.Time{}
	}
	// Nobody chases while the customer is mid-conversation or a person has
	// just written.
	start := c.LastCustomerAt.Add(r.QuietBeforeRun)
	if !c.LastHumanAt.IsZero() {
		if h := c.LastHumanAt.Add(r.HumanPause); h.After(start) {
			start = h
		}
	}
	if !c.LastChaseAt.IsZero() {
		if c.LastChaseAt.Add(r.FirstDayEvery).After(start) && c.LastChaseAt.After(c.LastCustomerAt) {
			start = c.LastChaseAt.Add(r.FirstDayEvery)
		}
	}
	if start.Before(now) {
		start = now
	}
	// Search forward hour by hour for the first moment the schedule allows.
	for t := start; t.Before(now.Add(8 * 24 * time.Hour)); {
		local := t.In(r.Zone)
		if local.Before(c.FirstCustomerAt.Add(r.FirstDay)) {
			if r.night(local) {
				t = r.morning(local)
				continue
			}
			if ok, _ := r.CanWrite(c, t); !ok {
				return time.Time{}
			}
			return t
		}
		// After the first day: the next slot not yet used today.
		next, found := r.nextSlot(c, local)
		if !found {
			return time.Time{}
		}
		if ok, _ := r.CanWrite(c, next); !ok {
			if c.MarketingToken == "" {
				return time.Time{}
			}
		}
		return next
	}
	return time.Time{}
}

// MarkChased records that a chase went out.
func (r Rules) MarkChased(c *Conversation, now time.Time, marketing bool) {
	c.Chases++
	c.LastChaseAt = now
	c.LastBotAt = now
	if marketing {
		c.LastMarketing = now
	}
	local := now.In(r.Zone)
	if !local.Before(c.FirstCustomerAt.Add(r.FirstDay)) {
		day := local.Format("2006-01-02")
		if c.DaySlots == nil {
			c.DaySlots = map[string]int{}
		}
		if i := r.slotOf(local); i >= 0 {
			c.DaySlots[day] |= 1 << i
		}
	}
	c.NextChaseAt = time.Time{}
}

func (r Rules) night(t time.Time) bool {
	h := t.Hour()
	if r.NightFrom <= r.NightTo {
		return h >= r.NightFrom && h < r.NightTo
	}
	return h >= r.NightFrom || h < r.NightTo
}

func (r Rules) morning(t time.Time) time.Time {
	m := time.Date(t.Year(), t.Month(), t.Day(), r.NightTo, 0, 0, 0, r.Zone)
	if !m.After(t) {
		m = m.Add(24 * time.Hour)
	}
	return m
}

func (r Rules) slotOf(t time.Time) int {
	for i, s := range r.Slots {
		if t.Hour() >= s[0] && t.Hour() < s[1] {
			return i
		}
	}
	return -1
}

// nextSlot picks a random minute in the next daily window not yet used. The
// choice is stable for a conversation and a day, so asking twice gives the
// same answer and a restart does not move it.
func (r Rules) nextSlot(c *Conversation, from time.Time) (time.Time, bool) {
	for d := 0; d < 9; d++ {
		day := time.Date(from.Year(), from.Month(), from.Day()+d, 0, 0, 0, 0, r.Zone)
		used := c.DaySlots[day.Format("2006-01-02")]
		for i, s := range r.Slots {
			if used&(1<<i) != 0 {
				continue
			}
			rng := rand.New(rand.NewPCG(seed(c.PSID), uint64(day.Unix())+uint64(i)))
			span := (s[1] - s[0]) * 60
			at := day.Add(time.Duration(s[0]*60+rng.IntN(span)) * time.Minute)
			end := day.Add(time.Duration(s[1]*60) * time.Minute)
			switch {
			case at.After(from) || at.Equal(from):
				return at, true
			case from.Before(end):
				return from, true // inside the window already, past the drawn minute
			}
		}
	}
	return time.Time{}, false
}

func seed(s string) uint64 {
	var h uint64 = 1469598103934665603
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

var (
	phoneRe   = regexp.MustCompile(`(?:\+?84|0)(?:[\s.\-]?\d){9}`)
	nonDigits = regexp.MustCompile(`\D`)
)

// FindPhone returns the first Vietnamese mobile number in the text, as
// 0xxxxxxxxx, or "".
func FindPhone(text string) string {
	for _, m := range phoneRe.FindAllString(text, -1) {
		d := nonDigits.ReplaceAllString(m, "")
		switch {
		case strings.HasPrefix(d, "84") && len(d) == 11:
			d = "0" + d[2:]
		case strings.HasPrefix(d, "0") && len(d) == 10:
		default:
			continue
		}
		// Mobile prefixes: 03, 05, 07, 08, 09.
		if strings.ContainsRune("35789", rune(d[1])) {
			return d
		}
	}
	return ""
}

var stopWords = []string{
	"đừng nhắn", "dung nhan", "không nhắn nữa", "khong nhan nua", "ngừng nhắn", "ngung nhan",
	"đừng gửi", "dung gui", "không cần nữa", "khong can nua", "stop", "hủy đăng ký", "huy dang ky",
	"làm phiền", "lam phien", "spam",
	"ko nhắn nữa", "ko nhan nua", "ko nt nữa", "ko nt nua", "không nt nữa", "khong nt nua", "đừng nt", "dung nt",
}

// WantsNoMore reports whether the customer asked not to be written to.
func WantsNoMore(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	for _, w := range stopWords {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// Persona is the salesperson a customer talks to. The owner picked the names
// (04/12/2026); one is chosen per customer and kept for the whole conversation.
type Persona struct {
	Name   string // Pháp, Mai or Thành
	Gender string // "nam" or "nữ" — the bot still calls itself "em"
	Phone  string // the number customers are invited to call (owner, 09/12/2026)
}

var personas = []Persona{{"Pháp", "nam", "0795334444"}, {"Mai", "nữ", "0936668266"}, {"Thành", "nam", "0904808000"}}

// PersonaFor picks the salesperson for a customer, the same every time.
func PersonaFor(psid string) Persona {
	return personas[seed(psid)%uint64(len(personas))]
}

// PersonaOf is the salesperson of a conversation: the one fixed on it, or the
// one its PSID picks.
func PersonaOf(c *Conversation) Persona {
	if c != nil && c.Persona != "" {
		for _, p := range personas {
			if p.Name == c.Persona {
				return p
			}
		}
	}
	if c == nil {
		return personas[0]
	}
	return PersonaFor(c.PSID)
}

// Header is the line put before every message handed to the bot so it knows
// which salesperson it is in this conversation.
func (p Persona) Header() string {
	return "[Em là: " + p.Name + ", nhân viên kinh doanh " + p.Gender + ", số khách gọi lại: " + p.Phone + "]"
}
