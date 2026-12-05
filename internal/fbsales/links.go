package fbsales

import (
	"net/url"
	"regexp"
	"strings"
)

// Meta never gives the page a customer's real Facebook user ID (only the
// page-scoped PSID), yet Business Suite opens a conversation only by that ID.
// So staff paste the conversation's Business Suite link (or the customer's
// profile link) once; ParseFBLink takes the ID from it and from then on
// everyone gets a direct chat link. Until then they get the page inbox and
// search by the customer's name.

var fbUserIDRe = regexp.MustCompile(`^[0-9]{5,20}$`)

// fbLinkHosts are the only hosts a pasted link may come from.
var fbLinkHosts = map[string]bool{
	"business.facebook.com": true,
	"www.facebook.com":      true,
	"facebook.com":          true,
	"m.facebook.com":        true,
}

// ParseFBLink reads the customer's real Facebook user ID from a pasted link:
// the selected_item_id of a Business Suite inbox link, or the ID in a profile
// link (facebook.com/<id> or facebook.com/profile.php?id=<id>). Anything else
// is rejected, so no arbitrary URL is ever stored.
func ParseFBLink(s string) (userID string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 2048 {
		return "", false
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return "", false
	}
	if !fbLinkHosts[strings.ToLower(u.Hostname())] || u.Port() != "" {
		return "", false
	}
	q := u.Query()
	if id := q.Get("selected_item_id"); fbUserIDRe.MatchString(id) {
		return id, true
	}
	path := strings.Trim(u.Path, "/")
	switch {
	case fbUserIDRe.MatchString(path):
		return path, true
	case path == "profile.php" && fbUserIDRe.MatchString(q.Get("id")):
		return q.Get("id"), true
	}
	return "", false
}

// InboxURL is the page's Messenger inbox in Business Suite, or "" without a
// page ID.
func InboxURL(pageID string) string {
	if pageID == "" {
		return ""
	}
	p := url.QueryEscape(pageID)
	return "https://business.facebook.com/latest/inbox/all?asset_id=" + p + "&mailbox_id=" + p + "&thread_type=FB_MESSAGE"
}

// ChatURL opens the conversation with one customer in Business Suite, or ""
// when either ID is missing.
func ChatURL(pageID, userID string) string {
	if pageID == "" || userID == "" {
		return ""
	}
	return InboxURL(pageID) + "&selected_item_id=" + url.QueryEscape(userID)
}

// ProfileURL is the customer's Facebook profile, or "" without an ID.
func ProfileURL(userID string) string {
	if userID == "" {
		return ""
	}
	return "https://www.facebook.com/" + url.PathEscape(userID)
}

// ChatLink is the link staff pasted, when it opens one conversation in
// Business Suite. Business Suite drops a selected_item_id it was not handed
// itself and opens the newest chat instead (owner tested 05/12), so a link
// rebuilt from the ID does not work; only the pasted one does.
func (c *Conversation) ChatLink() string {
	s := strings.TrimSpace(c.FBLink)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || strings.ToLower(u.Hostname()) != "business.facebook.com" {
		return ""
	}
	if _, ok := ParseFBLink(s); !ok || !fbUserIDRe.MatchString(u.Query().Get("selected_item_id")) {
		return ""
	}
	u.Scheme = "https"
	return u.String()
}

// OpenChatURL is the best link to a customer's conversation: the pasted
// chat link when there is one, else the page inbox.
func OpenChatURL(c *Conversation) string {
	if u := c.ChatLink(); u != "" {
		return u
	}
	return InboxURL(c.PageID)
}
