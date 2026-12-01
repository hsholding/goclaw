package chatcmd

import "testing"

func TestParseRecognisesCommands(t *testing.T) {
	cases := []struct {
		in       string
		wantName string
		wantArgs string
	}{
		{"/model", CmdModel, ""},
		{"/MODEL", CmdModel, ""},
		{"  /model  ", CmdModel, ""},
		{"/model 2", CmdModel, "2"},
		{"/m 3", CmdModel, "3"},
		{"/swmodel 2", CmdSwModel, "2"},
		{"/sw 2", CmdSwModel, "2"},
		{"/help", CmdHelp, ""},
		{"/?", CmdHelp, ""},
		{"/lenh", CmdHelp, ""},
		{"/moi", CmdNew, ""},
		{"/reset", CmdNew, ""},
		{"/dung", CmdStop, ""},
		{"/stop", CmdStop, ""},
		{"/tinhtrang", CmdStatus, ""},
		{"/status", CmdStatus, ""},
		// Arguments keep their internal spacing but lose the outer padding.
		{"/swmodel   2  ", CmdSwModel, "2"},
	}
	for _, tc := range cases {
		name, args, ok := Parse(tc.in)
		if !ok {
			t.Errorf("Parse(%q): not recognised as a command", tc.in)
			continue
		}
		if name != tc.wantName || args != tc.wantArgs {
			t.Errorf("Parse(%q) = (%q, %q), want (%q, %q)", tc.in, name, args, tc.wantName, tc.wantArgs)
		}
	}
}

func TestParseLeavesOrdinaryMessagesAlone(t *testing.T) {
	// Each of these starts with "/" or looks command-like, but is a real
	// message. Treating one as a command would swallow it.
	notCommands := []string{
		"",
		"   ",
		"xin chào",
		"gửi anh file /Users/phamchithanh/baocao.pdf",
		"/Users/phamchithanh/baocao.pdf",
		"/usr/local/bin",
		"hẹn 10/11 nhé",
		"/10/11",
		"tỷ lệ 1/2",
		"/giá phòng bao nhiêu",           // non-ASCII word
		"/" + "abcdefghijklmnopqrstuvwx", // longer than maxNameLen
		"/",
		"// comment",
		"@Khởi Tâm xem giúp em file nhé",
		// A slash followed by a number is a date, a fraction or "24/7".
		"/7 thì chạy bằng j vậy",
		"/2024-01-01 09:00",
		"chạy 24/7 được không",
		// Parse never guesses where an @mention ends; the channel removes
		// mentions by the positions the platform reports. Guessing turned
		// this question into the command "/7".
		"@Khởi Tâm bot để chạy 24/7 thì chạy bằng j vậy",
		"@Khởi Tâm /model 2",
	}
	for _, in := range notCommands {
		if name, _, ok := Parse(in); ok {
			t.Errorf("Parse(%q) = %q, want: not a command", in, name)
		}
	}
}

func TestParseReportsUnknownCommands(t *testing.T) {
	// A well-formed command word that is not registered must come back as
	// Unknown so the gateway can say so — rather than reaching the model,
	// which would answer by inventing a command that does not exist.
	for _, in := range []string{"/batdau", "/deploy now", "/foo"} {
		name, args, ok := Parse(in)
		if !ok {
			t.Errorf("Parse(%q): want a command, got none", in)
			continue
		}
		if name != Unknown {
			t.Errorf("Parse(%q) = %q, want %q", in, name, Unknown)
		}
		if args == "" {
			t.Errorf("Parse(%q): want the typed word reported back as args", in)
		}
	}
}

func TestEveryCommandIsReachableByItsName(t *testing.T) {
	for _, c := range All() {
		if got, ok := Lookup(c.Name); !ok || got.Name != c.Name {
			t.Errorf("Lookup(%q) did not return its own command", c.Name)
		}
		for _, alias := range c.Aliases {
			got, ok := Lookup(alias)
			if !ok {
				t.Errorf("alias %q of /%s resolves to nothing", alias, c.Name)
				continue
			}
			if got.Name != c.Name {
				t.Errorf("alias %q resolves to /%s, want /%s", alias, got.Name, c.Name)
			}
		}
		if c.Usage == "" || c.DescKey == "" {
			t.Errorf("/%s is missing a usage line or a description key", c.Name)
		}
	}
}
