package leads

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
)

// MaxLeads bounds one order. A leader pasting a whole sheet into the group
// is better told to split it than half-processed.
const MaxLeads = 30

// CRM is what sharing out numbers and following them up needs from Ant CRM.
// *antcrm.Client has all of it.
type CRM interface {
	EnterByPhoneWithProfile(ctx context.Context, acting, phone, fullName, stageID string, p *antcrm.Profile) (*antcrm.WriteResult, error)
	UpdateProfile(ctx context.Context, acting, customerID string, p antcrm.Profile) (*antcrm.WriteResult, error)
	Assign(ctx context.Context, acting, customerID, assigneeID, reason, previousOwner string) (*antcrm.WriteResult, error)
	AddNote(ctx context.Context, acting, customerID, text, appointmentID string) error
	GetCustomer(ctx context.Context, acting, id string) (*antcrm.CRMCustomer, error)
	Timeline(ctx context.Context, acting, customerID string, limit int) ([]antcrm.TimelineEntry, error)
}

// HandoutNotePrefix opens the note the bot files, as the leader, when it
// hands a number over. It records the hand-over; it is nobody's care for the
// customer, so neither the follow-up nor the care score counts it.
const HandoutNotePrefix = "Số marketing nóng: "

// IsHandoutNote reports whether a timeline entry is that note.
func IsHandoutNote(e antcrm.TimelineEntry) bool {
	return e.Type == "ghi-chu" && strings.HasPrefix(e.DetailText(), strings.TrimSpace(HandoutNotePrefix))
}

// Lead is one number a leader gave.
type Lead struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
	// Sale is the salesperson the leader named for it, as typed — a full
	// name or the Zalo name they tagged. Empty means "by turn".
	Sale string `json:"sale,omitempty"`
	// Note is anything else the leader wrote about the customer (gender,
	// area, what they asked about). It is filed on the CRM record.
	Note string `json:"note,omitempty"`
	// Gender and Address are the leader's "Gender:" and "Address:" lines,
	// filed on the customer's profile.
	Gender  string `json:"gender,omitempty"`
	Address string `json:"address,omitempty"`
}

// Order is one "share these out" from a leader.
type Order struct {
	Channel   string
	ChatID    string
	GroupName string
	ByCode    string
	ByName    string
	Leads     []Lead
	// GivenAt is when the leader gave the numbers, when that was well
	// before now. Zero means now.
	GivenAt *time.Time
}

// Outcome is what happened to one number.
type Outcome struct {
	Lead     Lead
	Sale     Person
	Rotated  bool
	Customer *antcrm.CRMCustomer
	// Already is set when the customer was this salesperson's before the
	// order — they get it, but nothing was changed on the CRM.
	Already bool
	// Repeat is set when the same number was handed out by the bot within
	// the last day; it is reported, not handed out again.
	Repeat *Assignment
	// Problem says, in words for the group, why the number was not handed
	// out. Empty when it was.
	Problem string
	// Detail is the technical reason, for the model and the log.
	Detail string
	// Warnings are things the leader should know about a number that was
	// handed out — a Zalo account already on another customer's record.
	Warnings []string
}

// Handed reports whether the number reached a salesperson.
func (o Outcome) Handed() bool { return o.Problem == "" && o.Repeat == nil }

// Distributor shares out numbers.
type Distributor struct {
	Store  *Store
	CRM    CRM
	Roster func(ctx context.Context, g Group) (Roster, error)
	Zone   *time.Location
	// Lookup finds the Zalo profile behind a phone number on the bot's own
	// account. Optional; a failure never stops a hand-over.
	Lookup func(ctx context.Context, phone string) (*channels.ZaloProfile, error)
	// LookupGap spaces lookups out, so a long order does not trip Zalo's
	// rate limit on the bot's account.
	LookupGap  time.Duration
	lastLookup time.Time
	// Source is the CRM source category for numbers handed out this way.
	Source string
	now    func() time.Time
	// mu runs one order at a time: two leaders sharing out at the same
	// moment must not both hand a number to the same "next" person.
	mu sync.Mutex
}

