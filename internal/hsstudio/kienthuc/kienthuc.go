// Package kienthuc keeps the A&K Tower project document that HS Studio, the
// company's video system, reads when it suggests topics and writes scripts.
//
// The document is put together by code from three parts:
//
//   - fixed sections (do-not-say list, official figures, project card, legal
//     papers, site progress, area and infrastructure), changed only when the
//     owner says so;
//   - today's cart, read from the A&K sales cart;
//   - market news the bot finds each morning, each with its source link.
//
// Every morning a draft is built and sent to the owner. Only a version he
// approved is ever served to HS Studio, which pulls it over HTTP. Asked for
// by the owner on 2026-11-27.
package kienthuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// Project is the only project served so far.
	Project = "ak-tower"
	// StateKey is where the document lives in the master tenant's config.
	StateKey = "hsstudio.kienthuc.ak-tower"

	// NewsDays is how long a news item stays in the market section.
	NewsDays = 30
	// JournalDays is how far back the dated journal goes.
	JournalDays = 60
	// MaxNewsPerDay caps what one morning's search may add.
	MaxNewsPerDay = 8
	// MaxBytes keeps the file well under HS Studio's 2 MB limit.
	MaxBytes = 1 << 20
)

// Sections are the fixed parts, in the order they appear in the file.
var Sections = []string{
	"Không được nói",
	"Số liệu chuẩn",
	"Thẻ dự án",
	"Pháp lý",
	"Tiến độ công trường",
	"Hạ tầng và vùng",
}

// SectionDoNotSay and SectionFigures are the two sections handled apart: the
// first is not scanned for banned words (it lists them), the second has its
// changes spelled out line by line for the owner.
const (
	SectionDoNotSay = "Không được nói"
	SectionFigures  = "Số liệu chuẩn"
)

// Topics a news item can be filed under, with the heading each gets.
var Topics = []struct{ Key, Title string }{
	{"lai-suat", "Lãi suất và vay mua nhà"},
	{"thi-truong", "Thị trường căn hộ"},
	{"phap-luat", "Luật và chính sách"},
	{"ha-tang", "Hạ tầng và quy hoạch"},
	{"khac", "Tin khác"},
}

// Errors the tool turns into plain answers.
var (
	ErrNoDraft     = errors.New("kienthuc: there is no draft waiting")
	ErrNothingNew  = errors.New("kienthuc: nothing changed since the approved version")
	ErrNoSection   = errors.New("kienthuc: no such section")
	ErrTooLarge    = errors.New("kienthuc: the document is over the size limit")
	ErrEmptyBase   = errors.New("kienthuc: the fixed sections are empty")
	ErrBadNews     = errors.New("kienthuc: news item refused")
	ErrDuplicate   = errors.New("kienthuc: this link is already in the document")
	ErrDayFull     = errors.New("kienthuc: today's news limit is reached")
	ErrNewsMissing = errors.New("kienthuc: no news item with that link")
)

// KV is the master tenant's config store. A missing key reads as "".
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// Section is one fixed part of the file.
type Section struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// NewsItem is one piece of market news with its source.
type NewsItem struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Source   string `json:"source"`
	URL      string `json:"url"`
	Date     string `json:"date"`  // the article's own date, yyyy-mm-dd
	Added    string `json:"added"` // the day it was added, yyyy-mm-dd
	Approved bool   `json:"approved,omitempty"`
}

// Entry is one day of the journal.
type Entry struct {
	Date  string   `json:"date"` // yyyy-mm-dd
	Lines []string `json:"lines"`
}

// Version is an approved file, the only thing HS Studio ever gets.
type Version struct {
	No     int       `json:"no"`
	MD     string    `json:"md"`
	ETag   string    `json:"etag"`
	By     string    `json:"by"`      // directory code of who approved
	ByName string    `json:"by_name"` // their name, as written in the file
	At     time.Time `json:"at"`
	Cart   *Cart     `json:"cart,omitempty"`
	Base   []Section `json:"base"`
}

