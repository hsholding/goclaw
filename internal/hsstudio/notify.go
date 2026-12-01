package hsstudio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Staff is one current member of staff the notice may be for.
type Staff struct {
	Code string // directory code, e.g. HS0008
	Name string // as the directory shows it
}

// Unreachable is a send that no retry will fix: the person has no Zalo
// account tied to them, or has never messaged the bot's account. Anything
// else a send returns is taken as passing (the bot is offline, the queue is
// full) and worth HS Studio trying again later.
type Unreachable struct{ Reason string }

func (u *Unreachable) Error() string { return u.Reason }

// Notifier turns an event into messages.
type Notifier struct {
	// Send messages one person, addressed by directory code.
	Send func(ctx context.Context, personCode, text string) error
	// Staff lists current internal staff: no external people, nobody who
	// has left.
	Staff func(ctx context.Context) ([]Staff, error)
	// Admin is the directory code of whoever hears about everything that
	// could not be delivered. Empty leaves those only in the log.
	Admin string
	// Claim records a key and reports whether it is new; Release forgets
	// it. They remember which day folders a person has already been sent,
	// so the second video of the day says so. Both optional.
	Claim   func(ctx context.Context, key string) (bool, error)
	Release func(ctx context.Context, key string)
}

// Handle passes one event on. It returns an error only when nothing went out
// and trying again later could help — the caller then has HS Studio resend.
func (n *Notifier) Handle(ctx context.Context, ev *Event) error {
	switch ev.Kind {
	case EventPublished:
		return n.published(ctx, ev)
	case EventFailed:
		return n.tellAdmin(ctx, failedText(ev))
	case EventTest:
		return n.tellAdmin(ctx, "✅ HS Studio gửi thử tới bot Khởi Tâm: webhook đã nối xong.")
	}
	return nil
}

func (n *Notifier) published(ctx context.Context, ev *Event) error {
	staff, err := n.Staff(ctx)
	if err != nil {
		return fmt.Errorf("hsstudio: cannot read the directory: %w", err)
	}
	title := videoTitle(ev)
	folder := driveFolder(ev)
	to, byName, why := recipient(staff, ev.Person)
	if to == nil {
		return n.tellAdmin(ctx, noRecipientText(ev, title, folder, why))
	}

	var text, folderKey string
	if folder != "" {
		first := true
		if n.Claim != nil {
			key := "thu-muc:" + folder
			switch ok, err := n.Claim(ctx, key); {
			case err != nil:
				slog.Warn("hs studio: cannot check the day folder, announcing it as new", "error", err)
			case ok:
				folderKey = key
			default:
				first = false
			}
		}
		text = publishedText(title, ev.Video.Version, folder, first)
	} else {
		text = internalOnlyText(ev, title)
	}

	if err := n.Send(ctx, to.Code, text); err != nil {
		// The folder was not announced after all, so the next video of
		// the day must not be worded as an addition to it.
		if folderKey != "" && n.Release != nil {
			n.Release(ctx, folderKey)
		}
		var u *Unreachable
		if errors.As(err, &u) {
			return n.tellAdmin(ctx, unreachableText(to.Name, title, folder, u.Reason))
		}
		return err
	}
	slog.Info("hs studio: video sent", "person", to.Code, "video", ev.Video.ID, "by_name", byName)

	// The video is with them. What follows is extra, so a failure is only
	// logged — asking HS Studio to resend would repeat the video message.
	if kit := postKitText(title, ev.Post); kit != "" {
		if err := n.Send(ctx, to.Code, kit); err != nil {
			slog.Warn("hs studio: post suggestions not sent", "person", to.Code, "error", err)
		}
	}
	if byName {
		n.tellAdminQuietly(ctx, fmt.Sprintf(
			"ℹ️ HS Studio chưa nhập mã nhân sự cho «%s». Em đã gửi video «%s» cho %s theo tên. Anh nhập mã nhân sự trong HS Studio (Quản trị) để lần sau gửi đúng người chắc chắn.",
			personLabel(ev.Person), title, to.Name))
	}
	if folder == "" {
		n.tellAdminQuietly(ctx, driveFailedText(ev, title, to.Name))
	}
	return nil
}

