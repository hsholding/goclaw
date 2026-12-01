package personal

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// Until this file, "@Đoàn Minh Thư" in a reply was six letters and an at
// sign: the model wrote a name, Zalo showed text, and nobody was notified.
// A tag on Zalo is a span of the message tied to an account, so the channel
// has to say which characters belong to which member. This file does that
// for every message sent to a group.

// rosterFor is how long a group's member list is reused. People join and
// leave rarely; a reply should not wait on a roster call each time.
const rosterFor = 10 * time.Minute

// taggable is one name a member can be tagged by.
type taggable struct {
	name string // as it may appear after "@"
	uid  string
}

type cachedRoster struct {
	names []taggable // longest name first
	until time.Time
}

// groupTaggables returns the names members of a group can be tagged by.
//
// A member is known by up to three names: the one the group shows, their
// Zalo name, and — for an account linked to somebody in the directory — the
// directory name the model is shown as "[From: …]". Each must lead to
// exactly one account: a name two members share tags neither, because a tag
// on the wrong person is worse than a name left as text.
func (c *Channel) groupTaggables(ctx context.Context, chatID string) []taggable {
	now := time.Now()
	if v, ok := c.rosters.Load(chatID); ok {
		if hit, ok := v.(cachedRoster); ok && now.Before(hit.until) {
			return hit.names
		}
	}
	sess := c.session()
	if sess == nil {
		return nil
	}
	detail, err := protocol.FetchGroupMembers(ctx, sess, chatID)
	if err != nil {
		// No roster, no tags: the message still goes out as written.
		slog.Debug("zalo_personal: no roster for tagging", "chat_id", chatID, "error", err)
		return nil
	}
	type named struct{ uid, name string }
	var all []named
	for _, m := range detail.Members {
		if m.UserID == "" || m.UserID == sess.UID {
			continue // the bot does not tag itself
		}
		all = append(all, named{m.UserID, m.DisplayName}, named{m.UserID, m.ZaloName})
		if v, ok := c.speakerNames.Load(m.UserID); ok {
			if sp, ok := v.(cachedSpeaker); ok {
				all = append(all, named{m.UserID, sp.name})
			}
		}
	}
	names := uniqueTaggables(func(yield func(uid, name string)) {
		for _, n := range all {
			yield(n.uid, n.name)
		}
	})
	c.rosters.Store(chatID, cachedRoster{names: names, until: now.Add(rosterFor)})
	return names
}

// uniqueTaggables keeps the names that lead to exactly one account, longest
// first so "Nguyễn Mỹ Huy" is tried before "Nguyễn Mỹ".
func uniqueTaggables(each func(yield func(uid, name string))) []taggable {
	owner := map[string]string{}
	each(func(uid, name string) {
		name = norm.NFC.String(strings.Join(strings.Fields(name), " "))
		if name == "" || uid == "" {
			return
		}
		switch prev, seen := owner[name]; {
		case !seen:
			owner[name] = uid
		case prev != uid:
			owner[name] = "" // shared: tags nobody
		}
	})
	out := make([]taggable, 0, len(owner))
	for name, uid := range owner {
		if uid != "" {
			out = append(out, taggable{name: name, uid: uid})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].name) != len(out[j].name) {
			return len(out[i].name) > len(out[j].name)
		}
		return out[i].name < out[j].name
	})
	return out
}

// findMentions turns each "@Name" in text that names a member into a tag.
// The name must be followed by something that is not a letter or a digit, so
// "@Huy" does not tag Huy inside "@Huyền". Offsets are UTF-16 code units,
// as Zalo clients count them.
func findMentions(text string, names []taggable) []protocol.OutMention {
	if len(names) == 0 || !strings.Contains(text, "@") {
		return nil
	}
	var out []protocol.OutMention
	for i := 0; i < len(text); {
		at := strings.IndexByte(text[i:], '@')
		if at < 0 {
			break
		}
		at += i
		rest := text[at+1:]
		matched := 0
		for _, n := range names {
			if !strings.HasPrefix(rest, n.name) {
				continue
			}
			if after, _ := utf8.DecodeRuneInString(rest[len(n.name):]); unicode.IsLetter(after) || unicode.IsDigit(after) {
				continue
			}
			out = append(out, protocol.OutMention{
				UID: n.uid,
				Pos: len(utf16.Encode([]rune(text[:at]))),
				Len: len(utf16.Encode([]rune("@" + n.name))),
			})
			matched = 1 + len(n.name)
			break
		}
		if matched == 0 {
			matched = 1
		}
		i = at + matched
	}
	return out
}

// mentionsFor is every tag to attach to text bound for a group: the one a
// feature planned for this message, and any member the text names.
func (c *Channel) mentionsFor(ctx context.Context, chatID string, threadType protocol.ThreadType, text string) []protocol.OutMention {
	if threadType != protocol.ThreadTypeGroup {
		return nil
	}
	planned := c.takeMention(chatID, text)
	// The roster is only worth fetching for a message that could tag
	// somebody at all.
	if !strings.Contains(text, "@") {
		return planned
	}
	found := findMentions(text, c.groupTaggables(ctx, chatID))
	taken := map[int]bool{}
	for _, m := range planned {
		taken[m.Pos] = true
	}
	for _, m := range found {
		if !taken[m.Pos] {
			planned = append(planned, m)
		}
	}
	return planned
}
