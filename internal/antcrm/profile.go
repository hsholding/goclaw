package antcrm

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Profile is what the bot knows about a customer beyond name and phone — from
// a Zalo contact card, a lookup of the number on the bot's own Zalo account,
// or the leader's message. Ant CRM fills only fields that are still empty and
// never overwrites what a salesperson set by hand (§6.19).
type Profile struct {
	// ZaloGlobalID is the same from every Zalo account. Ant CRM matches
	// conversations to the customer by it, and never overwrites it.
	ZaloGlobalID string `json:"zaloGlobalId,omitempty"`
	ZaloName     string `json:"zaloName,omitempty"`
	AvatarURL    string `json:"avatarUrl,omitempty"`
	Gender       string `json:"gender,omitempty"`    // male | female
	BirthDate    string `json:"birthDate,omitempty"` // YYYY-MM-DD
	BirthYear    int    `json:"birthYear,omitempty"`
	Province     string `json:"province,omitempty"`
	AddressLine  string `json:"addressLine,omitempty"`
	Source       string `json:"source,omitempty"`
	Via          string `json:"via,omitempty"` // zalo_card | zalo_lookup | text
}

// Empty reports whether there is nothing to send.
func (p Profile) Empty() bool {
	return p.ZaloGlobalID == "" && p.ZaloName == "" && p.AvatarURL == "" && p.Gender == "" &&
		p.BirthDate == "" && p.BirthYear == 0 && p.Province == "" && p.AddressLine == "" && p.Source == ""
}

// ProfileResult says which fields Ant CRM filled and which it left alone.
type ProfileResult struct {
	Filled  []string       `json:"filled"`
	Skipped []ProfileIssue `json:"skipped"`
}

// ProfileIssue is one field Ant CRM did not fill, and why (already_set,
// locked, belongs_to_other, conflicts_birth_year, not_in_catalog).
type ProfileIssue struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// Warning is something about a write the person who ordered it should know —
// above all a Zalo account that already belongs to another customer.
type Warning struct {
	Field      string `json:"field"`
	Reason     string `json:"reason"`
	CustomerID string `json:"customerId"`
	CustomerNo int    `json:"customerNo"`
}

// zaloImageHosts are where Ant CRM accepts an avatar from; anything else is a
// 400 that, at enter-by-phone, would stop the customer being created at all.
var zaloImageHosts = []string{"zadn.vn", "zdn.vn", "zalo.me", "zaloapp.com"}

// Clean returns the profile with every field Ant CRM would reject removed, so
// sending it can never block the write it rides on. Trimmed and bounded, an
// avatar only from Zalo's image hosts, a birth date only when it is a real
// past date, and a birth year only when it agrees with the date.
func (p Profile) Clean(now time.Time) Profile {
	trim := func(s string, max int) string {
		s = strings.Join(strings.Fields(s), " ")
		if utf8.RuneCountInString(s) > max {
			s = string([]rune(s)[:max])
		}
		return s
	}
	out := Profile{
		ZaloGlobalID: trim(p.ZaloGlobalID, 128),
		ZaloName:     trim(p.ZaloName, 120),
		Province:     trim(p.Province, 120),
		AddressLine:  trim(p.AddressLine, 300),
		Source:       trim(p.Source, 120),
	}
	switch p.Via {
	case "zalo_card", "zalo_lookup", "text":
		out.Via = p.Via
	}
	switch g := strings.ToLower(strings.TrimSpace(p.Gender)); g {
	case "male", "female":
		out.Gender = g
	}
	if u, err := url.Parse(strings.TrimSpace(p.AvatarURL)); err == nil && u.Scheme == "https" {
		host := strings.ToLower(u.Hostname())
		for _, h := range zaloImageHosts {
			if host == h || strings.HasSuffix(host, "."+h) {
				out.AvatarURL = u.String()
				break
			}
		}
	}
	if d, err := time.Parse("2006-01-02", strings.TrimSpace(p.BirthDate)); err == nil && d.Year() >= 1900 && !d.After(now) {
		out.BirthDate = d.Format("2006-01-02")
	}
	if p.BirthYear >= 1900 && p.BirthYear <= now.Year() {
		if out.BirthDate == "" || strings.HasPrefix(out.BirthDate, strconv.Itoa(p.BirthYear)) {
			out.BirthYear = p.BirthYear
		}
	}
	return out
}

// GenderFromText reads "Nữ", "Nam", "female", "male" as Ant CRM's values.
func GenderFromText(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "nữ", "nu", "female", "f", "1":
		return "female"
	case "nam", "male", "m", "0":
		return "male"
	}
	return ""
}

// profileRejected reports a 400 caused by the profile block itself.
func profileRejected(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		return false
	}
	switch DetailReason(err) {
	case "invalid_profile", "invalid_profile_field", "field_not_allowed":
		return true
	}
	return false
}

// EnterByPhoneWithProfile is EnterByPhone carrying what is known about the
// customer. A profile Ant CRM refuses as malformed is dropped and the call
// repeated without it: the customer reaching the salesperson matters more
// than their avatar.
func (c *Client) EnterByPhoneWithProfile(ctx context.Context, actingPerson, phone, fullName, stageID string, p *Profile) (*WriteResult, error) {
	if p == nil || p.Empty() {
		return c.EnterByPhone(ctx, actingPerson, phone, fullName, stageID)
	}
	body := map[string]any{"phone": phone, "profile": p}
	if fullName != "" {
		body["fullName"] = fullName
	}
	if stageID != "" {
		body["crmStatusId"] = stageID
	}
	res, err := c.write(ctx, http.MethodPost, "/crm/customers/enter-by-phone", actingPerson, body)
	if err != nil && profileRejected(err) {
		res2, err2 := c.EnterByPhone(ctx, actingPerson, phone, fullName, stageID)
		if err2 != nil {
			return nil, err2
		}
		res2.ProfileError = err.Error()
		return res2, nil
	}
	return res, err
}

// UpdateProfile fills the empty fields of an existing customer's profile.
// customerID may be the id or the customer number.
func (c *Client) UpdateProfile(ctx context.Context, actingPerson, customerID string, p Profile) (*WriteResult, error) {
	return c.write(ctx, http.MethodPatch, "/crm/customers/"+url.PathEscape(customerID)+"/ho-so",
		actingPerson, map[string]any{"profile": p})
}
