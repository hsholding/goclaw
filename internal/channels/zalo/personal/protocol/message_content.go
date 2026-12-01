package protocol

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Content is a union type: can be a plain string or an attachment object.
// String is set for text messages; Raw is set for non-text (images, stickers, files).
type Content struct {
	String *string
	Raw    json.RawMessage // non-nil when content is a JSON object (attachment)
}

func (c *Content) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		c.String = &s
		return nil
	}
	c.Raw = slices.Clone(data) // preserve raw attachment payload
	return nil
}

func (c Content) MarshalJSON() ([]byte, error) {
	if c.String != nil {
		return json.Marshal(c.String)
	}
	return []byte("null"), nil
}

// Text returns the plain text content, or empty string for non-text.
func (c Content) Text() string {
	if c.String != nil {
		return *c.String
	}
	return ""
}

// Attachment holds parsed fields from a non-text content object.
type Attachment struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Href        string `json:"href"`
	Thumb       string `json:"thumb"`
	ThumbURL    string `json:"thumbUrl"`
	OriURL      string `json:"oriUrl"`
	NormalURL   string `json:"normalUrl"`
	Type        string `json:"type"`
}

// ParseAttachment extracts attachment metadata from non-text content.
// Returns nil if content is plain text or unrecognized.
func (c Content) ParseAttachment() *Attachment {
	if c.Raw == nil {
		return nil
	}
	var att Attachment
	if json.Unmarshal(c.Raw, &att) != nil {
		return &Attachment{} // unrecognized but non-text
	}
	return &att
}

// URL returns the best available attachment URL across Zalo content variants.
func (a *Attachment) URL() string {
	if a == nil {
		return ""
	}
	for _, candidate := range []string{a.Href, a.OriURL, a.NormalURL, a.Thumb, a.ThumbURL} {
		if strings.TrimSpace(candidate) != "" {
			return candidate
		}
	}
	return ""
}

// imageExts lists file extensions recognized as images by the agent's vision pipeline.
var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
}

// IsImage reports whether the attachment href points to an image file.
// Checks both file extension and Zalo CDN path patterns (e.g. /jpg/, /png/).
func (a *Attachment) IsImage() bool {
	if a == nil || a.URL() == "" {
		return false
	}
	path := strings.SplitN(a.URL(), "?", 2)[0]
	if imageExts[strings.ToLower(filepath.Ext(path))] {
		return true
	}
	// Zalo CDN paths like https://f20-zpc.zdn.vn/jpg/...
	lower := strings.ToLower(path)
	return strings.Contains(lower, "/jpg/") || strings.Contains(lower, "/png/") ||
		strings.Contains(lower, "/gif/") || strings.Contains(lower, "/webp/")
}

// AttachmentText returns a human-readable placeholder for non-text content.
func (c Content) AttachmentText() string {
	if card := c.ContactCard(); card != nil {
		return card.Text()
	}
	att := c.ParseAttachment()
	if att == nil {
		return ""
	}
	if att.IsImage() {
		if att.Title != "" {
			return fmt.Sprintf("[User sent an image: %s]", att.Title)
		}
		return "[User sent an image]"
	}
	if att.URL() != "" {
		if att.Title != "" {
			return fmt.Sprintf("[User sent a file: %s]", att.Title)
		}
		return "[User sent a file]"
	}
	return "[User sent a non-text message]"
}

// ContactCard is a Zalo "danh thiếp": somebody's name, and their phone when
// the card carries one.
//
// Until this was read, a card reached the agent as "[User sent a file: Hoang
// Vung]" and the channel downloaded the card's link — the Zalo home page — as
// if it were a document. Leaders hand out leads as cards, so six of seven
// numbers given in one go were lost although the phone was printed on every
// card.
type ContactCard struct {
	Name   string
	Phone  string
	UserID string
	// Keys lists the field names the card arrived with, for the log — never
	// their values.
	Keys []string
}