func (d *Distributor) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// Run hands out the numbers in an order and records each hand-over. It
// returns what happened to every number, in order, and the group as it
// stands afterwards.
func (d *Distributor) Run(ctx context.Context, o Order) ([]Outcome, *Group, Roster, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	g, err := d.Store.Group(ctx, o.Channel, o.ChatID)
	if err != nil {
		return nil, nil, Roster{}, err
	}
	if g == nil {
		return nil, nil, Roster{}, ErrNoGroup
	}
	if len(o.Leads) == 0 {
		return nil, g, Roster{}, fmt.Errorf("no numbers in the order")
	}
	if len(o.Leads) > MaxLeads {
		return nil, g, Roster{}, fmt.Errorf("%d numbers in one order — at most %d; split it", len(o.Leads), MaxLeads)
	}
	if o.GroupName == "" {
		o.GroupName = g.Name
	}
	o.Leads = mergeSamePhone(o.Leads)
	roster, err := d.Roster(ctx, *g)
	if err != nil {
		return nil, g, Roster{}, fmt.Errorf("read the staff list: %w", err)
	}
	now := d.clock()
	date := now.In(d.Zone).Format("2006-01-02")

	recent := map[string]Assignment{}
	if list, err := d.Store.Assignments(ctx); err == nil {
		for _, a := range list {
			if now.Sub(a.At) < 24*time.Hour {
				recent[a.CustomerID] = a
			}
		}
	}

	turn := *g // the rotation as it moves through this order
	var outs []Outcome
	var records []Assignment
	for _, lead := range o.Leads {
		out := d.one(ctx, o, &turn, roster, recent, lead, now, date)
		if out.Handed() {
			a := d.record(o, out, now)
			records = append(records, a)
			recent[a.CustomerID] = a
			if out.Rotated {
				turn.Last = out.Sale.UserID
			}
		}
		outs = append(outs, out)
	}

	if len(records) > 0 {
		if err := d.Store.EditAssignments(ctx, func(list []Assignment) ([]Assignment, error) {
			return append(list, records...), nil
		}); err != nil {
			// The CRM already has the hand-overs; only the follow-up is lost.
			slog.Error("leads: could not record hand-overs; no follow-up for them", "count", len(records), "error", err)
		}
	}
	if turn.Last != g.Last {
		last := turn.Last
		if updated, err := d.Store.EditGroup(ctx, o.Channel, o.ChatID, false, func(gg *Group) error {
			gg.Last = last
			return nil
		}); err == nil {
			g = updated
		} else {
			slog.Error("leads: could not save whose turn is next", "error", err)
		}
	}
	return outs, g, roster, nil
}

// one hands out a single number.
func (d *Distributor) one(ctx context.Context, o Order, turn *Group, roster Roster, recent map[string]Assignment, lead Lead, now time.Time, date string) Outcome {
	out := Outcome{Lead: lead}
	phone := NormalizePhone(lead.Phone)
	if phone == "" {
		out.Problem = "không đọc được số điện thoại"
		out.Detail = "phone missing or not a Vietnamese number"
		return out
	}
	out.Lead.Phone = phone

	if strings.TrimSpace(lead.Sale) != "" {
		p, err := Match(lead.Sale, turn, roster)
		if err != nil {
			out.Problem = fmt.Sprintf("chưa rõ \"%s\" là ai, anh/chị cho em tên đầy đủ", strings.TrimSpace(strings.TrimPrefix(lead.Sale, "@")))
			out.Detail = err.Error()
			return out
		}
		out.Sale = p
	} else {
		m, ok := turn.Next(date)
		if !ok {
			out.Problem = "hôm nay không còn ai trong vòng chia"
			out.Detail = "every member of the rotation is off today"
			return out
		}
		out.Rotated = true
		if p, ok := roster.ByUserID(m.UserID); ok {
			out.Sale = p
		} else {
			out.Sale = Person{UserID: m.UserID, Name: m.Name}
		}
	}

	prof := d.profileFor(ctx, lead, phone, now)
	res, err := d.CRM.EnterByPhoneWithProfile(ctx, o.ByCode, phone, strings.TrimSpace(lead.Name), "", prof)
	if err != nil {
		out.Problem, out.Detail = enterProblem(err)
		return out
	}
	if res == nil || res.Customer == nil {
		out.Problem = "CRM không trả về khách"
		out.Detail = "enter-by-phone answered without a customer"
		return out
	}
	c := res.Customer
	out.Customer = c
	out.Warnings = warningWords(res)

	if prev, ok := recent[c.ID]; ok && c.Assignee != nil && c.Assignee.UserID == prev.SaleUserID {
		p := prev
		out.Repeat = &p
		out.Rotated = false
		return out
	}

	switch {
	case c.Assignee != nil && c.Assignee.UserID == "" && (c.Assignee.FullName != "" || c.Assignee.PersonCode != ""):
		// Somebody has the customer but the CRM's answer did not say who in
		// a form this code reads. Handing it over now could take it off a
		// colleague; refuse and say so.
		out.Problem = "không đọc được ai đang phụ trách khách này trên CRM, cần giao tay"
		out.Detail = "assignee present without a user id"
		out.Rotated = false
		return out
	case c.Assignee != nil && c.Assignee.UserID == out.Sale.UserID:
		out.Already = true
	case c.Assignee != nil && c.Assignee.UserID != "" && !strings.EqualFold(c.Assignee.PersonCode, o.ByCode):
		// Somebody already looks after this customer. Taking it off them
		// is the leader's call to make on the CRM, not a side effect of
		// sharing out numbers.
		out.Problem = "khách đang do " + c.Assignee.FullName + " phụ trách trên CRM"
		out.Detail = "already owned by " + c.Assignee.FullName
		out.Rotated = false
		return out
	default:
		reason := "Số marketing nóng"
		if o.GroupName != "" {
			reason += " — nhóm " + o.GroupName
		}
		w, err := d.CRM.Assign(ctx, o.ByCode, c.ID, out.Sale.UserID, reason, "remove")
		if err != nil {
			out.Problem = "đã vào CRM nhưng chưa giao được: " + crmWords(err)
			out.Detail = err.Error()
			return out
		}
		if w != nil && w.Customer != nil {
			out.Customer = w.Customer
		}
	}

	note := fmt.Sprintf(HandoutNotePrefix+"%s giao cho %s", o.ByName, out.Sale.Name)
	if o.GroupName != "" {
		note += " qua nhóm " + o.GroupName
	}
	given := now
	if o.GivenAt != nil {
		given = *o.GivenAt
	}
	note += " lúc " + given.In(d.Zone).Format("15:04 02/01/2006") + "."
	if extra := strings.TrimSpace(lead.Note); extra != "" {
		note += "\nThông tin kèm theo: " + extra
	}
	if err := d.CRM.AddNote(ctx, o.ByCode, out.Customer.ID, note, ""); err != nil {
		slog.Warn("leads: could not file the hand-over note", "customer", out.Customer.ID, "error", err)
	}
	return out
}

