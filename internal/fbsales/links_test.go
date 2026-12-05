package fbsales

import "testing"

func TestParseFBLink(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&business_id=1049509025861119&mailbox_id=310948635434048&selected_item_id=100006033552285&thread_type=FB_MESSAGE", "100006033552285", true},
		{"  https://www.facebook.com/100006033552285  ", "100006033552285", true},
		{"https://facebook.com/100006033552285/", "100006033552285", true},
		{"https://m.facebook.com/profile.php?id=100006033552285", "100006033552285", true},
		{"www.facebook.com/profile.php?id=100006033552285&sk=about", "100006033552285", true},
		{"http://WWW.Facebook.com/100006033552285", "100006033552285", true},
		// Rejected.
		{"", "", false},
		{"https://business.facebook.com/latest/inbox/all?asset_id=310948635434048", "", false},
		{"https://business.facebook.com/latest/inbox/all?selected_item_id=abc", "", false},
		{"https://www.facebook.com/some.username", "", false},
		{"https://evil.example.com/100006033552285", "", false},
		{"https://facebook.com.evil.com/100006033552285", "", false},
		{"https://www.facebook.com:8443/100006033552285", "", false},
		{"https://user@www.facebook.com/100006033552285", "", false},
		{"javascript:alert(1)", "", false},
		{"ftp://www.facebook.com/100006033552285", "", false},
		{"https://www.facebook.com/profile.php?id=12ab", "", false},
		{"https://www.facebook.com/100006033552285/posts/1", "", false},
	}
	for _, c := range cases {
		got, ok := ParseFBLink(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseFBLink(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestFBLinkURLs(t *testing.T) {
	inbox := "https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&mailbox_id=310948635434048&thread_type=FB_MESSAGE"
	if got := InboxURL("310948635434048"); got != inbox {
		t.Errorf("InboxURL = %s", got)
	}
	if got := ChatURL("310948635434048", "100006033552285"); got != inbox+"&selected_item_id=100006033552285" {
		t.Errorf("ChatURL = %s", got)
	}
	if got := ProfileURL("100006033552285"); got != "https://www.facebook.com/100006033552285" {
		t.Errorf("ProfileURL = %s", got)
	}
	if InboxURL("") != "" || ChatURL("p", "") != "" || ProfileURL("") != "" {
		t.Error("empty IDs must give empty links")
	}
	c := &Conversation{PageID: "310948635434048"}
	if OpenChatURL(c) != inbox {
		t.Errorf("OpenChatURL without id = %s", OpenChatURL(c))
	}
	c.FBUserID = "100006033552285"
	if OpenChatURL(c) != inbox {
		t.Errorf("an ID alone must not build a chat link (Business Suite opens another chat): %s", OpenChatURL(c))
	}
	c.FBLink = "facebook.com/100006033552285"
	if OpenChatURL(c) != inbox {
		t.Errorf("a profile link is not a chat link: %s", OpenChatURL(c))
	}
	c.FBLink = "https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&business_id=1049509025861119&mailbox_id=310948635434048&selected_item_id=100006033552285&thread_type=FB_MESSAGE"
	if OpenChatURL(c) != c.FBLink {
		t.Errorf("OpenChatURL with id = %s", OpenChatURL(c))
	}
}