// tellAdmin sends the admin a message that is the only trace of something.
// A passing failure goes back to the caller so HS Studio resends.
func (n *Notifier) tellAdmin(ctx context.Context, text string) error {
	if n.Admin == "" {
		slog.Warn("hs studio: no admin to tell", "text", text)
		return nil
	}
	err := n.Send(ctx, n.Admin, text)
	var u *Unreachable
	if errors.As(err, &u) {
		slog.Warn("hs studio: admin cannot be reached", "admin", n.Admin, "reason", u.Reason, "text", text)
		return nil
	}
	return err
}

// tellAdminQuietly is for notes that come after the person already has their
// video: nothing is retried for them.
func (n *Notifier) tellAdminQuietly(ctx context.Context, text string) {
	if err := n.tellAdmin(ctx, text); err != nil {
		slog.Warn("hs studio: note to admin not sent", "error", err, "text", text)
	}
}

// recipient finds who the video is for.
//
// The code decides when there is one, and only the code: a code that is not
// a current member of staff is reported, never replaced by a guess from the
// name. Without a code the display name, then the login, must match exactly
// one member of staff. Two matches is a stop, not a pick — a name shared by
// two people is how a video reaches the wrong one.
func recipient(staff []Staff, p Person) (to *Staff, byName bool, why string) {
	if code := strings.TrimSpace(p.Code); code != "" {
		for i := range staff {
			if strings.EqualFold(staff[i].Code, code) {
				return &staff[i], false, ""
			}
		}
		return nil, false, fmt.Sprintf("mã nhân sự %s không phải nhân sự hiện tại trong danh bạ của bot", clean(code, 40))
	}
	for _, said := range []string{p.Name, p.Login} {
		words := strings.Fields(fold(said))
		if len(words) == 0 {
			continue
		}
		var hits []int
		for i := range staff {
			if hasWords(strings.Fields(fold(staff[i].Name)), words) {
				hits = append(hits, i)
			}
		}
		switch len(hits) {
		case 0:
			continue
		case 1:
			return &staff[hits[0]], true, ""
		default:
			names := make([]string, 0, len(hits))
			for _, i := range hits {
				names = append(names, staff[i].Name)
			}
			return nil, false, fmt.Sprintf("HS Studio chưa nhập mã nhân sự, và tên «%s» khớp %d người (%s)",
				clean(said, 60), len(hits), strings.Join(names, ", "))
		}
	}
	return nil, false, "HS Studio chưa nhập mã nhân sự, và tên không khớp ai trong danh bạ nhân sự"
}

