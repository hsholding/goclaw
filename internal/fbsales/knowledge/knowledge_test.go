package knowledge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func build(t *testing.T, src Source) Pack {
	t.Helper()
	p, err := Build(context.Background(), src)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return p
}

// body is the pack below the rules section.
func body(t *testing.T, md string) string {
	t.Helper()
	i := strings.Index(md, "\n# ")
	if i < 0 {
		t.Fatalf("no document title in pack:\n%s", md)
	}
	return md[i:]
}

func TestBuildStripsInternal(t *testing.T) {
	p := build(t, newFake())
	md := p.Markdown

	// Nowhere in the pack, rules included.
	for _, bad := range []string{
		"0912", "0987654321", "3456 7890", "0101234567", "0109876543",
		"Vương Minh Hải", "Trần Văn Hiếu", "Nguyễn Tiến Thành", "Hoàng Cao Tiến", "Lê Văn Bảy",
		"drive.google.com", "tai-lieu/", "dulieu/", "memory/", ".pdf", ".png",
		"muc-bao-mat", "pham-vi", "cap-nguon", "MST", "MSDN",
		"Kho Drive Đại lý", "Ông Bí Mật", "Ông C",
		"duyệt lúc", // the approval note above the first section
	} {
		if strings.Contains(md, bad) {
			t.Errorf("pack still contains %q", bad)
		}
	}
	// Nowhere below the rules section.
	b := body(t, md)
	for _, bad := range []string{
		"CVTV", "Chính Sách Thưởng", "Thưởng nóng", "Thưởng Top", "Phí đại lý", "Top 1 tháng",
		"Chiến Dịch Marketing", "300 triệu/tháng", "Ngân sách", "5 triệu/ngày",
		"Người đại diện", "Tổng giám đốc", "Voucher riêng", "Internal", "Sàn F1",
		"Mức bảo mật", "Không gửi bản gốc", "bản scan", "nhân vật", "Nhân vật",
		"thưởng đại lý", "Đại lý nhận 2,5%", "Bonus thêm 1%", "hoa hồng",
	} {
		if strings.Contains(b, bad) {
			t.Errorf("document part still contains %q", bad)
		}
	}
	// Ordinary facts survive.
	for _, good := range []string{
		"Ân hạn nợ gốc lên đến 36 tháng",
		"Hỗ trợ lãi suất 0% trong 24 tháng",
		"Tặng gói nội thất 150 triệu",
		"trung tâm thương mại 3 tầng",
		"Hotline dự án: 1900 6868.",
		"Gần ga Nguyễn Xiển 500 m.",
		"Có bể bơi không",
		"Mật độ xây dựng 45%.",
		"| A | 2PN | 14 | 4,2 tỷ | 5,1 tỷ |",
		"Tiến độ: tháp B lên tầng 30.",
		"## 1. Phương thức thanh toán",
		"## 6. Liên hệ",
	} {
		if !strings.Contains(md, good) {
			t.Errorf("pack lost %q", good)
		}
	}
	if slices.Contains(p.Sources, pPhapLy07) {
		t.Errorf("phap-ly-07 (people) must be left out, sources: %v", p.Sources)
	}
	if !slices.Contains(p.Notes, "thiếu tài liệu: "+pGia) {
		t.Errorf("missing price note not reported, notes: %v", p.Notes)
	}
}

func TestBuildRulesFirst(t *testing.T) {
	md := build(t, newFake()).Markdown
	if !strings.HasPrefix(md, RulesHeading+"\n\n") {
		t.Fatalf("pack must start with the rules:\n%.300s", md)
	}
	rules := md[:strings.Index(md, "\n# ")]
	// The rules keep what they forbid, facts unrewritten, but lose the phone.
	for _, want := range []string{"Không nói bàn giao Quý I/2031", "9.366,6", "thưởng CVTV", "cam kết lợi nhuận"} {
		if !strings.Contains(rules, want) {
			t.Errorf("rules lost %q:\n%s", want, rules)
		}
	}
	if strings.Contains(rules, "0912 345 678") || strings.Contains(rules, "anh Hải") {
		t.Errorf("rules still carry a phone line:\n%s", rules)
	}
	if strings.Count(md, "Không được nói") != 0 {
		t.Errorf("the original rules heading should be gone")
	}
}

func TestBuildOwnerFactsWin(t *testing.T) {
	p := build(t, newFake())
	b := body(t, p.Markdown)
	if strings.Contains(b, "2031") {
		t.Errorf("handover 2031 still in documents:\n%s", b)
	}
	if !strings.Contains(b, "Bàn giao dự kiến: Quý I/2028.") || !strings.Contains(b, "Đáp: dự kiến Quý I/2028.") {
		t.Errorf("handover not rewritten to Quý I/2028:\n%s", b)
	}
	if strings.Contains(b, "9.366") {
		t.Errorf("land area 9.366,6 still in documents")
	}
	if !strings.Contains(b, "Diện tích khu đất: 10.141 m².") {
		t.Errorf("land area 10.141 m² lost")
	}
	if n := strings.Count(b, FastPay); n != 1 {
		t.Errorf("fast-pay line appears %d times, want 1:\n%s", n, b)
	}
	for _, bad := range []string{"14,25% giá căn", "chiết khấu 10% giá trị căn hộ", "9,5%"} {
		if strings.Contains(b, bad) {
			t.Errorf("conflicting discount %q still in documents", bad)
		}
	}
	if !strings.Contains(b, "- "+FastPay) {
		t.Errorf("rewritten fast-pay line lost its list marker")
	}
}

