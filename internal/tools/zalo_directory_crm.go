package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// DirectoryCRMStaff is one member of staff as the company CRM records them.
// The CRM is where full names and phone numbers are kept, so it is what a
// Zalo nickname gets checked against before an account is linked to a person.
type DirectoryCRMStaff struct {
	ID         string // the CRM's own id for the account
	Name       string
	Phone      string
	PersonCode string // directory code the CRM already has for them, if any
}

// maxNamesakeLookups bounds how many colleagues sharing a given name are
// looked up by phone for one preview. Each lookup is a call to the platform.
const maxNamesakeLookups = 2

// phoneLookupTTL is how long a phone → account answer is reused. Phone search
// is rate-limited by the platform, and the answer does not change by the hour.
const phoneLookupTTL = 12 * time.Hour

type phoneLookup struct {
	id, name string
	at       time.Time
}

var phoneLookups = struct {
	sync.Mutex
	m map[string]phoneLookup
}{m: map[string]phoneLookup{}}

var errNoPhoneLookup = errors.New("this channel cannot look an account up by phone number")

// phoneDigits keeps the digits of a phone number, or "" when there are too
// few to be one.
func phoneDigits(phone string) string {
	var b strings.Builder
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	if b.Len() < 9 || b.Len() > 15 {
		return ""
	}
	return b.String()
}

// accountByPhone asks the platform which account a phone number belongs to.
// An empty id with no error means no account can be found by that number.
func (t *DirectoryAccessTool) accountByPhone(ctx context.Context, channel, phone string) (id, name string, err error) {
	digits := phoneDigits(phone)
	if digits == "" {
		return "", "", errors.New("that is not a phone number")
	}
	if t.deps.FindAccountByPhone == nil {
		return "", "", errNoPhoneLookup
	}
	key := channel + "\x1f" + digits
	phoneLookups.Lock()
	hit, ok := phoneLookups.m[key]
	phoneLookups.Unlock()
	if ok && time.Since(hit.at) < phoneLookupTTL {
		return hit.id, hit.name, nil
	}
	id, name, err = t.deps.FindAccountByPhone(ctx, channel, digits)
	if err != nil {
		slog.Warn("directory_access.phone_lookup_failed", "channel", channel, "error", err)
		return "", "", err
	}
	phoneLookups.Lock()
	phoneLookups.m[key] = phoneLookup{id: id, name: name, at: time.Now()}
	phoneLookups.Unlock()
	return id, name, nil
}

// crmStaff returns the CRM's staff list, or nil when there is no CRM or it
// did not answer. A missing CRM never blocks the directory: the checks that
// depend on it are simply not made, and the preview says so.
func (t *DirectoryAccessTool) crmStaff(ctx context.Context, caller *store.VerifiedPerson) []DirectoryCRMStaff {
	if t.deps.CRMStaff == nil || caller == nil {
		return nil
	}
	staff, err := t.deps.CRMStaff(ctx, caller.UserID)
	if err != nil {
		slog.Warn("directory_access.crm_staff_failed", "error", err)
		return nil
	}
	return staff
}

// matchCRMStaff finds who a typed name is in the CRM: the one whose full name
// it is, or failing that everyone whose name shares all its words with it
// ("Hoàng Phú" against "Hoàng Văn Phú").
func matchCRMStaff(staff []DirectoryCRMStaff, name string) (exact *DirectoryCRMStaff, partial []DirectoryCRMStaff) {
	want := foldPersonName(name)
	if want == "" {
		return nil, nil
	}
	for i := range staff {
		have := foldPersonName(staff[i].Name)
		switch {
		case have == "":
		case have == want:
			return &staff[i], nil
		case nameContainsWords(have, want) || nameContainsWords(want, have):
			partial = append(partial, staff[i])
		}
	}
	return nil, partial
}

// crmStaffForPerson finds a directory person in the CRM: by the code the CRM
// holds for them, else by full name.
func crmStaffForPerson(staff []DirectoryCRMStaff, code, name string) *DirectoryCRMStaff {
	for i := range staff {
		if staff[i].PersonCode != "" && strings.EqualFold(staff[i].PersonCode, code) {
			return &staff[i]
		}
	}
	exact, _ := matchCRMStaff(staff, name)
	return exact
}

func givenName(folded string) string {
	words := strings.Fields(folded)
	if len(words) == 0 {
		return ""
	}
	return words[len(words)-1]
}

// crmNamesakes lists colleagues who share a given name with name but are
// somebody else — "Đặng Văn Vỹ" for "Vi Văn Vỹ". A Zalo nickname usually
// carries only the given name, so these are the people it could also be.
func crmNamesakes(staff []DirectoryCRMStaff, name string) []DirectoryCRMStaff {
	want := foldPersonName(name)
	given := givenName(want)
	if given == "" {
		return nil
	}
	var out []DirectoryCRMStaff
	for _, s := range staff {
		have := foldPersonName(s.Name)
		if have != want && givenName(have) == given {
			out = append(out, s)
		}
	}
	return out
}

func crmStaffNames(staff []DirectoryCRMStaff) string {
	names := make([]string, 0, len(staff))
	for _, s := range staff {
		names = append(names, s.Name)
	}
	return strings.Join(names, ", ")
}