// hasWords reports whether want appears in name as consecutive words.
func hasWords(name, want []string) bool {
	for i := 0; i+len(want) <= len(name); i++ {
		match := true
		for j := range want {
			if name[i+j] != want[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// fold is a name's comparison form: lower case, no accents, single spaces.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case r == 'đ':
			b.WriteRune('d')
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// driveFolder is the day folder's link, or "" when the video is not on
// Drive. Only a Google Drive link is passed on: whatever else the field
// holds is not what the person is told it is.
func driveFolder(ev *Event) string {
	if ev.Drive == nil || rawText(ev.Drive.Error) != "" {
		return ""
	}
	return driveLink(ev.Drive.Folder)
}

func driveLink(s string) string {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	if strings.HasPrefix(s, "https://drive.google.com/") || strings.HasPrefix(s, "https://docs.google.com/") {
		return s
	}
	return ""
}

func videoTitle(ev *Event) string {
	if t := clean(ev.Video.Title, 200); t != "" {
		return t
	}
	if id := clean(ev.Video.ID, 120); id != "" {
		return id
	}
	return "(không tên)"
}

func versionNote(v int) string {
	if v > 1 {
		return " (bản " + strconv.Itoa(v) + ")"
	}
	return ""
}

func publishedText(title string, version int, folder string, first bool) string {
	if first {
		return "🎬 Video «" + title + "» đã xuất bản cuối" + versionNote(version) + ".\n" +
			"📁 Thư mục hôm nay (video + kịch bản): " + folder
	}
	return "🎬 Thêm video mới vào thư mục hôm nay: «" + title + "»" + versionNote(version) + ".\n" +
		"📁 " + folder
}

// internalOnlyText is the message when the video did not reach Drive: HS
// Studio's own wording, which carries its download link.
func internalOnlyText(ev *Event, title string) string {
	msg := cleanText(ev.Message, 1500)
	if msg == "" {
		return "🎬 Video «" + title + "» đã xuất bản cuối" + versionNote(ev.Video.Version) +
			". Bản trên Google Drive chưa có, em đã báo quản trị."
	}
	return msg + "\n(Link tải chỉ mở được trong mạng công ty và hết hạn sau 3 ngày.)"
}

func noRecipientText(ev *Event, title, folder, why string) string {
	where := folder
	if where == "" {
		where = "chưa có link Google Drive"
	}
	return "⚠️ HS Studio: video «" + title + "» của " + personLabel(ev.Person) +
		" đã xuất bản nhưng em chưa biết gửi cho ai: " + why + ".\n📁 " + where
}

func unreachableText(name, title, folder, reason string) string {
	where := folder
	if where == "" {
		where = "chưa có link Google Drive"
	}
	return "⚠️ HS Studio: chưa gửi được video «" + title + "» cho " + name + ": " + clean(reason, 200) + ".\n" +
		"📁 " + where + "\nAnh chuyển giúp, hoặc nhắc " + name + " nhắn cho nick bot một tin để lần sau bot gửi được."
}

func driveFailedText(ev *Event, title, name string) string {
	why := "HS Studio chưa bật Google Drive"
	if ev.Drive != nil {
		if e := clean(rawText(ev.Drive.Error), 300); e != "" {
			why = "Google Drive báo lỗi: " + e
		} else if strings.TrimSpace(ev.Drive.Folder) != "" {
			why = "link thư mục không phải link Google Drive"
		}
	}
	return "⚠️ HS Studio: video «" + title + "» của " + name + " chưa lên được Google Drive (" + why + "). " +
		"Em đã gửi " + name + " link tải nội bộ, chỉ mở được trong mạng công ty và hết hạn sau 3 ngày."
}

func failedText(ev *Event) string {
	text := "⚠️ HS Studio dựng video lỗi: «" + videoTitle(ev) + "» của " + personLabel(ev.Person) + "."
	if e := cleanText(rawText(ev.Failure), 500); e != "" {
		text += "\n" + e
	}
	return text
}

// postKitText lays out HS Studio's posting suggestions so each part can be
// copied on its own. "" when there are none.
func postKitText(title string, kit *PostKit) string {
	if kit == nil {
		return ""
	}
	var parts []string
	if c := clean(kit.CoverTitle, 200); c != "" {
		parts = append(parts, "🖼 Tiêu đề bìa: "+c)
	}
	for _, p := range []struct {
		label string
		c     *Caption
	}{{"🎵 TikTok", kit.TikTok}, {"📘 Facebook", kit.Facebook}} {
		if s := captionText(p.c); s != "" {
			parts = append(parts, p.label+"\n"+s)
		}
	}
	if c := cleanText(kit.PinnedComment, 1000); c != "" {
		parts = append(parts, "📌 Bình luận ghim\n"+c)
	}
	if len(parts) == 0 {
		return ""
	}
	return "📝 Gợi ý đăng bài «" + title + "»\n\n" + strings.Join(parts, "\n\n")
}

func captionText(c *Caption) string {
	if c == nil {
		return ""
	}
	var tags []string
	for _, h := range c.Hashtags {
		h = strings.TrimPrefix(clean(h, 60), "#")
		if h == "" || strings.ContainsAny(h, " #") {
			continue
		}
		tags = append(tags, "#"+h)
		if len(tags) == 30 {
			break
		}
	}
	text := cleanText(c.Text, 2200)
	switch {
	case text == "" && len(tags) == 0:
		return ""
	case len(tags) == 0:
		return text
	case text == "":
		return strings.Join(tags, " ")
	}
	return text + "\n" + strings.Join(tags, " ")
}

func personLabel(p Person) string {
	for _, s := range []string{p.Name, p.Login, p.Code} {
		if c := clean(s, 60); c != "" {
			return c
		}
	}
	return "(không rõ người)"
}

// clean makes a value one line: control characters and runs of space become
// one space, and it is cut at max characters.
func clean(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			b.WriteRune(' ')
			continue
		}
		b.WriteRune(r)
	}
	return cut(strings.Join(strings.Fields(b.String()), " "), max)
}

// cleanText is clean for text that keeps its line breaks, such as a caption:
// at most one empty line in a row.
func cleanText(s string, max int) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, l := range lines {
		l = clean(l, 0)
		if l == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, l)
	}
	return cut(strings.TrimSpace(strings.Join(out, "\n")), max)
}

func cut(s string, max int) string {
	if max > 0 {
		if r := []rune(s); len(r) > max {
			return string(r[:max]) + "…"
		}
	}
	return s
}
