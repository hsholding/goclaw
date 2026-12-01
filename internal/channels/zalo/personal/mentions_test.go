package personal

import (
	"testing"
)

func roster(pairs ...string) []taggable {
	return uniqueTaggables(func(yield func(uid, name string)) {
		for i := 0; i+1 < len(pairs); i += 2 {
			yield(pairs[i], pairs[i+1])
		}
	})
}

// Seen live: the bot greeted "@Đoàn Minh Thư" in a group and Zalo showed
// plain text. A member's name after "@" is now a real tag, at the right
// characters, wherever it sits in the message.
func TestAMembersNameBecomesARealTag(t *testing.T) {
	names := roster("u-thu", "Đoàn Minh Thư", "u-loc", "Lộc Nguyễn _ CRM", "u-thanh", "Thành Phạm")
	text := "Dạ anh Thành kìa! 🦊\n\nEm chào bạn @Đoàn Minh Thư nha ✨ cùng hỗ trợ anh @Lộc Nguyễn _ CRM nhé!"
	got := findMentions(text, names)
	if len(got) != 2 || got[0].UID != "u-thu" || got[1].UID != "u-loc" {
		t.Fatalf("want Thư then Lộc tagged, got %+v", got)
	}
	// "Dạ anh Thành kìa! 🦊\n\nEm chào bạn " is 34 UTF-16 units (the fox
	// counts two); "@Đoàn Minh Thư" is 14.
	if got[0].Pos != 34 || got[0].Len != 14 {
		t.Errorf("Thư tagged at pos=%d len=%d, want 34/14", got[0].Pos, got[0].Len)
	}
	if got[1].Len != 17 {
		t.Errorf("Lộc's tag is %d long, want 17", got[1].Len)
	}
}

// A name is a whole name: "@Huy" inside "@Huyền" tags nobody, and the
// longest name that fits wins.
func TestATagNeedsTheWholeName(t *testing.T) {
	names := roster("u-huy", "Huy", "u-huyfull", "Huy Nguyễn")
	if got := findMentions("chào @Huyền nhé", names); len(got) != 0 {
		t.Errorf("Huy was tagged inside Huyền: %+v", got)
	}
	got := findMentions("@Huy Nguyễn ơi, và @Huy nữa", names)
	if len(got) != 2 || got[0].UID != "u-huyfull" || got[1].UID != "u-huy" {
		t.Errorf("want the longer name first then the short one: %+v", got)
	}
	if got := findMentions("email a@b.vn, không tag ai", names); len(got) != 0 {
		t.Errorf("an email address was tagged: %+v", got)
	}
}

// Two members sharing a name: neither is tagged by it. A member with two
// names is tagged by either.
func TestASharedNameTagsNobody(t *testing.T) {
	names := roster("u1", "Lan", "u2", "Lan", "u2", "Lan Trần", "u3", "Minh  Thư")
	if got := findMentions("@Lan ơi", names); len(got) != 0 {
		t.Errorf("a shared name tagged somebody: %+v", got)
	}
	if got := findMentions("@Lan Trần ơi", names); len(got) != 1 || got[0].UID != "u2" {
		t.Errorf("the unshared name did not tag: %+v", got)
	}
	// Extra spaces in a stored name do not stop it matching.
	if got := findMentions("@Minh Thư", names); len(got) != 1 || got[0].UID != "u3" {
		t.Errorf("a name with stray spaces did not tag: %+v", got)
	}
}
