package tools

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// StaffAccess runs the owner's /check, /kichhoat and /thuhoi chat commands:
// who in the company can chat with the bot, letting somebody in, and taking
// that away again.
//
// Letting somebody in used to need them to write first: the bot only linked a
// Zalo account it had already seen. Staff did not know they were supposed to,
// so here the bot finds their account itself and writes first — a friend
// request and a short message saying what it can do for them. The account is
// found in two ways, strongest first:
//
//  1. the phone number Ant CRM holds for them, looked up on Zalo;
//  2. a group the bot and the owner are both in, where a member's Zalo name
//     fits the person's full name. The ID is the one this bot account sees,
//     so a message to it reaches them.
//
// Nothing changes and nobody is written to until the owner has seen the whole
// list and answered "ok": commands are already the owner's alone (the gateway
// checks the sender before running one), but a wrong match would put a
// message in a stranger's phone, and that cannot be taken back.
type StaffAccess struct {
	dir   *DirectoryAccessTool
	extra StaffAccessDeps

	mu      sync.Mutex
	pending map[string]*staffPlan // owner code + "|" + kind
	groups  map[string]staffGroupSnapshot

	now   func() time.Time
	pause time.Duration // between two people being written to
}

// StaffAccessDeps are what StaffAccess needs beyond the directory tool's own.
type StaffAccessDeps struct {
	ListGroups        func(ctx context.Context, channel string) ([]channels.GroupInfo, error)
	SendFriendRequest func(ctx context.Context, channel, userID, message string) (channels.FriendRequestResult, error)
	SendDirect        func(ctx context.Context, channel, chatID, text string) error
	// RecordSent writes a message the bot sent on its own into that person's
	// direct-chat conversation, so that their reply ("ok em") arrives in a
	// conversation that already holds what it answers. Optional.
	RecordSent func(ctx context.Context, channel, chatID, text string)
	// Templates returns the first message and the friend-request note, with
	// the placeholders {ten} (how the person is addressed, "anh Thảo") and
	// {xung_ho} ("anh"). An empty value falls back to the built-in text.
	Templates func() (welcome, friendNote string)
}

const (
	staffPlanTTL       = 15 * time.Minute
	staffMaxPerRun     = 10 // friend requests and phone searches are rate-limited by Zalo
	staffMaxGroups     = 40
	staffGroupCacheTTL = 10 * time.Minute
	staffDefaultPause  = 4 * time.Second
	staffFriendNoteMax = 150 // Zalo cuts longer friend-request notes

	staffKindActivate = "activate"
	staffKindRevoke   = "revoke"
)

// StaffRequest is one command as the gateway received it.
type StaffRequest struct {
	ChannelType string
	Channel     string
	Caller      *store.VerifiedPerson
	Locale      string
	Loc         *time.Location // for the time shown in /check; nil = local
}

func NewStaffAccess(deps DirectoryAccessDeps, extra StaffAccessDeps) *StaffAccess {
	dir := NewDirectoryAccessTool()
	dir.SetDirectoryAccessDeps(deps)
	return &StaffAccess{
		dir: dir, extra: extra,
		pending: map[string]*staffPlan{},
		groups:  map[string]staffGroupSnapshot{},
		now:     time.Now, pause: staffDefaultPause,
	}
}

// --- what the directory, the accounts and the CRM say right now ---

type staffView struct {
	people  []store.TenantUserData
	links   map[uuid.UUID][]store.ChannelContact // person → accounts linked on this channel
	staff   []DirectoryCRMStaff                  // nil: no CRM, or it did not answer
	crmDown bool
	crmOf   map[uuid.UUID]*DirectoryCRMStaff
	crmOnly []DirectoryCRMStaff // CRM staff with nobody in the directory
}

func (s *StaffAccess) load(ctx context.Context, req StaffRequest) (*staffView, error) {
	d := s.dir.deps
	if d.Contacts == nil || d.ListPeople == nil {
		return nil, fmt.Errorf("directory not available")
	}
	people, err := d.ListPeople(ctx, store.TenantIDFromContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("read the directory: %w", err)
	}
	v := &staffView{people: people, links: map[uuid.UUID][]store.ChannelContact{}, crmOf: map[uuid.UUID]*DirectoryCRMStaff{}}
	for _, p := range people {
		linked, err := d.Contacts.GetContactsByMergedID(ctx, p.ID)
		if err != nil {
			return nil, fmt.Errorf("read linked accounts: %w", err)
		}
		for _, c := range linked {
			if onChannel(c, req.ChannelType, req.Channel) {
				v.links[p.ID] = append(v.links[p.ID], c)
			}
		}
	}
	if d.CRMStaff != nil && req.Caller != nil {
		staff, err := d.CRMStaff(ctx, req.Caller.UserID)
		if err != nil {
			slog.Warn("staff_access.crm_staff_failed", "error", err)
			v.crmDown = true
		}
		v.staff = staff
	}
	used := map[int]bool{}
	for _, p := range people {
		if i := crmIndexForPerson(v.staff, p.UserID, personName(p), used); i >= 0 {
			used[i] = true
			v.crmOf[p.ID] = &v.staff[i]
		}
	}
	for i := range v.staff {
		if !used[i] {
			v.crmOnly = append(v.crmOnly, v.staff[i])
		}
	}
	return v, nil
}

