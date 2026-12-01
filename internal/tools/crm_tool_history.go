package tools

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
)

// A customer's history is what answers "đã ghi chú chưa", "sale đã cập nhật
// chưa". Before 27/11/2026 `get` returned only the record — stage, assignee,
// dates — and the model filled the missing notes line with "chưa có": it told
// the owner a salesperson had recorded nothing about a customer whose record
// held a note, and he moved the customer away on that.

const (
	// crmHistoryRead is how many timeline entries `get` reads, enough to
	// reach back past a burst of profile edits to the hand-over.
	crmHistoryRead = 30
	// crmHistoryShown is how many of them reach the model.
	crmHistoryShown = 8
	crmHistoryText  = 200
)

type crmHistoryLine struct {
	At         string `json:"at"`
	What       string `json:"what"`
	By         string `json:"by,omitempty"`
	Text       string `json:"text,omitempty"`
	ByAssignee bool   `json:"by_current_assignee,omitempty"`
	HandOut    bool   `json:"hand_out_note,omitempty"`
}

// profileEdit is a sync of the customer's details ("sửa thông tin — Ảnh đại
// diện…"). It says nothing about care and would crowd out the notes.
func profileEdit(e antcrm.TimelineEntry) bool {
	return e.Type == "su-kien" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(e.Summary)), "sửa thông tin")
}

// assignedEvent is the entry that gave the customer to whoever has them.
func assignedEvent(e antcrm.TimelineEntry) bool {
	return e.Type == "ban-giao" || (e.Type == "su-kien" && strings.Contains(strings.ToLower(e.Summary), "người phụ trách"))
}

func historyAuthor(e antcrm.TimelineEntry) string {
	switch {
	case e.OnBehalfOf != nil && e.OnBehalfOf.Name != "":
		return e.OnBehalfOf.Name
	case e.Actor != nil && e.Actor.Name != "":
		return e.Actor.Name
	case e.ActorType == "system":
		return "hệ thống"
	}
	return ""
}

func shortText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

func historyLine(e antcrm.TimelineEntry, assigneeID string) crmHistoryLine {
	l := crmHistoryLine{
		At:         e.OccurredAt.In(antcrm.Zone).Format("15:04 02/01"),
		By:         historyAuthor(e),
		ByAssignee: e.By(assigneeID),
		HandOut:    leads.IsHandoutNote(e),
	}
	switch e.Type {
	case "ghi-chu":
		l.What, l.Text = "ghi chú", shortText(e.DetailText(), crmHistoryText)
	case "lich-hen":
		l.What = "lịch hẹn"
		l.Text = shortText(strings.TrimSpace(e.Summary+" "+e.DetailText()), crmHistoryText)
	case "ban-giao":
		l.What, l.Text = "bàn giao", shortText(e.Summary, crmHistoryText)
	default:
		l.What, l.Text = "sự kiện", shortText(e.Summary, crmHistoryText)
	}
	return l
}

// crmActivity is what a timeline says about the customer's current carer.
type crmActivity struct {
	lines      []crmHistoryLine
	lastNote   *antcrm.TimelineEntry
	assignedAt *time.Time
	// lastUpdate is the assignee's newest note, appointment or stage change
	// since they were given the customer.
	lastUpdate *antcrm.TimelineEntry
}

func readActivity(tl []antcrm.TimelineEntry, assigneeID string) crmActivity {
	var a crmActivity
	for i := range tl { // newest first
		e := &tl[i]
		if profileEdit(*e) {
			continue
		}
		if len(a.lines) < crmHistoryShown {
			a.lines = append(a.lines, historyLine(*e, assigneeID))
		}
		if a.lastNote == nil && e.Type == "ghi-chu" {
			a.lastNote = e
		}
		if a.assignedAt == nil && assignedEvent(*e) {
			at := e.OccurredAt
			a.assignedAt = &at
		}
		if a.assignedAt == nil && a.lastUpdate == nil && assigneeID != "" && e.By(assigneeID) &&
			!leads.IsHandoutNote(*e) && !assignedEvent(*e) && e.ActorType != "system" {
			a.lastUpdate = e
		}
	}
	return a
}

// customerActivity reads the customer's timeline as the person asking may see
// it. ok is false when it could not be read.
func (t *CRMTool) customerActivity(ctx context.Context, person string, c antcrm.CRMCustomer) (crmActivity, bool) {
	tl, err := t.deps.Client.Timeline(ctx, person, c.ID, crmHistoryRead)
	if err != nil {
		slog.Warn("crm: customer history not read", "customer", c.ID, "error", err)
		return crmActivity{}, false
	}
	a := readActivity(tl, assigneeIDOf(c))
	for i := range a.lines {
		a.lines[i].Text = maskPhonesIn(ctx, a.lines[i].Text)
	}
	return a, true
}