// cardActions are the content actions Zalo uses for a contact card.
var cardActions = map[string]bool{
	"show.profile":     true,
	"recommened.user":  true, // sic: Zalo's spelling
	"recommended.user": true,
}

// ContactCard returns the card in a message, or nil when it is not one.
func (c Content) ContactCard() *ContactCard {
	if c.Raw == nil {
		return nil
	}
	var raw map[string]any
	if json.Unmarshal(c.Raw, &raw) != nil {
		return nil
	}
	str := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			switch v := m[k].(type) {
			case string:
				if s := strings.TrimSpace(v); s != "" {
					return s
				}
			case float64:
				return strconv.FormatFloat(v, 'f', -1, 64)
			}
		}
		return ""
	}
	params := jsonObject(raw["params"])
	desc := jsonObject(raw["description"])
	action := strings.ToLower(str(raw, "action"))
	isCard := cardActions[action]
	if !isCard {
		// Some clients send a card with no action but with the contact in
		// the structured fields. Links, calls, bank cards and plain QR codes
		// never carry a contact id, so they stay out.
		for _, m := range []map[string]any{params, desc} {
			if m != nil && str(m, "contactUid", "contactId") != "" {
				isCard = true
			}
		}
	}
	if !isCard {
		return nil
	}
	card := &ContactCard{}
	for k := range raw {
		card.Keys = append(card.Keys, k)
	}
	for _, m := range []map[string]any{params, desc} {
		if m == nil {
			continue
		}
		for k := range m {
			card.Keys = append(card.Keys, "~"+k)
		}
		if card.Phone == "" {
			card.Phone = FindPhone(str(m, "phone", "phoneNumber", "phone_number", "msisdn"))
		}
		if card.Name == "" {
			card.Name = str(m, "zaloName", "displayName", "dName", "userName", "name")
		}
		if card.UserID == "" {
			card.UserID = str(m, "contactUid", "uid", "userId", "userid")
		}
	}
	if card.Name == "" {
		card.Name = str(raw, "title")
	}
	if card.Phone == "" {
		// The card shows the number under the name; that line is the
		// description when it is not structured.
		for _, s := range []string{str(raw, "description"), str(raw, "title")} {
			if p := FindPhone(s); p != "" {
				card.Phone = p
				break
			}
		}
	}
	if card.UserID == "" && params == nil {
		card.UserID = str(raw, "params")
	}
	slices.Sort(card.Keys)
	return card
}

// Text is how the card reads to the agent.
func (k *ContactCard) Text() string {
	name := strings.TrimSpace(k.Name)
	if name == "" {
		name = "không rõ tên"
	}
	if k.Phone != "" {
		return fmt.Sprintf("[Danh thiếp Zalo: %s · SĐT %s]", name, k.Phone)
	}
	return fmt.Sprintf("[Danh thiếp Zalo: %s · danh thiếp không kèm số điện thoại]", name)
}

// jsonObject reads a field that is either an object or a JSON string holding
// one.
func jsonObject(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case string:
		s := strings.TrimSpace(t)
		if !strings.HasPrefix(s, "{") {
			return nil
		}
		var m map[string]any
		if json.Unmarshal([]byte(s), &m) == nil {
			return m
		}
	}
	return nil
}

// phonePattern finds a Vietnamese mobile number: 0 or 84 then nine digits,
// allowing the spaces and dots people type between groups.
var phonePattern = regexp.MustCompile(`(?:\+?84|0)[\s.]?(?:\d[\s.]?){8}\d`)

// FindPhone returns the first Vietnamese phone number in s, as ten digits
// starting with 0, or "".
func FindPhone(s string) string {
	m := phonePattern.FindString(s)
	if m == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range m {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if strings.HasPrefix(d, "84") && len(d) == 11 {
		d = "0" + d[2:]
	}
	if len(d) != 10 || d[0] != '0' {
		return ""
	}
	return d
}