// crmIndexForPerson finds a directory person in the CRM: by the code the CRM
// holds for them, by full name, or by the one CRM name made of the same words
// ("Mai Điệp" is "Điệp Thị Mai" there).
func crmIndexForPerson(staff []DirectoryCRMStaff, code, name string, used map[int]bool) int {
	for i := range staff {
		if !used[i] && staff[i].PersonCode != "" && strings.EqualFold(staff[i].PersonCode, code) {
			return i
		}
	}
	want := foldPersonName(name)
	if want == "" {
		return -1
	}
	partial := -1
	for i := range staff {
		if used[i] {
			continue
		}
		have := foldPersonName(staff[i].Name)
		switch {
		case have == "":
		case have == want:
			return i
		case nameContainsWords(have, want) || nameContainsWords(want, have):
			if partial >= 0 {
				return -1 // two candidates: not this function's call to make
			}
			partial = i
		}
	}
	return partial
}

func personName(p store.TenantUserData) string {
	if p.DisplayName != nil && strings.TrimSpace(*p.DisplayName) != "" {
		return strings.TrimSpace(*p.DisplayName)
	}
	return p.UserID
}

func (v *staffView) kind(p store.TenantUserData) (owner, external bool) {
	vp := store.NewVerifiedPerson(p.UserID, p.DisplayName, p.Metadata)
	return isGrantLevel(vp.Level), vp.ExternalGroup != ""
}

func (v *staffView) personByID(id uuid.UUID) *store.TenantUserData {
	for i := range v.people {
		if v.people[i].ID == id {
			return &v.people[i]
		}
	}
	return nil
}

func sortByName[T any](items []T, name func(T) string) {
	sort.SliceStable(items, func(i, j int) bool { return foldPersonName(name(items[i])) < foldPersonName(name(items[j])) })
}

func nickList(cs []store.ChannelContact) string {
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		n := strings.TrimSpace(strOr(c.DisplayName))
		if n == "" {
			n = c.SenderID
		}
		parts = append(parts, "\""+n+"\"")
	}
	return strings.Join(parts, ", ")
}

// --- /check ---

// Check lists who in the company can chat with the bot, who cannot yet, and
// who the CRM knows but the bot's directory does not.
func (s *StaffAccess) Check(ctx context.Context, req StaffRequest) string {
	v, err := s.load(ctx, req)
	if err != nil {
		return "⚠️ " + err.Error()
	}
	loc := req.Loc
	if loc == nil {
		loc = time.Local
	}
	t := func(key string, args ...any) string { return i18n.T(req.Locale, key, args...) }

	var active, inactive, external []store.TenantUserData
	for _, p := range v.people {
		_, ext := v.kind(p)
		switch {
		case ext:
			if len(v.links[p.ID]) > 0 {
				external = append(external, p)
			}
		case len(v.links[p.ID]) > 0:
			active = append(active, p)
		default:
			inactive = append(inactive, p)
		}
	}
	for _, list := range [][]store.TenantUserData{active, inactive, external} {
		sortByName(list, personName)
	}
	crmOnly := append([]DirectoryCRMStaff(nil), v.crmOnly...)
	sortByName(crmOnly, func(c DirectoryCRMStaff) string { return c.Name })

	var b strings.Builder
	b.WriteString(t(i18n.MsgStaffCheckTitle, s.now().In(loc).Format("15:04 02/01")))
	if v.crmDown {
		b.WriteString("\n" + t(i18n.MsgStaffCRMDown))
	}
	b.WriteString("\n\n" + t(i18n.MsgStaffCheckActive, len(active)))
	for _, p := range active {
		fmt.Fprintf(&b, "\n• %s — %s", personName(p), nickList(v.links[p.ID]))
	}
	b.WriteString("\n\n" + t(i18n.MsgStaffCheckInactive, len(inactive)))
	for _, p := range inactive {
		note := t(i18n.MsgStaffCheckNotInCRM)
		if c := v.crmOf[p.ID]; c != nil {
			note = t(i18n.MsgStaffCheckNoPhone)
			if phoneDigits(c.Phone) != "" {
				note = t(i18n.MsgStaffCheckPhone)
			}
		} else if v.staff == nil {
			note = ""
		}
		if note != "" {
			note = " · " + note
		}
		fmt.Fprintf(&b, "\n• %s%s", personName(p), note)
	}
	if len(crmOnly) > 0 {
		b.WriteString("\n\n" + t(i18n.MsgStaffCheckCRMOnly, len(crmOnly)))
		for _, c := range crmOnly {
			b.WriteString("\n• " + c.Name)
		}
	}
	if len(external) > 0 {
		b.WriteString("\n\n" + t(i18n.MsgStaffCheckExternal, len(external)))
		for _, p := range external {
			fmt.Fprintf(&b, "\n• %s — %s", personName(p), nickList(v.links[p.ID]))
		}
	}
	b.WriteString("\n\n" + t(i18n.MsgStaffCheckFooter))
	return b.String()
}

// --- who the owner typed ---