func (d *Distributor) record(o Order, out Outcome, now time.Time) Assignment {
	c := out.Customer
	a := Assignment{
		ID:           fmt.Sprintf("%s-%d", c.ID, now.Unix()),
		Channel:      o.Channel,
		ChatID:       o.ChatID,
		GroupName:    o.GroupName,
		CustomerID:   c.ID,
		CustomerName: c.Name(),
		Link:         linkOf(c),
		PhoneTail:    tail(out.Lead.Phone),
		SaleUserID:   out.Sale.UserID,
		SaleName:     out.Sale.Name,
		ByCode:       o.ByCode,
		ByName:       o.ByName,
		At:           now,
		GivenAt:      o.GivenAt,
		Rotated:      out.Rotated,
	}
	if a.CustomerName == "" {
		a.CustomerName = strings.TrimSpace(out.Lead.Name)
	}
	if c.CustomerNo != nil {
		a.CustomerNo = *c.CustomerNo
	}
	if c.CRMStatus != nil {
		a.StageID = c.CRMStatus.ID
	}
	return a
}

// enterProblem words a refusal of enter-by-phone for the group.
func enterProblem(err error) (problem, detail string) {
	detail = err.Error()
	if cands := antcrm.Candidates(err); len(cands) > 0 {
		return "số này trùng với nhiều khách trên CRM, cần chọn tay trên CRM", detail
	}
	switch antcrm.DetailReason(err) {
	case "owned_by_other":
		if owner := ownerName(err); owner != "" {
			return "khách đang do " + owner + " phụ trách trên CRM", detail
		}
		return "khách đang do người khác phụ trách trên CRM", detail
	}
	if antcrm.IsCode(err, "full_name_required") {
		return "số mới nhưng thiếu tên khách", detail
	}
	return "CRM chưa nhận: " + crmWords(err), detail
}