func assigneeIDOf(c antcrm.CRMCustomer) string {
	if c.Assignee == nil {
		return ""
	}
	return c.Assignee.UserID
}

// assigneeView is whether the current carer has recorded anything since they
// were given the customer, or nil when nobody has them.
func assigneeView(ctx context.Context, a crmActivity, c antcrm.CRMCustomer) map[string]any {
	if c.Assignee == nil || c.Assignee.FullName == "" {
		return nil
	}
	u := map[string]any{"assignee": c.Assignee.FullName, "updated": a.lastUpdate != nil}
	if a.assignedAt != nil {
		u["has_had_it_since"] = a.assignedAt.In(antcrm.Zone).Format("15:04 02/01")
	}
	if a.lastUpdate != nil {
		l := historyLine(*a.lastUpdate, assigneeIDOf(c))
		l.Text = maskPhonesIn(ctx, l.Text)
		u["last_update"] = l
	}
	return u
}

const historyUnreadable = "Không đọc được nhật ký của khách lúc này. KHÔNG được nói khách chưa có ghi chú hay sale " +
	"chưa cập nhật — nói là chưa xem được nhật ký, thử lại sau."

// addHistory puts the customer's recent history on a `get` answer, with what
// it says about the current carer worked out in code.
func (t *CRMTool) addHistory(ctx context.Context, person string, c antcrm.CRMCustomer, m map[string]any) {
	a, ok := t.customerActivity(ctx, person, c)
	if !ok {
		m["history"] = "unavailable"
		m["history_say"] = historyUnreadable
		return
	}
	m["history"] = a.lines
	if a.lastNote != nil {
		m["last_note"] = map[string]any{
			"at":   a.lastNote.OccurredAt.In(antcrm.Zone).Format("15:04 02/01"),
			"by":   historyAuthor(*a.lastNote),
			"text": maskPhonesIn(ctx, shortText(a.lastNote.DetailText(), crmHistoryText)),
		}
	} else {
		m["last_note"] = nil
	}
	if u := assigneeView(ctx, a, c); u != nil {
		m["assignee_activity"] = u
	}
	m["history_say"] = "`history` là nhật ký THẬT trên CRM, mới nhất trước. Nói ai ghi gì, lúc nào. " +
		"Chỉ nói \"chưa có ghi chú\" khi `last_note` là null. Chỉ nói người phụ trách chưa cập nhật khi " +
		"`assignee_activity.updated` là false, và nói rõ tính từ lúc nào (`has_had_it_since`). " +
		"Ghi chú lúc giao số (`hand_out_note`) là của người giao, không phải cập nhật của sale."
}

// maskPhonesIn hides the phone numbers inside a note when the answer goes to
// a group, the same way the customer's own number is hidden there.
func maskPhonesIn(ctx context.Context, s string) string { return maskPhonesInGroup(ctx, s) }

// The note guard. On 27/11/2026 a salesperson wrote "Note giúp a khách ở Q8…"
// a minute after being given a customer. The message named nobody, and the
// model filed the note on a customer from three days earlier in the chat. The
// salesperson had done the work on time; the record said they had not.
//
// A note now goes ahead only when the message it answers names the customer —
// number, phone tail or name — or when the person confirms, in their next
// message, the customer they were asked about.

var (
	// chatHeader is the framing the gateway puts round a message: who sent
	// it, what it replies to. Staff names in it are not the customer.
	chatHeader = regexp.MustCompile(`\[(From|Replying to|Chat messages since|Your current message)[^\]]*\]|\[/Replying\]`)
	// senderPrefix is "Thành Phạm [13:40]:" in the batched group context.
	senderPrefix = regexp.MustCompile(`(?m)^\s*[^\n:\[\]]{1,60}\[\d{1,2}:\d{2}\]:`)
	// mention is "@Khởi Tâm" — the bot's own name.
	mention = regexp.MustCompile(`@\S+(\s\p{Lu}\S*)?`)
)

// nameStopWords are words of a customer's name that say nothing on their
// own: forms of address, middle names and the common family names, which
// also turn up in every staff member's name.
var nameStopWords = map[string]bool{
	"anh": true, "chi": true, "em": true, "co": true, "chu": true, "bac": true, "ong": true, "ba": true,
	"khach": true, "kh": true, "mr": true, "ms": true, "mrs": true, "van": true, "thi": true,
	// Words a message about a customer carries anyway: "Giới tính: Nam", "An Phú".
	"nam": true, "nu": true, "an": true,
	"nguyen": true, "tran": true, "le": true, "pham": true, "hoang": true, "huynh": true, "phan": true,
	"vu": true, "vo": true, "dang": true, "bui": true, "do": true, "ho": true, "ngo": true, "duong": true,
	"ly": true, "trinh": true, "ta": true, "dinh": true, "lam": true, "mai": true, "truong": true, "cao": true,
}