type staffTarget struct {
	query     string // name or code as typed, without the honorific
	honorific string // "anh" / "chị" when typed in front of the name
	nick      string // "= nick" pin, when typed
}

// StaffAnswer reads the word after a command: "ok" to go ahead with the plan
// waiting for confirmation, "cancel" to drop it, "" for anything else.
func StaffAnswer(args string) string {
	switch foldPersonName(strings.TrimSpace(args)) {
	case "ok", "oke", "okie", "okay", "yes", "y", "co", "xacnhan", "xac nhan", "dongy", "dong y", "gui", "gui di", "lam di":
		return "ok"
	case "huy", "bo", "cancel", "no", "khong", "thoi", "dung":
		return "cancel"
	}
	return ""
}

// StaffTargetCount is how many people a command argument names.
func StaffTargetCount(args string) int { return len(parseStaffTargets(args)) }

// IsStaffAll reports whether the command argument means "everybody".
func IsStaffAll(args string) bool {
	switch foldPersonName(strings.TrimSpace(args)) {
	case "tatca", "tat ca", "all", "het", "tat ca moi nguoi":
		return true
	}
	return false
}

func parseStaffTargets(args string) []staffTarget {
	var out []staffTarget
	seen := map[string]bool{}
	for raw := range strings.FieldsFuncSeq(args, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		var tg staffTarget
		if i := strings.Index(item, "="); i >= 0 {
			tg.nick = strings.TrimSpace(item[i+1:])
			item = strings.TrimSpace(item[:i])
		}
		if words := strings.Fields(item); len(words) > 1 {
			switch foldPersonName(words[0]) {
			case "anh":
				tg.honorific, item = "anh", strings.Join(words[1:], " ")
			case "chi":
				tg.honorific, item = "chị", strings.Join(words[1:], " ")
			}
		}
		tg.query = item
		key := foldPersonName(item)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tg)
	}
	return out
}

// staffWho is one person a typed name resolved to: somebody in the directory,
// or a member of staff only the CRM knows.
type staffWho struct {
	person *store.TenantUserData
	crm    *DirectoryCRMStaff
}

func (w staffWho) name() string {
	if w.person != nil {
		return personName(*w.person)
	}
	return w.crm.Name
}

// resolve finds who a typed name or code is: an exact name first, then a name
// sharing all its words. Several candidates are reported, never guessed.
func (v *staffView) resolve(query string, withCRMOnly bool) (who staffWho, candidates []string, ok bool) {
	q := strings.TrimSpace(query)
	for i := range v.people {
		if strings.EqualFold(v.people[i].UserID, q) {
			return staffWho{person: &v.people[i], crm: v.crmOf[v.people[i].ID]}, nil, true
		}
	}
	want := foldPersonName(q)
	if want == "" {
		return staffWho{}, nil, false
	}
	var exact, partial []staffWho
	consider := func(w staffWho, names ...string) {
		isExact, isPartial := false, false
		for _, n := range names {
			have := foldPersonName(n)
			switch {
			case have == "":
			case have == want:
				isExact = true
			case nameContainsWords(have, want) || nameContainsWords(want, have):
				isPartial = true
			}
		}
		switch {
		case isExact:
			exact = append(exact, w)
		case isPartial:
			partial = append(partial, w)
		}
	}
	for i := range v.people {
		w := staffWho{person: &v.people[i], crm: v.crmOf[v.people[i].ID]}
		names := []string{personName(v.people[i])}
		if w.crm != nil {
			names = append(names, w.crm.Name)
		}
		consider(w, names...)
	}
	if withCRMOnly {
		for i := range v.crmOnly {
			consider(staffWho{crm: &v.crmOnly[i]}, v.crmOnly[i].Name)
		}
	}
	pick := exact
	if len(pick) == 0 {
		pick = partial
	}
	switch len(pick) {
	case 0:
		return staffWho{}, nil, false
	case 1:
		return pick[0], nil, true
	}
	for _, w := range pick {
		candidates = append(candidates, w.name())
	}
	return staffWho{}, candidates, false
}

// --- finding a Zalo account ---

type staffAccount struct {
	uid, nick, group string
	byPhone          bool
}

type staffGroupSnapshot struct {
	at      time.Time
	members []staffGroupMember
}

type staffGroupMember struct {
	uid, name, groupID, group string
}

// groupMembers lists the members of every group this bot account is in,
// cached for a few minutes: one plan may need it for several people.
func (s *StaffAccess) groupMembers(ctx context.Context, channel string) ([]staffGroupMember, error) {
	s.mu.Lock()
	snap, ok := s.groups[channel]
	s.mu.Unlock()
	if ok && s.now().Sub(snap.at) < staffGroupCacheTTL {
		return snap.members, nil
	}
	if s.extra.ListGroups == nil || s.dir.deps.ListGroupMembers == nil {
		return nil, fmt.Errorf("this channel cannot list groups")
	}
	groups, err := s.extra.ListGroups(ctx, channel)
	if err != nil {
		return nil, err
	}
	var out []staffGroupMember
	for i, g := range groups {
		if i >= staffMaxGroups {
			break
		}
		members, err := s.dir.deps.ListGroupMembers(ctx, channel, g.GroupID)
		if err != nil {
			slog.Warn("staff_access.group_members_failed", "group", g.GroupID, "error", err)
			continue
		}
		for _, m := range members {
			if m.MemberID != "" {
				out = append(out, staffGroupMember{uid: m.MemberID, name: m.Name, groupID: g.GroupID, group: g.Name})
			}
		}
	}
	s.mu.Lock()
	s.groups[channel] = staffGroupSnapshot{at: s.now(), members: out}
	s.mu.Unlock()
	return out, nil
}