// ownerName reads details.owner.fullName from an owned_by_other refusal.
func ownerName(err error) string {
	var ae *antcrm.APIError
	if !errors.As(err, &ae) || ae.Details == nil {
		return ""
	}
	if o, ok := ae.Details["owner"].(map[string]any); ok {
		if s, ok := o["fullName"].(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// crmWords shortens a CRM error for a chat line.
func crmWords(err error) string {
	var ae *antcrm.APIError
	if errors.As(err, &ae) {
		if ae.Message != "" {
			return ae.Message
		}
		return ae.Code
	}
	return "lỗi kết nối"
}

// NormalizePhone turns what was typed into a 10-digit Vietnamese number
// starting with 0, or "" when it is not one.
func NormalizePhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	d := b.String()
	switch {
	case strings.HasPrefix(d, "84") && len(d) >= 11:
		d = "0" + d[2:]
	case len(d) == 9 && !strings.HasPrefix(d, "0"):
		d = "0" + d
	}
	if !strings.HasPrefix(d, "0") || len(d) < 10 || len(d) > 11 {
		return ""
	}
	return d
}

// tail is the last three digits of a phone number.
func tail(phone string) string {
	if len(phone) < 3 {
		return phone
	}
	return phone[len(phone)-3:]
}

// linkOf is the CRM's own short link to a customer.
func linkOf(c *antcrm.CRMCustomer) string {
	if c == nil {
		return ""
	}
	return antcrm.CustomerLink(c.ProfileURL, c.ID)
}

// mergeSamePhone folds numbers given twice in one order into one — a leader
// often posts the customer as text and again as a Zalo card. The first name
// is kept; a salesperson or a note given on either copy is kept.
func mergeSamePhone(list []Lead) []Lead {
	out := make([]Lead, 0, len(list))
	at := map[string]int{}
	for _, l := range list {
		p := NormalizePhone(l.Phone)
		i, seen := at[p]
		if p == "" || !seen {
			if p != "" {
				at[p] = len(out)
			}
			out = append(out, l)
			continue
		}
		if strings.TrimSpace(out[i].Sale) == "" {
			out[i].Sale = l.Sale
		}
		if strings.TrimSpace(out[i].Name) == "" {
			out[i].Name = l.Name
		}
		if n := strings.TrimSpace(l.Note); n != "" && !strings.Contains(out[i].Note, n) {
			out[i].Note = strings.TrimSpace(strings.TrimSpace(out[i].Note) + "; " + n)
		}
	}
	return out
}

// profileFor gathers what is known about a number for the CRM profile: the
// Zalo account behind it, looked up on the bot's own account, and what the
// leader wrote. The leader's gender wins over Zalo's: it comes from the lead
// form, Zalo's from however the account was set up.
func (d *Distributor) profileFor(ctx context.Context, lead Lead, phone string, now time.Time) *antcrm.Profile {
	p := antcrm.Profile{Source: d.Source, Via: "text"}
	if zp := d.lookup(ctx, phone); zp != nil {
		p.ZaloGlobalID, p.ZaloName, p.AvatarURL = zp.GlobalID, zp.Name, zp.AvatarURL
		p.Gender, p.BirthDate, p.BirthYear = zp.Gender, zp.BirthDate, zp.BirthYear
		p.Via = "zalo_lookup"
	}
	if g := antcrm.GenderFromText(lead.Gender); g != "" {
		p.Gender = g
	}
	p.Province, p.AddressLine = splitAddress(lead.Address)
	clean := p.Clean(now)
	if clean.Empty() {
		return nil
	}
	return &clean
}

func (d *Distributor) lookup(ctx context.Context, phone string) *channels.ZaloProfile {
	if d.Lookup == nil {
		return nil
	}
	if d.LookupGap > 0 && !d.lastLookup.IsZero() {
		if wait := d.LookupGap - time.Since(d.lastLookup); wait > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(wait):
			}
		}
	}
	d.lastLookup = time.Now()
	zp, err := d.Lookup(ctx, phone)
	if err != nil {
		slog.Warn("leads: Zalo lookup failed; handing out without the profile", "error", err)
		return nil
	}
	return zp
}

// splitAddress turns the leader's "Address:" line into a province and the
// rest. "Thành phố Hồ Chí Minh" alone is a province; "12 Lê Lợi, Quận 1,
// TP.HCM" keeps the whole line and takes its last part as the province.
func splitAddress(s string) (province, line string) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "..."))
	if s == "" {
		return "", ""
	}
	parts := strings.Split(s, ",")
	if len(parts) == 1 {
		return s, ""
	}
	return strings.TrimSpace(parts[len(parts)-1]), s
}

// warningWords turns the CRM's warnings into words for the group.
func warningWords(res *antcrm.WriteResult) []string {
	if res == nil {
		return nil
	}
	if res.ProfileError != "" {
		slog.Warn("leads: the CRM refused the profile; handed out without it", "error", res.ProfileError)
	}
	var out []string
	for _, w := range res.Warnings {
		switch w.Reason {
		case "belongs_to_other":
			if w.CustomerNo > 0 {
				out = append(out, fmt.Sprintf("Zalo của số này đang ở hồ sơ khách #%d", w.CustomerNo))
			} else {
				out = append(out, "Zalo của số này đang ở hồ sơ một khách khác")
			}
		case "differs_from_current":
			out = append(out, "Zalo của số này khác Zalo đang lưu trên hồ sơ")
		}
	}
	return out
}
