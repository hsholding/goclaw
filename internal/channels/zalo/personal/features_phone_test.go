package personal

import "testing"

func TestParseFoundUser(t *testing.T) {
	for _, c := range []struct{ raw, id, name string }{
		{`{"uid":"123","display_name":"Ngoán","zalo_name":"N"}`, "123", "Ngoán"},
		{`{"uid":456,"zalo_name":"N"}`, "456", "N"},
		{`{"userId":"789"}`, "789", ""},
		{`{}`, "", ""},
		{`null`, "", ""},
	} {
		id, name, err := parseFoundUser([]byte(c.raw))
		if err != nil || id != c.id || name != c.name {
			t.Errorf("%s → %q %q %v", c.raw, id, name, err)
		}
	}
}