// checkAccountAgainstCRM compares the account about to be linked with what
// the CRM knows about the person. It returns lines for the preview, and a
// refusal when the account demonstrably belongs to a different colleague.
//
// A nickname is not evidence: "Thanh Vỹ" was once offered as the director
// "Vi Văn Vỹ" when it was the salesman "Đặng Văn Vỹ". The phone number the
// CRM holds is evidence, so it is used wherever there is one.
func (t *DirectoryAccessTool) checkAccountAgainstCRM(
	ctx context.Context, channel, accountID, personName string,
	person *DirectoryCRMStaff, staff []DirectoryCRMStaff,
) (notes map[string]any, refusal string) {
	notes = map[string]any{}
	verified := false
	if person != nil && phoneDigits(person.Phone) != "" {
		id, zaloName, err := t.accountByPhone(ctx, channel, person.Phone)
		switch {
		case err != nil:
			notes["phone_check"] = "not checked: the phone number Ant CRM holds for " + person.Name +
				" could not be looked up on Zalo just now, so this link rests on the name alone."
		case id == "":
			notes["phone_check"] = "not checked: no Zalo account can be found by the phone number Ant CRM holds for " +
				person.Name + " (they may have switched phone search off), so this link rests on the name alone."
		case id == accountID:
			verified = true
			notes["phone_check"] = "VERIFIED: the phone number Ant CRM holds for " + person.Name + " belongs to this Zalo account."
		default:
			notes["phone_check"] = fmt.Sprintf(
				"WARNING: the phone number Ant CRM holds for %s belongs to a DIFFERENT Zalo account, named %q. "+
					"One person can have several accounts, so this is not refused — but say it to the owner and let them choose.",
				person.Name, zaloName)
		}
	}
	if verified {
		return notes, ""
	}

	namesakes := crmNamesakes(staff, personName)
	for i, other := range namesakes {
		if i >= maxNamesakeLookups || phoneDigits(other.Phone) == "" {
			continue
		}
		if id, _, err := t.accountByPhone(ctx, channel, other.Phone); err == nil && id == accountID {
			slog.Warn("security.directory_access.account_belongs_to_namesake", "account", accountID)
			return nil, fmt.Sprintf(
				"this Zalo account is registered to the phone number Ant CRM holds for %s, not for %s. "+
					"They share a given name, and the nickname does not tell them apart. Nothing was changed. "+
					"Tell the owner exactly this and ask which person they meant.",
				other.Name, personName)
		}
	}
	if len(namesakes) > 0 {
		notes["same_given_name"] = "Ant CRM also lists " + crmStaffNames(namesakes) +
			". The Zalo nickname alone does not say which of them this account is: tell the owner, " +
			"and go ahead only for the person they named in full."
	}
	return notes, ""
}

// findByPhone answers find_account for a phone number the owner supplied.
func (t *DirectoryAccessTool) findByPhone(ctx context.Context, channelType, channel string, people []store.TenantUserData, phone string) *Result {
	id, name, err := t.accountByPhone(ctx, channel, phone)
	if err != nil {
		return ErrorResult("could not look the phone number up on Zalo: " + err.Error() +
			". Use find_account with the person's name instead.")
	}
	if id == "" {
		return jsonResult(map[string]any{"count": 0, "accounts": nil,
			"hint": "No Zalo account can be found by that phone number (the person may have switched phone search off, or the number is not on Zalo). Search by name instead."})
	}
	view := directoryAccountView{AccountID: id, Name: name, Source: "phone_lookup",
		PhoneMatch: "this account is registered to the phone number given"}
	contact, memberName, rErr := t.resolveAccount(ctx, channelType, channel, id)
	res := map[string]any{"channel": channel, "count": 1}
	switch {
	case rErr != nil:
		res["hint"] = "This is their Zalo account, but the bot has never seen it on this channel, so it cannot be linked yet. " +
			"They must first message the bot, or post in a group the bot is in."
	case contact != nil:
		view.Source = "contact"
		if contact.MergedID != nil {
			for _, p := range people {
				if p.ID == *contact.MergedID {
					view.LinkedTo = p.UserID
				}
			}
		}
	default:
		view.Source = "group_member"
		if view.Name == "" {
			view.Name = memberName
		}
	}
	res["accounts"] = []directoryAccountView{view}
	return jsonResult(res)
}

// markPhoneMatch tells a name search which of the accounts found is the one
// registered to the phone number the CRM holds for that person — the answer
// to "this colleague has three Zalo nicknames, which one is theirs".
func (t *DirectoryAccessTool) markPhoneMatch(ctx context.Context, channel, query string, caller *store.VerifiedPerson, accounts []directoryAccountView) string {
	if len(accounts) < 2 {
		return ""
	}
	exact, partial := matchCRMStaff(t.crmStaff(ctx, caller), query)
	if exact == nil && len(partial) == 1 {
		exact = &partial[0]
	}
	if exact == nil || phoneDigits(exact.Phone) == "" {
		return ""
	}
	id, _, err := t.accountByPhone(ctx, channel, exact.Phone)
	if err != nil || id == "" {
		return ""
	}
	for i := range accounts {
		if accounts[i].AccountID == id {
			accounts[i].PhoneMatch = "registered to the phone number Ant CRM holds for " + exact.Name
			return "One of these accounts is registered to the phone number Ant CRM holds for " + exact.Name +
				" (see phone_match). Offer that one to the owner as the likely account, and still let them confirm."
		}
	}
	return ""
}