// staffNickNoise are words people add to a Zalo name that say nothing about
// who they are ("Nguyễn Ngoán HS Holding").
var staffNickNoise = map[string]bool{
	"hs": true, "holding": true, "hsholding": true, "property": true, "realty": true, "real": true,
	"estate": true, "land": true, "bds": true, "sale": true, "sales": true, "mkt": true, "official": true,
}

func nickWords(nick string) []string {
	var out []string
	for _, w := range strings.Fields(foldPersonName(nick)) {
		if staffNickNoise[w] || !strings.ContainsFunc(w, unicode.IsLetter) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// nickFitsPerson reports whether a Zalo name could be this person's: at least
// two words, every one of them in the person's full name, the given name among
// them. "Tạ Thảo" fits "Tạ Văn Thảo"; "Thảo" alone, or "Thanh Vỹ" for
// "Vi Văn Vỹ", does not.
func nickFitsPerson(nick string, names []string) bool {
	words := nickWords(nick)
	if len(words) < 2 {
		return false
	}
	for _, n := range names {
		full := strings.Fields(foldPersonName(n))
		if len(full) == 0 {
			continue
		}
		joined := strings.Join(full, " ")
		if nameContainsWords(joined, strings.Join(words, " ")) && nameContainsWords(strings.Join(words, " "), full[len(full)-1]) {
			return true
		}
	}
	return false
}

func nickMatchesPin(nick, pin string) (exact, partial bool) {
	have, want := foldPersonName(nick), foldPersonName(pin)
	if have == "" || want == "" {
		return false, false
	}
	if have == want {
		return true, false
	}
	return false, nameContainsWords(have, want)
}

type staffProblem struct {
	key  string
	args []any
}

// findAccount finds the Zalo account to write to, or says why there is none.
func (s *StaffAccess) findAccount(ctx context.Context, req StaffRequest, v *staffView, who staffWho, pin string) (*staffAccount, *staffProblem) {
	name := who.name()
	var lookupErr error // a search that failed says nothing about whether the account exists
	if pin == "" && who.crm != nil && phoneDigits(who.crm.Phone) != "" {
		id, zaloName, err := s.dir.accountByPhone(ctx, req.Channel, who.crm.Phone)
		lookupErr = err
		if err == nil && id != "" {
			if zaloName == "" {
				zaloName = name
			}
			acc := &staffAccount{uid: id, nick: zaloName, byPhone: true}
			if p := s.takenBy(ctx, req, v, who, id); p != "" {
				return nil, &staffProblem{i18n.MsgStaffPlanTaken, []any{name, zaloName, p}}
			}
			return acc, nil
		}
	}

	// A group with the owner in it, where a member's name fits the person.
	members, err := s.groupMembers(ctx, req.Channel)
	if err != nil {
		slog.Warn("staff_access.groups_failed", "channel", req.Channel, "error", err)
		lookupErr = err
	}
	owners := map[string]bool{}
	for _, p := range v.people {
		if owner, _ := v.kind(p); owner {
			for _, c := range v.links[p.ID] {
				owners[c.SenderID] = true
			}
		}
	}
	shared := map[string]bool{}
	for _, m := range members {
		if owners[m.uid] {
			shared[m.groupID] = true
		}
	}
	names := []string{name}
	if who.person != nil && who.crm != nil {
		names = append(names, who.crm.Name)
	}
	type cand struct {
		staffAccount
		exact bool
	}
	found := map[string]*cand{}
	var order []string
	for _, m := range members {
		if !shared[m.groupID] || owners[m.uid] {
			continue
		}
		fits, exact := false, false
		if pin != "" {
			exact, fits = nickMatchesPin(m.name, pin)
			fits = fits || exact
		} else {
			fits = nickFitsPerson(m.name, names)
		}
		if !fits {
			continue
		}
		if c, dup := found[m.uid]; dup {
			c.exact = c.exact || exact
			continue
		}
		found[m.uid] = &cand{staffAccount{uid: m.uid, nick: m.name, group: m.group}, exact}
		order = append(order, m.uid)
	}
	if pin != "" {
		var exacts []string
		for _, uid := range order {
			if found[uid].exact {
				exacts = append(exacts, uid)
			}
		}
		if len(exacts) > 0 {
			order = exacts
		}
	}
	// Accounts already linked to somebody else are out.
	var free []string
	takenNote := ""
	for _, uid := range order {
		if p := s.takenBy(ctx, req, v, who, uid); p != "" {
			if takenNote == "" {
				takenNote = p
			}
			continue
		}
		free = append(free, uid)
	}
	switch {
	case len(free) == 0 && takenNote != "":
		return nil, &staffProblem{i18n.MsgStaffPlanTaken, []any{name, found[order[0]].nick, takenNote}}
	case len(free) == 0 && lookupErr != nil:
		return nil, &staffProblem{i18n.MsgStaffPlanLookupFailed, []any{name}}
	case len(free) == 0:
		return nil, &staffProblem{i18n.MsgStaffPlanNoAccount, []any{name}}
	case len(free) > 1:
		var list []string
		for _, uid := range free {
			list = append(list, fmt.Sprintf("\"%s\" (%s)", found[uid].nick, found[uid].group))
		}
		return nil, &staffProblem{i18n.MsgStaffPlanManyNicks, []any{name, strings.Join(list, ", "), name}}
	}
	acc := found[free[0]].staffAccount
	// A namesake's phone number settles a nickname that fits two colleagues.
	for i, other := range crmNamesakes(v.staff, name) {
		if i >= maxNamesakeLookups || phoneDigits(other.Phone) == "" {
			continue
		}
		if id, _, err := s.dir.accountByPhone(ctx, req.Channel, other.Phone); err == nil && id == acc.uid {
			slog.Warn("security.staff_access.account_belongs_to_namesake", "account", acc.uid)
			return nil, &staffProblem{i18n.MsgStaffPlanNamesake, []any{name, acc.nick, other.Name}}
		}
	}
	return &acc, nil
}

// takenBy names the person an account is already linked to, if it is somebody
// other than who.
func (s *StaffAccess) takenBy(ctx context.Context, req StaffRequest, v *staffView, who staffWho, uid string) string {
	found, err := s.dir.deps.Contacts.GetContactsBySenderIDs(ctx, []string{uid})
	if err != nil {
		return ""
	}
	c, ok := found[uid]
	if !ok || !onChannel(c, req.ChannelType, req.Channel) || c.MergedID == nil {
		return ""
	}
	if who.person != nil && *c.MergedID == who.person.ID {
		return ""
	}
	if p := v.personByID(*c.MergedID); p != nil {
		return personName(*p)
	}
	return "?"
}

// --- plans waiting for "ok" ---

type staffPlan struct {
	kind     string
	channel  string
	tenantID uuid.UUID
	created  time.Time
	items    []staffItem
}

type staffItem struct {
	personID  uuid.UUID // zero: the person is added to the directory first
	code      string
	name      string
	honorific string
	crm       *DirectoryCRMStaff
	newPerson bool
	account   staffAccount
	accounts  []store.ChannelContact // revoke: what gets unlinked
}

func staffPendingKey(req StaffRequest, kind string) string {
	return req.Caller.UserID + "|" + kind
}

func (s *StaffAccess) setPending(req StaffRequest, p *staffPlan) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending[staffPendingKey(req, p.kind)] = p
}

// takePending removes and returns a plan that has not expired.
func (s *StaffAccess) takePending(ctx context.Context, req StaffRequest, kind string) *staffPlan {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := staffPendingKey(req, kind)
	p := s.pending[key]
	delete(s.pending, key)
	if p == nil || s.now().Sub(p.created) > staffPlanTTL || p.channel != req.Channel ||
		p.tenantID != store.TenantIDFromContext(ctx) {
		return nil
	}
	return p
}

// Cancel drops a plan waiting for confirmation.
func (s *StaffAccess) Cancel(ctx context.Context, req StaffRequest, kind string) string {
	if s.takePending(ctx, req, kind) == nil {
		return i18n.T(req.Locale, i18n.MsgStaffNothingPending, staffCommandFor(kind))
	}
	return i18n.T(req.Locale, i18n.MsgStaffCancelled)
}

func staffCommandFor(kind string) string {
	if kind == staffKindRevoke {
		return "/thuhoi"
	}
	return "/kichhoat"
}

// StaffKindActivate and StaffKindRevoke name the two plans for the gateway.
const (
	StaffKindActivate = staffKindActivate
	StaffKindRevoke   = staffKindRevoke
)

// --- /kichhoat ---

// PlanActivate works out who would be written to, and from which account, and
// keeps that as the plan "ok" will carry out. Nothing is changed or sent.
func (s *StaffAccess) PlanActivate(ctx context.Context, req StaffRequest, args string) string {
	t := func(key string, a ...any) string { return i18n.T(req.Locale, key, a...) }
	v, err := s.load(ctx, req)
	if err != nil {
		return "⚠️ " + err.Error()
	}

	var targets []staffTarget
	var whos []staffWho
	var skipped []string
	if IsStaffAll(args) {
		for i := range v.people {
			p := &v.people[i]
			if owner, ext := v.kind(*p); owner || ext || len(v.links[p.ID]) > 0 {
				continue
			}
			whos = append(whos, staffWho{person: p, crm: v.crmOf[p.ID]})
			targets = append(targets, staffTarget{})
		}
		for i := range v.crmOnly {
			whos = append(whos, staffWho{crm: &v.crmOnly[i]})
			targets = append(targets, staffTarget{})
		}
	} else {
		for _, tg := range parseStaffTargets(args) {
			who, cands, ok := v.resolve(tg.query, true)
			switch {
			case len(cands) > 0:
				skipped = append(skipped, t(i18n.MsgStaffPlanManyPeople, tg.query, strings.Join(cands, ", ")))
				continue
			case !ok:
				skipped = append(skipped, t(i18n.MsgStaffPlanNotFound, tg.query))
				continue
			}
			if who.person != nil {
				owner, ext := v.kind(*who.person)
				switch {
				case owner:
					skipped = append(skipped, t(i18n.MsgStaffPlanIsOwner, who.name()))
					continue
				case ext:
					skipped = append(skipped, t(i18n.MsgStaffPlanIsExternal, who.name()))
					continue
				case len(v.links[who.person.ID]) > 0:
					skipped = append(skipped, t(i18n.MsgStaffPlanIsActive, who.name()))
					continue
				}
			}
			whos = append(whos, who)
			targets = append(targets, tg)
		}
	}

	capped := false
	if len(whos) > staffMaxPerRun {
		whos, targets, capped = whos[:staffMaxPerRun], targets[:staffMaxPerRun], true
	}

	dirCodes := DirectoryPeople(v.people)
	var reserved []string
	plan := &staffPlan{kind: staffKindActivate, channel: req.Channel, tenantID: store.TenantIDFromContext(ctx), created: s.now()}
	for i, who := range whos {
		acc, problem := s.findAccount(ctx, req, v, who, targets[i].nick)
		if problem != nil {
			skipped = append(skipped, t(problem.key, problem.args...))
			continue
		}
		item := staffItem{name: who.name(), honorific: targets[i].honorific, crm: who.crm, account: *acc}
		if who.person != nil {
			item.personID, item.code = who.person.ID, who.person.UserID
		} else {
			item.newPerson = true
			item.code = strings.ToUpper(strings.TrimSpace(who.crm.PersonCode))
			if _, taken := FindPersonByCode(dirCodes, item.code); item.code == "" || taken ||
				!codePattern.MatchString(item.code) || containsFold(reserved, item.code) {
				item.code = nextFreeCode(dirCodes, reserved)
			}
			reserved = append(reserved, item.code)
		}
		plan.items = append(plan.items, item)
	}

	var b strings.Builder
	if len(plan.items) == 0 {
		b.WriteString(t(i18n.MsgStaffPlanNobody))
	} else {
		b.WriteString(t(i18n.MsgStaffPlanTitle, len(plan.items)))
		for i, it := range plan.items {
			label := strings.TrimSpace(it.honorific + " " + it.name)
			if it.account.byPhone {
				b.WriteString("\n" + t(i18n.MsgStaffPlanByPhone, i+1, label, it.account.nick))
			} else {
				b.WriteString("\n" + t(i18n.MsgStaffPlanByGroup, i+1, label, it.account.nick, it.account.group))
			}
			if it.newPerson {
				b.WriteString("\n" + t(i18n.MsgStaffPlanNewPerson, it.code))
			}
		}
	}
	if len(skipped) > 0 {
		b.WriteString("\n\n" + t(i18n.MsgStaffPlanSkipped) + "\n" + strings.Join(skipped, "\n"))
	}
	if v.crmDown {
		b.WriteString("\n\n" + t(i18n.MsgStaffCRMDown))
	}
	if capped {
		b.WriteString("\n\n" + t(i18n.MsgStaffPlanCapped, staffMaxPerRun))
	}
	if len(plan.items) > 0 {
		first := plan.items[0]
		welcome, _ := s.messagesFor(req.Locale, first.honorific, first.name)
		b.WriteString("\n\n" + t(i18n.MsgStaffPlanWillSend) + "\n―――\n" + welcome + "\n―――\n")
		b.WriteString(t(i18n.MsgStaffPlanConfirm, int(staffPlanTTL/time.Minute)))
		s.setPending(req, plan)
	}
	return b.String()
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// messagesFor renders the first message and the friend-request note for one
// person.
func (s *StaffAccess) messagesFor(locale, honorific, name string) (welcome, note string) {
	if s.extra.Templates != nil {
		welcome, note = s.extra.Templates()
	}
	if strings.TrimSpace(welcome) == "" {
		welcome = i18n.T(locale, i18n.MsgStaffWelcome)
	}
	if strings.TrimSpace(note) == "" {
		note = i18n.T(locale, i18n.MsgStaffFriendNote)
	}
	pronoun := honorific
	if pronoun == "" {
		pronoun = i18n.T(locale, i18n.MsgStaffHonorific)
	}
	call := name
	if words := strings.Fields(name); len(words) >= 3 {
		call = words[len(words)-1] // "Tạ Văn Thảo" is "anh Thảo"
	}
	address := strings.TrimSpace(pronoun + " " + call)
	r := strings.NewReplacer("{ten}", address, "{xung_ho}", pronoun)
	welcome, note = strings.TrimSpace(r.Replace(welcome)), strings.TrimSpace(r.Replace(note))
	if runes := []rune(note); len(runes) > staffFriendNoteMax {
		note = string(runes[:staffFriendNoteMax])
	}
	return welcome, note
}

// PendingCount reports how many people a waiting plan covers, 0 for none.
func (s *StaffAccess) PendingCount(req StaffRequest, kind string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pending[staffPendingKey(req, kind)]; p != nil && s.now().Sub(p.created) <= staffPlanTTL {
		return len(p.items)
	}
	return 0
}

// ConfirmActivate carries out the waiting plan: for each person, add them to
// the directory if needed, link the account, send the friend request and the
// first message. It writes to people one at a time with a pause between, so
// it can take a minute; the gateway runs it off the inbound path.
func (s *StaffAccess) ConfirmActivate(ctx context.Context, req StaffRequest) string {
	t := func(key string, a ...any) string { return i18n.T(req.Locale, key, a...) }
	plan := s.takePending(ctx, req, staffKindActivate)
	if plan == nil {
		return t(i18n.MsgStaffNothingPending, "/kichhoat")
	}
	lines := []string{t(i18n.MsgStaffRunTitle)}
	var reminders []string
	for i, it := range plan.items {
		if i > 0 && s.pause > 0 {
			select {
			case <-ctx.Done():
				return strings.Join(append(lines, "⚠️ "+ctx.Err().Error()), "\n")
			case <-time.After(s.pause):
			}
		}
		label := strings.TrimSpace(it.honorific + " " + it.name)
		code, err := s.linkForActivation(ctx, req, plan, it)
		if err != nil {
			lines = append(lines, t(i18n.MsgStaffRunFailed, label, err.Error()))
			continue
		}
		welcome, note := s.messagesFor(req.Locale, it.honorific, it.name)
		friend := t(i18n.MsgStaffFriendFailed, "-")
		if s.extra.SendFriendRequest != nil {
			res, ferr := s.extra.SendFriendRequest(ctx, req.Channel, it.account.uid, note)
			switch {
			case ferr != nil:
				friend = t(i18n.MsgStaffFriendFailed, ferr.Error())
			case res == channels.FriendRequestAlreadyFriends:
				friend = t(i18n.MsgStaffFriendAlready)
			case res == channels.FriendRequestAccepted:
				friend = t(i18n.MsgStaffFriendAccepted)
			default:
				friend = t(i18n.MsgStaffFriendSent)
			}
		}
		var serr error = fmt.Errorf("no sender")
		if s.extra.SendDirect != nil {
			serr = s.extra.SendDirect(ctx, req.Channel, it.account.uid, welcome)
		}
		if serr == nil && s.extra.RecordSent != nil {
			s.extra.RecordSent(ctx, req.Channel, it.account.uid, welcome)
		}
		slog.Info("security.staff_access.activated", "by", req.Caller.UserID, "person", code,
			"account", it.account.uid, "by_phone", it.account.byPhone, "new_person", it.newPerson,
			"friend", friend, "welcome_error", errString(serr))
		if serr != nil {
			lines = append(lines, t(i18n.MsgStaffRunMsgFailed, label, friend, serr.Error()))
		} else {
			lines = append(lines, t(i18n.MsgStaffRunOK, label, friend))
		}
		if it.crm != nil && strings.TrimSpace(it.crm.PersonCode) == "" {
			reminders = append(reminders, t(i18n.MsgStaffRunCRMCode, it.name, code))
		}
	}
	if len(reminders) > 0 {
		lines = append(lines, "", strings.Join(reminders, "\n"))
	}
	return strings.Join(lines, "\n")
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// linkForActivation adds the person if needed and links the account to them.
// It re-checks what the preview saw, since minutes may have passed.
func (s *StaffAccess) linkForActivation(ctx context.Context, req StaffRequest, plan *staffPlan, it staffItem) (string, error) {
	d := s.dir.deps
	personID, code := it.personID, it.code
	if it.newPerson {
		if d.Tenants == nil {
			return "", fmt.Errorf("cannot add people to the directory here")
		}
		people, err := d.ListPeople(ctx, plan.tenantID)
		if err != nil {
			return "", err
		}
		dir := DirectoryPeople(people)
		for _, p := range dir {
			if foldPersonName(p.Name) == foldPersonName(it.name) {
				return "", fmt.Errorf("%s is already in the directory as %s", it.name, p.Code)
			}
		}
		if _, taken := FindPersonByCode(dir, code); taken {
			code = nextFreeCode(dir, nil)
		}
		created, err := d.Tenants.CreateTenantUserReturning(ctx, plan.tenantID, code, it.name, store.TenantRoleViewer)
		if err != nil {
			return "", fmt.Errorf("add to the directory: %w", err)
		}
		personID = created.ID
		if profiles, ok := d.Tenants.(store.TenantUserProfileStore); ok {
			meta, mErr := store.MergePersonAttributes(created.Metadata, map[string]string{store.PersonMetaLevel: "nhan-vien"})
			if mErr == nil {
				_, mErr = profiles.SetTenantUserProfile(ctx, plan.tenantID, created.ID, nil, meta)
			}
			if mErr != nil {
				slog.Warn("staff_access.set_level_failed", "person", code, "error", mErr)
			}
		}
		slog.Info("security.staff_access.person_added", "by", req.Caller.UserID, "code", code, "level", "nhan-vien")
	}

	uid := it.account.uid
	found, err := d.Contacts.GetContactsBySenderIDs(ctx, []string{uid})
	if err != nil {
		return code, fmt.Errorf("look up the account: %w", err)
	}
	c, ok := found[uid]
	if !ok || !onChannel(c, req.ChannelType, req.Channel) {
		peerKind := "group"
		if it.account.byPhone {
			peerKind = "direct"
		}
		if err := d.Contacts.UpsertContact(ctx, req.ChannelType, req.Channel, uid, "", it.account.nick, "", peerKind, "user", "", ""); err != nil {
			return code, fmt.Errorf("record the account: %w", err)
		}
		if found, err = d.Contacts.GetContactsBySenderIDs(ctx, []string{uid}); err != nil {
			return code, fmt.Errorf("look up the account: %w", err)
		}
		if c, ok = found[uid]; !ok || !onChannel(c, req.ChannelType, req.Channel) {
			return code, fmt.Errorf("the account could not be recorded")
		}
	}
	if c.MergedID != nil && *c.MergedID != personID {
		return code, fmt.Errorf("the nick \"%s\" was linked to somebody else in the meantime", it.account.nick)
	}
	if c.MergedID == nil {
		if err := d.Contacts.MergeContacts(ctx, []uuid.UUID{c.ID}, personID); err != nil {
			return code, fmt.Errorf("link the account: %w", err)
		}
		if d.MigrateUserData != nil && uid != code {
			if err := d.MigrateUserData(ctx, []string{uid}, code); err != nil {
				slog.Warn("staff_access.migrate_user_data", "error", err, "account", uid, "person", code)
			}
		}
	}
	return code, nil
}

// --- /thuhoi ---

// PlanRevoke lists whose accounts would be unlinked. Nothing changes yet.
func (s *StaffAccess) PlanRevoke(ctx context.Context, req StaffRequest, args string) string {
	t := func(key string, a ...any) string { return i18n.T(req.Locale, key, a...) }
	v, err := s.load(ctx, req)
	if err != nil {
		return "⚠️ " + err.Error()
	}
	plan := &staffPlan{kind: staffKindRevoke, channel: req.Channel, tenantID: store.TenantIDFromContext(ctx), created: s.now()}
	var skipped []string
	for _, tg := range parseStaffTargets(args) {
		who, cands, ok := v.resolve(tg.query, false)
		switch {
		case len(cands) > 0:
			skipped = append(skipped, t(i18n.MsgStaffPlanManyPeople, tg.query, strings.Join(cands, ", ")))
			continue
		case !ok:
			skipped = append(skipped, t(i18n.MsgStaffRevokeNotFound, tg.query))
			continue
		}
		if owner, _ := v.kind(*who.person); owner {
			skipped = append(skipped, t(i18n.MsgStaffPlanIsOwner, who.name()))
			continue
		}
		linked := v.links[who.person.ID]
		if len(linked) == 0 {
			skipped = append(skipped, t(i18n.MsgStaffRevokeInactive, who.name()))
			continue
		}
		plan.items = append(plan.items, staffItem{personID: who.person.ID, code: who.person.UserID, name: who.name(), accounts: linked})
	}

	var b strings.Builder
	if len(plan.items) == 0 {
		b.WriteString(t(i18n.MsgStaffRevokeNobody))
	} else {
		b.WriteString(t(i18n.MsgStaffRevokeTitle, len(plan.items)))
		for i, it := range plan.items {
			b.WriteString("\n" + t(i18n.MsgStaffRevokeItem, i+1, it.name, nickList(it.accounts)))
		}
	}
	if len(skipped) > 0 {
		b.WriteString("\n\n" + t(i18n.MsgStaffRevokeSkipped) + "\n" + strings.Join(skipped, "\n"))
	}
	if len(plan.items) > 0 {
		b.WriteString("\n\n" + t(i18n.MsgStaffRevokeNote) + "\n" + t(i18n.MsgStaffRevokeConfirm, int(staffPlanTTL/time.Minute)))
		s.setPending(req, plan)
	}
	return b.String()
}

// ConfirmRevoke unlinks the accounts of the waiting plan. The people are not
// told.
func (s *StaffAccess) ConfirmRevoke(ctx context.Context, req StaffRequest) string {
	t := func(key string, a ...any) string { return i18n.T(req.Locale, key, a...) }
	plan := s.takePending(ctx, req, staffKindRevoke)
	if plan == nil {
		return t(i18n.MsgStaffNothingPending, "/thuhoi")
	}
	lines := []string{t(i18n.MsgStaffRevokeDoneTitle)}
	for _, it := range plan.items {
		ids := make([]uuid.UUID, 0, len(it.accounts))
		for _, c := range it.accounts {
			ids = append(ids, c.ID)
		}
		if err := s.dir.deps.Contacts.UnmergeContacts(ctx, ids); err != nil {
			lines = append(lines, t(i18n.MsgStaffRunFailed, it.name, err.Error()))
			continue
		}
		slog.Info("security.staff_access.revoked", "by", req.Caller.UserID, "person", it.code, "accounts", len(ids))
		lines = append(lines, t(i18n.MsgStaffRevokeDone, it.name))
	}
	return strings.Join(lines, "\n")
}