// Draft is what the owner is asked to approve.
type Draft struct {
	Date       string     `json:"date"` // yyyy-mm-dd
	Cart       *Cart      `json:"cart,omitempty"`
	Lines      []string   `json:"lines"` // the journal entry, as it will be written
	CartLines  []string   `json:"cart_lines,omitempty"`
	BaseLines  []string   `json:"base_lines,omitempty"`
	News       []NewsItem `json:"news"`    // news not yet approved
	Changed    []string   `json:"changed"` // fixed sections changed
	Added      []string   `json:"added"`   // lines added to the official figures
	Removed    []string   `json:"removed"` // lines removed from them
	Warnings   []string   `json:"warnings"`
	CartFailed bool       `json:"cart_failed,omitempty"`
	Empty      bool       `json:"empty,omitempty"`
	BuiltAt    time.Time  `json:"built_at"`
	SentAt     *time.Time `json:"sent_at,omitempty"`
}

type state struct {
	Base     []Section  `json:"base"`
	News     []NewsItem `json:"news"`
	Journal  []Entry    `json:"journal"`
	Approved *Version   `json:"approved,omitempty"`
	Draft    *Draft     `json:"draft,omitempty"`
	// Ran is the day the morning draft was last handled, sent or not.
	Ran string `json:"ran,omitempty"`
}

// Pull is HS Studio's last request for the file.
type Pull struct {
	At     time.Time
	Status int
	ETag   string
}

// Doc is the document and the morning job that drafts it.
type Doc struct {
	KV KV
	// Units reads the cart's open apartments. Nil leaves the cart section
	// as it was in the last version.
	Units func(ctx context.Context) ([]Unit, time.Time, error)
	// Send messages a person by directory code.
	Send func(ctx context.Context, code, text string) error
	// Owner is who approves (directory code).
	Owner  string
	Zone   *time.Location
	Locale string
	// DraftAt is when the morning draft goes out, in minutes after midnight.
	// DraftUntil is the latest it still goes out after a late start.
	DraftAt, DraftUntil int
	Tick                time.Duration

	now      func() time.Time
	mu       sync.Mutex
	served   atomic.Pointer[Version]
	lastPull atomic.Pointer[Pull]
}

// New returns a document with the owner's schedule: the draft goes out at
// 06:00, and still until 09:00 after a restart.
func New(kv KV, owner string, zone *time.Location) *Doc {
	if zone == nil {
		zone = time.Local
	}
	return &Doc{
		KV: kv, Owner: owner, Zone: zone, Locale: "vi",
		DraftAt: 6 * 60, DraftUntil: 9 * 60, Tick: time.Minute,
		now: time.Now,
	}
}

func (d *Doc) clock() time.Time {
	if d.now == nil {
		return time.Now().In(d.Zone)
	}
	return d.now().In(d.Zone)
}

func (d *Doc) load(ctx context.Context) (*state, error) {
	raw, err := d.KV.Get(ctx, StateKey)
	if err != nil {
		return nil, err
	}
	st := &state{}
	if strings.TrimSpace(raw) == "" {
		return st, nil
	}
	if err := json.Unmarshal([]byte(raw), st); err != nil {
		return nil, fmt.Errorf("kienthuc: stored document is unreadable: %w", err)
	}
	return st, nil
}

func (d *Doc) save(ctx context.Context, st *state) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return d.KV.Set(ctx, StateKey, string(b))
}

// Load reads the approved version into memory so it can be served. Call it
// once at start.
func (d *Doc) Load(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return err
	}
	if st.Approved != nil {
		v := *st.Approved
		d.served.Store(&v)
	}
	return nil
}

// Served is the approved version, or nil before the first approval.
func (d *Doc) Served() *Version { return d.served.Load() }

// Pulled records HS Studio's request; LastPull reads it back.
func (d *Doc) Pulled(status int, etag string) {
	d.lastPull.Store(&Pull{At: d.clock(), Status: status, ETag: etag})
}

