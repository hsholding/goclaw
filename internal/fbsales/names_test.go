package fbsales

import "testing"

func TestGuessName(t *testing.T) {
	cases := []struct{ full, given, gender string }{
		{"Nguyễn Thanh Tuấn", "Tuấn", "nam"},
		{"Trần Thị Mỹ", "Mỹ", "nữ"},
		{"Nguyễn Văn Phương", "Phương", "nam"},
		{"Tuan Nguyen", "Tuan", "nam"},
		{"Nguyệt Phạm", "Nguyệt", "nữ"},
		{"Lan Anh", "Anh", "nữ"},
		{"Hoàng Đức", "Đức", "nam"},
		{"Yeu Thich Gai Dep", "", ""},
		{"Customer", "", ""},
		{"Socola Trần", "Socola", ""},
		{"Kim Thoa Le", "Thoa", "nữ"},
		{"Le Phuc", "Phuc", "nam"},
		{"Thu Van Tran", "Van", "nữ"},
		{"Hoàng Anh", "Anh", ""},
		{"Tri Ng", "Tri", "nam"},
		{"Vũ Ngọc Anh", "Anh", "nữ"},
	}
	for _, c := range cases {
		g, s := GuessName(c.full)
		if g != c.given || s != c.gender {
			t.Errorf("GuessName(%q) = %q, %q; want %q, %q", c.full, g, s, c.given, c.gender)
		}
	}
}

func TestSelfGenderOverridesTheName(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "x"}
	c.SetName("Lan Anh")
	c.SetName("Quang Minh Hà")
	if c.CallName() != "anh Minh" {
		t.Fatalf("from the name: %q", c.CallName())
	}
	c.SetName("Lan Anh")
	r.OnCustomer(c, "Chị cần tư vấn căn 2PN", at("2026-12-05 09:00"))
	if c.Gender != "nữ" || c.CallName() != "chị Anh" || c.GenderSource != "khách tự xưng" {
		t.Fatalf("after 'chị cần': %q %q", c.Gender, c.CallName())
	}
	c.SetName("Lan Anh") // a later name refresh keeps what the customer said
	if c.Gender != "nữ" || c.CustomerMsgs != 1 {
		t.Fatalf("kept: %q msgs=%d", c.Gender, c.CustomerMsgs)
	}
}