// plainWords lower-cases text, keeps its marks, and turns everything that is
// not a letter or digit into single spaces.
func plainWords(s string) string {
	s = strings.ToLower(norm.NFC.String(s))
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r)
	}), " ")
}

func onlyDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// customerNamedIn reports whether a message names this customer: their
// number, their phone or its last digits, their whole name typed with or
// without marks, or one distinctive word of it typed with its marks.
func customerNamedIn(text string, c antcrm.CRMCustomer) bool {
	text = chatHeader.ReplaceAllString(text, " ")
	text = senderPrefix.ReplaceAllString(text, " ")
	text = mention.ReplaceAllString(text, " ")

	phone := onlyDigits(c.PhoneNormalized)
	if phone == "" {
		phone = onlyDigits(c.Phone)
	}
	for _, d := range digitRuns.FindAllString(text, -1) {
		if c.CustomerNo != nil && d == strconv.Itoa(*c.CustomerNo) {
			return true
		}
		if phone == "" || len(d) < 3 {
			continue
		}
		if len(d) >= 9 && len(phone) >= 9 && d[len(d)-9:] == phone[len(phone)-9:] {
			return true
		}
		if len(d) < 9 && strings.HasSuffix(phone, d) {
			return true
		}
	}

	words := " " + plainWords(text) + " "
	folded := " " + foldPersonName(plainWords(text)) + " "
	for _, name := range []string{c.Name(), c.FullName} {
		whole := foldPersonName(plainWords(name))
		if whole == "" {
			continue
		}
		if strings.Contains(folded, " "+whole+" ") {
			return true
		}
		for _, w := range strings.Fields(plainWords(name)) {
			if utf8.RuneCountInString(w) < 2 || nameStopWords[foldPersonName(w)] {
				continue
			}
			if strings.Contains(words, " "+w+" ") {
				return true
			}
		}
	}
	return false
}

// checkNoteCustomer returns nil when the note may be filed against this
// customer, or the question to ask instead.
func (t *CRMTool) checkNoteCustomer(ctx context.Context, person string, args map[string]any, id string) *Result {
	turn := runTurnFromCtx(ctx)
	if turn.id == "" || strings.TrimSpace(turn.text) == "" {
		return nil // no message from a person to check against
	}
	c, err := t.deps.Client.GetCustomer(ctx, person, id)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	if customerNamedIn(turn.text, *c) {
		return nil
	}
	key := gateKey(ctx, CRMToolName, person, "note", c.ID)
	if asBool(args["confirmed"]) {
		if err := crmGate.approve(ctx, key); err != nil {
			return ErrorResult(err.Error())
		}
		return nil
	}
	crmGate.propose(ctx, key, false)
	guess := map[string]any{"name": c.Name(), "link": antcrm.CustomerLink(c.ProfileURL, c.ID)}
	if c.CustomerNo != nil {
		guess["number"] = *c.CustomerNo
	}
	resp := map[string]any{
		"status":  "needs_customer",
		"guessed": guess,
		"message": "NOTHING WAS FILED. Their message does not say which customer this is about, and earlier chat is not " +
			"proof — a note on the wrong record makes the right one look neglected. Ask which customer: offer `guessed` " +
			"and the ones in `recent_customers`, by number and name. Then STOP. When they name one, call note again for it. " +
			"If they only say yes to `guessed`, call note again with confirmed=true.",
	}
	if recent := t.recentlyReceived(ctx, person, c.ID); len(recent) > 0 {
		resp["recent_customers"] = recent
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

// recentlyReceived lists the three customers the person was most recently
// given, newest first, leaving out the one already offered.
func (t *CRMTool) recentlyReceived(ctx context.Context, person, except string) []map[string]any {
	staff, err := t.deps.Client.Staff(ctx)
	if err != nil {
		return nil
	}
	userID := ""
	for _, s := range staff {
		if strings.EqualFold(s.PersonCode, person) {
			userID = s.UserID
			break
		}
	}
	if userID == "" {
		return nil
	}
	page, err := t.deps.Client.ListCustomers(ctx, person, antcrm.CustomerQuery{AssigneeID: userID, Limit: 50})
	if err != nil {
		return nil
	}
	items := slices.DeleteFunc(slices.Clone(page.Items), func(c antcrm.CRMCustomer) bool {
		return c.ID == except || c.CRMEnteredAt == nil
	})
	slices.SortFunc(items, func(a, b antcrm.CRMCustomer) int { return b.CRMEnteredAt.Compare(*a.CRMEnteredAt) })
	out := make([]map[string]any, 0, 3)
	for _, c := range items[:min(3, len(items))] {
		m := map[string]any{"name": c.Name(), "in_crm_since": c.CRMEnteredAt.In(antcrm.Zone).Format("15:04 02/01")}
		if c.CustomerNo != nil {
			m["number"] = *c.CustomerNo
		}
		out = append(out, m)
	}
	return out
}