func (d *Doc) LastPull() *Pull { return d.lastPull.Load() }

// Seed puts the fixed sections in place when there are none yet. It never
// overwrites: once the owner has approved a version, the sections change only
// through SetSection.
func (d *Doc) Seed(ctx context.Context, base []Section) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return false, err
	}
	if len(st.Base) > 0 {
		return false, nil
	}
	st.Base = normaliseBase(base)
	return true, d.save(ctx, st)
}

func normaliseBase(in []Section) []Section {
	out := make([]Section, 0, len(Sections))
	for _, name := range Sections {
		text := ""
		for _, s := range in {
			if fold(s.Name) == fold(name) {
				text = CleanSection(s.Text)
			}
		}
		out = append(out, Section{Name: name, Text: text})
	}
	return out
}

// SectionName returns the canonical name for what somebody typed.
func SectionName(typed string) (string, bool) {
	f := fold(typed)
	for _, name := range Sections {
		if fold(name) == f {
			return name, true
		}
	}
	for _, name := range Sections {
		if f != "" && strings.Contains(fold(name), f) {
			return name, true
		}
	}
	return "", false
}

// SetSection replaces one fixed section. The change waits for approval like
// everything else.
func (d *Doc) SetSection(ctx context.Context, name, text string) error {
	canon, ok := SectionName(name)
	if !ok {
		return ErrNoSection
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return err
	}
	if len(st.Base) == 0 {
		st.Base = normaliseBase(nil)
	}
	for i := range st.Base {
		if st.Base[i].Name == canon {
			st.Base[i].Text = CleanSection(text)
		}
	}
	return d.save(ctx, st)
}

// Section returns one fixed section as it stands now (approved or not).
func (d *Doc) Section(ctx context.Context, name string) (string, string, error) {
	canon, ok := SectionName(name)
	if !ok {
		return "", "", ErrNoSection
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return "", "", err
	}
	for _, s := range st.Base {
		if s.Name == canon {
			return canon, s.Text, nil
		}
	}
	return canon, "", nil
}

// AddNews files news items. Each is checked; the ones refused come back with
// the reason, the rest are saved.
func (d *Doc) AddNews(ctx context.Context, items []NewsItem) (added []NewsItem, refused map[string]string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return nil, nil, err
	}
	now := d.clock()
	today := now.Format(time.DateOnly)
	refused = map[string]string{}
	count := 0
	for _, n := range st.News {
		if n.Added == today {
			count++
		}
	}
	for _, it := range items {
		it, why := CheckNews(it, now)
		key := it.URL
		if key == "" {
			key = it.Title
		}
		if why != "" {
			refused[key] = why
			continue
		}
		if slices.ContainsFunc(st.News, func(n NewsItem) bool { return sameURL(n.URL, it.URL) }) {
			refused[key] = ErrDuplicate.Error()
			continue
		}
		if count >= MaxNewsPerDay {
			refused[key] = ErrDayFull.Error()
			continue
		}
		it.Added = today
		it.Approved = false
		st.News = append(st.News, it)
		added = append(added, it)
		count++
	}
	if len(added) == 0 {
		return nil, refused, nil
	}
	return added, refused, d.save(ctx, st)
}

// RemoveNews drops the item with this link, approved or not. It leaves the
// file at the next approval.
func (d *Doc) RemoveNews(ctx context.Context, link string) (NewsItem, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return NewsItem{}, err
	}
	for i, n := range st.News {
		if sameURL(n.URL, link) {
			st.News = slices.Delete(st.News, i, i+1)
			return n, d.save(ctx, st)
		}
	}
	return NewsItem{}, ErrNewsMissing
}

