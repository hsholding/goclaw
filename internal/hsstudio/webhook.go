// Package hsstudio receives notices from HS Studio, the company's video
// production system, and passes each one on to the person it is about.
//
// HS Studio calls one webhook when a video is published, after it has put the
// video and its script in that person's day folder on Google Drive. The
// person is named by their directory code, so the notice reaches them the
// same way every other notice from this gateway does.
package hsstudio

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Headers HS Studio sends with every delivery. The key itself travels in
// Authorization as a bearer token.
const (
	HeaderEvent     = "X-HS-Su-Kien"
	HeaderSignature = "X-HS-Ky"
)

// Kinds of event, as HS Studio names them in su_kien.
const (
	EventPublished = "xuat-xong" // the final cut is out and on Google Drive
	EventDraft     = "nhap-xong" // a draft is waiting for review
	EventFailed    = "loi"       // rendering a video failed
	EventTest      = "thu"       // the admin pressed "Gửi thử"
)

// Refusals. Coarse on purpose: a caller without the key learns only that it
// was refused, never which check it failed.
var (
	ErrNoKey        = errors.New("hsstudio: no webhook key configured")
	ErrBadAuth      = errors.New("hsstudio: authorization does not match")
	ErrBadSignature = errors.New("hsstudio: signature does not match")
)

// Sign is what HS Studio puts in X-HS-Ky:
// "sha256=" + hex(HMAC-SHA256(key, body)), over the raw body bytes.
func Sign(key string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks both things HS Studio proves with the key: the bearer token
// and the body signature. Either alone is refused.
//
// The signature carries no time, so a delivery that was copied could be sent
// again later and still verify. The receiver closes that with its ledger of
// event ids and by refusing events whose own time is old; see the handler.
func Verify(key, authorization, signature string, body []byte) error {
	if key == "" {
		return ErrNoKey
	}
	scheme, token, _ := strings.Cut(strings.TrimSpace(authorization), " ")
	if !strings.EqualFold(scheme, "Bearer") ||
		!hmac.Equal([]byte(strings.TrimSpace(token)), []byte(key)) {
		return ErrBadAuth
	}
	if !hmac.Equal([]byte(Sign(key, body)), []byte(strings.TrimSpace(signature))) {
		return ErrBadSignature
	}
	return nil
}

// Event is one delivery, as much of it as this gateway uses.
type Event struct {
	// ID is the event's id. A retry, and an admin's manual resend, carry the
	// same one. The test event has none.
	ID      string          `json:"ma_su_kien"`
	Kind    string          `json:"su_kien"`
	At      string          `json:"luc"`
	Person  Person          `json:"nguoi"`
	Video   Video           `json:"viec"`
	Drive   *Drive          `json:"drive"`
	Post    *PostKit        `json:"goi_dang"`
	Failure json.RawMessage `json:"loi"`
	// Message is HS Studio's own wording of the notice, in Vietnamese.
	Message string `json:"loi_nhan"`
}

// Person is whose video it is. Code is the directory code and the one field
// that identifies them; HS Studio leaves it empty until its admin fills it in.
type Person struct {
	Code  string `json:"ma_nhan_su"`
	Login string `json:"ten_dang_nhap"`
	Name  string `json:"ten_hien"`
}

// Video is the job in HS Studio.
type Video struct {
	ID      string `json:"ma"`
	Title   string `json:"tieu_de"`
	Project string `json:"du_an"`
	// Version goes up each time the video is edited and published again.
	Version int `json:"phien_ban"`
}

// Drive is where HS Studio put the published video. Folder is the person's
// folder for the day: every video they publish that day goes into it.
type Drive struct {
	Folder     string          `json:"thu_muc"`
	FolderName string          `json:"thu_muc_ten"`
	Video      string          `json:"video"`
	Script     string          `json:"kich_ban"`
	Error      json.RawMessage `json:"loi"`
}

// PostKit is HS Studio's suggestion for posting the video.
type PostKit struct {
	TikTok        *Caption `json:"tiktok"`
	Facebook      *Caption `json:"facebook"`
	PinnedComment string   `json:"binh_luan_ghim"`
	CoverTitle    string   `json:"tieu_de_bia"`
}

// Caption is the text and hashtags for one platform.
type Caption struct {
	Text     string   `json:"caption"`
	Hashtags []string `json:"hashtag"`
}

// Parse reads a delivery's body.
func Parse(body []byte) (*Event, error) {
	var ev Event
	if err := json.Unmarshal(body, &ev); err != nil {
		return nil, fmt.Errorf("hsstudio: body is not a notice: %w", err)
	}
	ev.Kind = strings.TrimSpace(ev.Kind)
	ev.ID = strings.TrimSpace(ev.ID)
	return &ev, nil
}

// timeLayouts are the ways HS Studio writes luc: "+0700" without a colon is
// what it sends today; RFC 3339 is accepted in case that changes.
var timeLayouts = []string{
	"2006-01-02T15:04:05-0700",
	"2006-01-02T15:04:05.999999999-0700",
	time.RFC3339Nano,
}

// Time is when the event happened, by HS Studio's clock.
func (e *Event) Time() (time.Time, error) {
	s := strings.TrimSpace(e.At)
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("hsstudio: unreadable event time %q", s)
}

// rawText renders a field HS Studio may send as a string or as an object.
// Null and empty read as "".
func rawText(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return str
	}
	return s
}
