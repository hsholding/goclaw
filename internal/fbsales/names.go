package fbsales

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Customers are addressed the way a Vietnamese salesperson would: "anh
// Tuấn", "chị Lan" — family name dropped, given name kept, the right
// pronoun. Facebook does not give this page the customer's gender, so it is
// read from the name (Thị/Văn, common given names), and a customer who calls
// themself "anh" or "chị" overrides the guess.

var surnames = map[string]bool{}

func init() {
	for _, s := range strings.Fields("nguyễn trần lê phạm hoàng huỳnh phan vũ võ đặng bùi đỗ hồ ngô dương lý đinh trương lâm mai tạ lương đoàn cao châu hà tô quách thái kiều mạc la từ âu lưu triệu tăng thân diệp nghiêm khúc văn kim chu đào trịnh hứa lục doãn giang " +
		"ng nguyen tran le pham hoang huynh vu vo dang bui do ho ngo duong ly dinh truong lam ta luong doan chau trinh") {
		surnames[s] = true
	}
}

var femaleNames = setOf("lan hương huong mai linh trang ngọc ngoc hoa thảo thao yến yen nhung hằng hang thu vy hạnh hanh oanh trâm tram ánh nguyệt nguyet duyên duyen uyên uyen chi my nhi quyên quyen hà huyền huyen diệp diep loan liên lien thủy thuy xuân xuan ngân ngan thư thu2 hân han hồng hong thoa trinh tiên tien phượng phuong2 lụa nga như nhu dung2 hiền hien thương thuong vân van2 thanh2 diễm diem kiều kieu ly2 lệ le2 thùy giao châu2 trúc truc ngân2 hoài hoai khánh2 tuyết tuyet đào dao2 quỳnh quynh mến men ly")

var maleNames = setOf("tuấn tuan hùng hung dũng dung minh nam long phong khải khai thành thanh hiệp hiep huy hải hai sơn son tài tai thắng thang cường cuong quân quan đức duc bình binh khoa việt viet phúc phuc trung vinh nghĩa nghia toàn toan thịnh thinh kiệt kiet đạt dat tiến tien2 chương chuong triều trieu quốc quoc hiếu hieu lộc loc phát phat hưng hung2 cảnh canh định dinh2 lợi loi thái thai trí tri tùng tung vũ2 bảo bao hoàng2 nhân nhan thiện thien hậu hau sang lâm2 khang khoi khôi luân luan mạnh manh nhật nhat tân tan thuận thuan tín tin trường truong2 tuyến tuyen hào hao kha")

func setOf(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[strings.TrimRight(w, "0123456789")] = true
	}
	return m
}

var lettersOnly = regexp.MustCompile(`^[\p{L}]+$`)

// GuessName reads a Facebook display name. given is the name to call the
// customer by ("" when the display name does not look like a real name),
// gender is "nam", "nữ" or "".
func GuessName(full string) (given, gender string) {
	words := strings.Fields(norm.NFC.String(strings.TrimSpace(full)))
	if len(words) == 0 || len(words) > 5 {
		return "", ""
	}
	for _, w := range words {
		if !lettersOnly.MatchString(w) {
			return "", ""
		}
	}
	low := make([]string, len(words))
	for i, w := range words {
		low[i] = strings.ToLower(w)
	}
	// Vietnamese order puts the family name first and the given name last;
	// "Tuan Nguyen" / "Kim Thoa Le" put the family name last and the given
	// name just before it.
	idx := len(words) - 1
	western := len(words) > 1 && surnames[low[idx]]
	if western {
		idx = len(words) - 2
	}
	g := low[idx]
	if surnames[g] && len(words) > 1 && !femaleNames[g] && !maleNames[g] {
		return "", "" // only family names: not usable
	}
	// Middle names (between family and given name) settle gender outright.
	var middle []string
	if western {
		middle = low[:idx]
	} else if len(low) > 2 {
		middle = low[1:idx]
	}
	for _, w := range middle {
		switch w {
		case "thị", "thi":
			gender = "nữ"
		case "văn", "van":
			gender = "nam"
		}
	}
	if gender == "" {
		gender = genderOf(g)
	}
	if gender == "" {
		// An ambiguous given name ("Anh"): the other names may tell ("Lan Anh").
		family := 0
		if western {
			family = len(low) - 1
		}
		for i, w := range low {
			if i == idx || (i == family && surnames[w]) || surnames[w] && !femaleNames[w] && !maleNames[w] {
				continue
			}
			if gw := genderOf(w); gw != "" {
				if gender != "" && gender != gw {
					gender = ""
					break
				}
				gender = gw
			}
		}
	}
	// A display name with no family name and no name we know is likely a
	// nickname ("Yeu Thich Gai Dep", "Customer").
	known := false
	for _, w := range low {
		if surnames[w] || femaleNames[w] || maleNames[w] {
			known = true
		}
	}
	if !known {
		return "", ""
	}
	return titleCase(words[idx]), gender
}

func genderOf(w string) string {
	switch {
	case femaleNames[w] && !maleNames[w]:
		return "nữ"
	case maleNames[w] && !femaleNames[w]:
		return "nam"
	}
	return ""
}

func titleCase(w string) string {
	r := []rune(strings.ToLower(w))
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

var (
	selfFemale = regexp.MustCompile(`(?i)(^|[\s,.!?])(chị|chi)\s+(cần|muốn|hỏi|đang|có|ở|đi|làm|thấy|tìm|quan tâm|xem|mua|định|tính|nghĩ|không|chưa|là)\b|cho\s+chị\b|của\s+chị\b|chị\s+đây`)
	selfMale   = regexp.MustCompile(`(?i)(^|[\s,.!?])(anh)\s+(cần|muốn|hỏi|đang|có|ở|đi|làm|thấy|tìm|quan tâm|xem|mua|định|tính|nghĩ|không|chưa|là)\b|cho\s+anh\b|của\s+anh\b|anh\s+đây`)
)

// SelfGender reads how a customer refers to themself ("chị cần tư vấn",
// "cho anh xin giá"). "" when the message does not say.
func SelfGender(text string) string {
	t := norm.NFC.String(text)
	f, m := selfFemale.MatchString(t), selfMale.MatchString(t)
	switch {
	case f && !m:
		return "nữ"
	case m && !f:
		return "nam"
	}
	return ""
}

// CallName is how the bot addresses the customer: "anh Tuấn", "chị Lan",
// "anh/chị" when unsure.
func (c *Conversation) CallName() string {
	given := c.GivenName
	switch c.Gender {
	case "nam":
		if given != "" {
			return "anh " + given
		}
		return "anh"
	case "nữ":
		if given != "" {
			return "chị " + given
		}
		return "chị"
	}
	return "anh/chị"
}

// SetName records the customer's display name and what it tells about them,
// without overriding a gender the customer stated themself.
func (c *Conversation) SetName(full string) {
	if strings.TrimSpace(full) == "" {
		return
	}
	c.Name = full
	given, gender := GuessName(full)
	c.GivenName = given
	if c.GenderSource != "khách tự xưng" && gender != "" {
		c.Gender, c.GenderSource = gender, "tên"
	}
}

// fillName reads names saved before given name and gender were kept.
func (c *Conversation) fillName() {
	if c.Name != "" && c.GivenName == "" && c.Gender == "" {
		c.SetName(c.Name)
	}
}
