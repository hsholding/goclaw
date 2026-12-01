package personal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// LookupZaloProfile finds the Zalo account registered to a phone number on
// the bot's own account and reads its public profile.
//
// The globalId is taken only from the two-way verified lookup: it is the key
// Ant CRM files the customer's conversations under, so a wrong one would put
// a stranger's chats on the customer's record.
func (c *Channel) LookupZaloProfile(ctx context.Context, phone string) (*channels.ZaloProfile, error) {
	api := c.API()
	if api == nil {
		return nil, fmt.Errorf("zalo_personal: not connected")
	}
	if strings.HasPrefix(phone, "0") {
		phone = "84" + phone[1:]
	}
	raw, err := api.FindUser(ctx, protocol.FindUserParams{PhoneNumber: phone})
	if err != nil {
		var apiErr *protocol.APIError
		if errors.As(err, &apiErr) && apiErr.Code == 216 {
			return nil, nil // no account that may be found by this number
		}
		return nil, err
	}
	p := parseFoundProfile(raw, time.Now())
	if p == nil || p.AccountID == "" {
		return nil, nil
	}
	if gid, err := api.VerifiedGlobalID(ctx, p.AccountID); err == nil {
		p.GlobalID = gid
	} else {
		p.GlobalID = ""
	}
	return p, nil
}

// parseFoundProfile reads a findUser answer. Ids and gender have been seen
// both as strings and as numbers; gender is 0 for male, 1 for female.
func parseFoundProfile(raw []byte, now time.Time) *channels.ZaloProfile {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			switch v := m[k].(type) {
			case string:
				if s := strings.TrimSpace(v); s != "" && s != "null" {
					return s
				}
			case float64:
				return strconv.FormatFloat(v, 'f', -1, 64)
			}
		}
		return ""
	}
	p := &channels.ZaloProfile{
		AccountID: str("uid", "userId"),
		Name:      str("display_name", "zalo_name", "displayName", "zaloName"),
		AvatarURL: str("avatar"),
	}
	if p.AccountID == "0" {
		p.AccountID = ""
	}
	switch str("gender") {
	case "0":
		p.Gender = "male"
	case "1":
		p.Gender = "female"
	}
	// sdob is "DD/MM/YYYY" when the person shows their full birthday;
	// "DD/MM" or nothing otherwise.
	if t, err := time.Parse("02/01/2006", str("sdob")); err == nil && t.Year() >= 1900 && !t.After(now) {
		p.BirthDate = t.Format("2006-01-02")
		p.BirthYear = t.Year()
	}
	return p
}

var _ channels.ZaloProfileProvider = (*Channel)(nil)