// Build makes a fresh draft from what is there now and keeps it. With
// fetchCart the cart is read again; otherwise the draft keeps the cart it
// already had (what the owner saw).
func (d *Doc) Build(ctx context.Context, fetchCart bool) (*Draft, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return nil, err
	}
	dr, err := d.build(ctx, st, fetchCart)
	if err != nil {
		return nil, err
	}
	st.Draft = dr
	return dr, d.save(ctx, st)
}

func (d *Doc) build(ctx context.Context, st *state, fetchCart bool) (*Draft, error) {
	if baseEmpty(st.Base) {
		return nil, ErrEmptyBase
	}
	now := d.clock()
	dr := &Draft{Date: now.Format(time.DateOnly), BuiltAt: now}

	var prevCart *Cart
	if st.Approved != nil {
		prevCart = st.Approved.Cart
	}
	switch {
	case fetchCart && d.Units != nil:
		units, syncedAt, err := d.Units(ctx)
		if err != nil {
			slog.Warn("kienthuc: cannot read the cart", "error", err)
			dr.CartFailed = true
		} else {
			dr.Cart = SummariseCart(units, syncedAt, now)
		}
	case st.Draft != nil && st.Draft.Cart != nil:
		dr.Cart = st.Draft.Cart
	}
	if dr.Cart == nil {
		dr.Cart = prevCart // unread: the section stays as approved
	}
	dr.CartLines = cartLines(prevCart, dr.Cart, st.Approved == nil)
	dr.Lines = append(dr.Lines, dr.CartLines...)

	var prevBase []Section
	if st.Approved != nil {
		prevBase = st.Approved.Base
	}
	for _, s := range st.Base {
		old := sectionText(prevBase, s.Name)
		if old == s.Text {
			continue
		}
		dr.Changed = append(dr.Changed, s.Name)
		if s.Name == SectionFigures {
			add, rem := lineDiff(old, s.Text)
			dr.Added, dr.Removed = add, rem
		}
	}
	if st.Approved != nil {
		dr.BaseLines = baseLines(dr.Changed, dr.Added, dr.Removed)
		dr.Lines = append(dr.Lines, dr.BaseLines...)
	}

	cutoff := now.AddDate(0, 0, -NewsDays).Format(time.DateOnly)
	for _, n := range st.News {
		if !n.Approved && n.Added >= cutoff {
			dr.News = append(dr.News, n)
			dr.Lines = append(dr.Lines, fmt.Sprintf("Tin mới (%s): %s. Nguồn: %s.", topicTitle(n.Topic), strings.TrimRight(n.Title, ". "), n.Source))
		}
	}

	dr.Warnings = scan(st.Base, dr.News)
	if dr.CartFailed {
		dr.Warnings = append(dr.Warnings, "cart")
	}
	dr.Empty = st.Approved != nil && len(dr.Lines) == 0
	return dr, nil
}

// Approve publishes the waiting draft. It is rebuilt from what is there now,
// with the cart the owner was shown, so an edit made after the morning
// message is in.
func (d *Doc) Approve(ctx context.Context, byCode, byName string) (*Version, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return nil, err
	}
	if st.Draft == nil {
		return nil, ErrNoDraft
	}
	dr, err := d.build(ctx, st, false)
	if err != nil {
		return nil, err
	}
	if dr.Empty {
		return nil, ErrNothingNew
	}
	now := d.clock()
	no := 1
	if st.Approved != nil {
		no = st.Approved.No + 1
	}
	journal := mergeEntry(st.Journal, Entry{Date: dr.Date, Lines: dr.Lines})
	journal = pruneJournal(journal, now)
	news := make([]NewsItem, 0, len(st.News))
	cutoff := now.AddDate(0, 0, -NewsDays).Format(time.DateOnly)
	for _, n := range st.News {
		if n.Added < cutoff {
			continue
		}
		n.Approved = true
		news = append(news, n)
	}
	v := &Version{
		No: no, By: byCode, ByName: strings.TrimSpace(byName), At: now,
		Cart: dr.Cart, Base: slices.Clone(st.Base),
	}
	v.MD = Render(v, news, journal, d.Zone)
	if len(v.MD) > MaxBytes {
		return nil, ErrTooLarge
	}
	sum := sha256.Sum256([]byte(v.MD))
	v.ETag = `"` + hex.EncodeToString(sum[:]) + `"`

	st.News = news
	st.Journal = journal
	st.Approved = v
	st.Draft = nil
	if err := d.save(ctx, st); err != nil {
		return nil, err
	}
	served := *v
	d.served.Store(&served)
	slog.Info("kienthuc: version approved", "no", v.No, "by", byCode, "bytes", len(v.MD))
	return v, nil
}