func TestBuildOrderAndTitles(t *testing.T) {
	p := build(t, newFake())
	md := p.Markdown
	order := []string{
		RulesHeading,
		"# " + ApprovedTitle,
		"# Chính sách chủ đầu tư",
		"# Pháp lý dự án",
		"# Hỏi đáp thường gặp",
		"# Giấy phép xây dựng", // legal series, titled by its own heading
		"# Kiến thức dự án",
		"# Layout căn hộ",
	}
	last := -1
	for _, h := range order {
		i := strings.Index(md, h+"\n")
		if i < 0 {
			t.Fatalf("missing %q in:\n%s", h, md)
		}
		if i <= last {
			t.Errorf("%q out of order", h)
		}
		last = i
	}
	// The notes' own titles are replaced, not repeated.
	if strings.Contains(md, "# Chính sách bán hàng A&K Tower tháng 11") {
		t.Errorf("note title kept")
	}
	want := []string{ApprovedSource, pChinhSach, pPhapLy, pQA, pPhapLy01, pDaoTao, LayoutPath}
	if !slices.Equal(p.Sources, want) {
		t.Errorf("sources = %v, want %v", p.Sources, want)
	}
}

func TestBuildFrontMatterDropped(t *testing.T) {
	md := build(t, newFake()).Markdown
	for _, bad := range []string{"---\n", "title: Chính sách", "nguon:"} {
		if strings.Contains(md, bad) {
			t.Errorf("front matter left: %q", bad)
		}
	}
}

func TestBuildHashStable(t *testing.T) {
	src := newFake()
	a, b := build(t, src), build(t, src)
	if a.Hash == "" || a.Hash != b.Hash {
		t.Fatalf("hash not stable: %q vs %q", a.Hash, b.Hash)
	}
	src.set(pQA, fxQA+"\n- Hỏi: Có chỗ đỗ ô tô không? Đáp: có 3 tầng hầm.\n")
	if c := build(t, src); c.Hash == a.Hash {
		t.Errorf("hash did not change with the content")
	}
	// An internal-only edit changes nothing a customer sees.
	src = newFake()
	src.set(pChinhSach, fxChinhSach+"- Thưởng nóng thêm 5 triệu cho CVTV.\n")
	if d := build(t, src); d.Hash != a.Hash {
		t.Errorf("an internal-only line changed the hash")
	}
}

func TestBuildNoApproved(t *testing.T) {
	src := newFake()
	src.approved = ""
	if _, err := Build(context.Background(), src); !errors.Is(err, ErrNoApproved) {
		t.Fatalf("err = %v, want ErrNoApproved", err)
	}
	boom := errors.New("db down")
	src.err = boom
	if _, err := Build(context.Background(), src); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the store error", err)
	}
}

func TestBuildSizeCap(t *testing.T) {
	old := MaxChars
	MaxChars = 60_000 // the fixtures are sized for this cap
	t.Cleanup(func() { MaxChars = old })
	row := "| A-99 | 2PN | 68 m² | hướng Đông Nam, view hồ điều hòa, ban công rộng |\n"
	src := newFake()
	src.set(LayoutPath, fxLayout+strings.Repeat(row, 900))
	p := build(t, src)
	if n := len([]rune(p.Markdown)); n > MaxChars {
		t.Fatalf("pack is %d chars, cap %d", n, MaxChars)
	}
	if !slices.Contains(p.Notes, "quá giới hạn: bỏ các dòng bảng của "+LayoutPath) {
		t.Errorf("layout trim not noted: %v", p.Notes)
	}
	if !strings.Contains(p.Markdown, "Căn 2PN có 2 mặt thoáng") || strings.Contains(p.Markdown, "A-99") {
		t.Errorf("layout should keep its text and lose its rows")
	}
	if !slices.Contains(p.Sources, pChinhSach) {
		t.Errorf("policy dropped although trimming the layout was enough")
	}

	// Still over after the trim: notes go from the lowest priority up.
	src.set(pDaoTao, "# Đào tạo\n\n"+strings.Repeat("- Gần trường học, bệnh viện, siêu thị và công viên lớn.\n", 1500))
	p = build(t, src)
	if n := len([]rune(p.Markdown)); n > MaxChars {
		t.Fatalf("pack is %d chars, cap %d", n, MaxChars)
	}
	if slices.Contains(p.Sources, pDaoTao) || !slices.Contains(p.Notes, "quá giới hạn: bỏ "+pDaoTao) {
		t.Errorf("training note should be dropped: sources %v notes %v", p.Sources, p.Notes)
	}
	if !slices.Contains(p.Sources, pChinhSach) || !slices.Contains(p.Sources, ApprovedSource) {
		t.Errorf("policy and approved document must stay: %v", p.Sources)
	}
}