// Status is a summary for the owner.
type Status struct {
	Approved *Version
	Draft    *Draft
	News     int
	Pull     *Pull
}

func (d *Doc) Status(ctx context.Context) (Status, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return Status{}, err
	}
	return Status{Approved: st.Approved, Draft: st.Draft, News: len(st.News), Pull: d.LastPull()}, nil
}

// Preview renders the waiting draft as the file would read once approved.
func (d *Doc) Preview(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.load(ctx)
	if err != nil {
		return "", err
	}
	if st.Draft == nil {
		return "", ErrNoDraft
	}
	dr, err := d.build(ctx, st, false)
	if err != nil {
		return "", err
	}
	no := 1
	if st.Approved != nil {
		no = st.Approved.No + 1
	}
	v := &Version{No: no, Cart: dr.Cart, Base: st.Base}
	return Render(v, st.News, mergeEntry(st.Journal, Entry{Date: dr.Date, Lines: dr.Lines}), d.Zone), nil
}

func baseEmpty(base []Section) bool {
	for _, s := range base {
		if strings.TrimSpace(s.Text) != "" {
			return false
		}
	}
	return true
}

func sectionText(base []Section, name string) string {
	for _, s := range base {
		if s.Name == name {
			return s.Text
		}
	}
	return ""
}

// lineDiff lists the non-empty lines only in b (added) and only in a
// (removed), in order.
func lineDiff(a, b string) (added, removed []string) {
	la, lb := lines(a), lines(b)
	for _, l := range lb {
		if !slices.Contains(la, l) {
			added = append(added, l)
		}
	}
	for _, l := range la {
		if !slices.Contains(lb, l) {
			removed = append(removed, l)
		}
	}
	return added, removed
}

func lines(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func baseLines(changed, added, removed []string) []string {
	var out []string
	for _, name := range changed {
		if name != SectionFigures {
			out = append(out, fmt.Sprintf("Cập nhật phần «%s».", name))
			continue
		}
		for _, l := range added {
			out = append(out, "Số liệu chuẩn mới: "+strings.TrimLeft(l, "-*• "))
		}
		for _, l := range removed {
			out = append(out, "Bỏ khỏi số liệu chuẩn: "+strings.TrimLeft(l, "-*• "))
		}
		if len(added) == 0 && len(removed) == 0 {
			out = append(out, fmt.Sprintf("Cập nhật phần «%s».", name))
		}
	}
	return out
}

func mergeEntry(journal []Entry, e Entry) []Entry {
	if len(e.Lines) == 0 {
		return journal
	}
	out := slices.Clone(journal)
	for i := range out {
		if out[i].Date == e.Date {
			for _, l := range e.Lines {
				if !slices.Contains(out[i].Lines, l) {
					out[i].Lines = append(out[i].Lines, l)
				}
			}
			return out
		}
	}
	return append(out, e)
}

func pruneJournal(journal []Entry, now time.Time) []Entry {
	cutoff := now.AddDate(0, 0, -JournalDays).Format(time.DateOnly)
	out := journal[:0:0]
	for _, e := range journal {
		if e.Date >= cutoff {
			out = append(out, e)
		}
	}
	return out
}

func topicTitle(key string) string {
	for _, t := range Topics {
		if t.Key == key {
			return t.Title
		}
	}
	return Topics[len(Topics)-1].Title
}
