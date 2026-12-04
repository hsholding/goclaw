package knowledge

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestStripFrontMatter(t *testing.T) {
	cases := []struct{ in, want string }{
		{"---\nmuc-bao-mat: noi-bo\n---\n# T\n", "# T\n"},
		{"\n---\na: b\n...\nbody", "body"},
		{"# T\n---\nnot front matter\n", "# T\n---\nnot front matter\n"},
		{"---\nunclosed\n# T", "---\nunclosed\n# T"},
	}
	for _, c := range cases {
		if got := stripFrontMatter(c.in); got != c.want {
			t.Errorf("stripFrontMatter(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDropHeading(t *testing.T) {
	drop := []string{
		"4. Chính Sách Thưởng Đại Lý & Chuyên Viên Tư Vấn (CVTV)",
		"Thưởng doanh số quý IV",
		"Thưởng nóng",
		"5. Chiến Dịch Marketing",
		"Ngân sách quảng cáo",
		"Người đại diện",
		"Các nhân vật liên quan",
		"Không gửi bản gốc",
		"Mức bảo mật",
		"Hoa hồng",
		"Thông tin nội bộ",
		"CVTV cần biết",
	}
	keep := []string{
		"Trung tâm thương mại",
		"Chính sách thương mại", // "thương", not "thưởng"
		"Chính sách vay",
		"Quà tặng",
		"Pháp lý",
		"1. Phương thức thanh toán",
	}
	for _, h := range drop {
		if !dropHeading(h) {
			t.Errorf("heading %q should drop its section", h)
		}
	}
	for _, h := range keep {
		if dropHeading(h) {
			t.Errorf("heading %q should stay", h)
		}
	}
}

func TestDropLine(t *testing.T) {
	drop := []string{
		"- CVTV nhận 1,5%.",
		"- Thưởng đại lý 2% doanh số.",
		"- Thưởng nóng 20 triệu/căn.",
		"- Thưởng Top 3 tháng: 30 triệu.",
		"- Hỗ trợ Marketing cho đại lý 50%.",
		"- Chi phí marketing tính vào giá.",
		"- Voucher riêng của Sale: 20 triệu.",
		"- Ghi chú Internal: không gửi khách.",
		"- Sàn F1 được giữ 30 căn.",
		"- Liên hệ anh Long 0912 345 678.",
		"- Hotline: 0987.654.321",
		"- Gọi +84 912 345 678",
		"- Văn phòng: 024 3456 7890",
		"- Vương Minh Hải phụ trách.",
		"- Trần Văn Hiếu ký hợp đồng.",
		"- Nguyễn Tiến Thành duyệt.",
		"- Hoàng Cao Tiến là chủ tịch.",
		"- MST: 0101234567",
		"- MSDN 0109876543",
		"- Mã số thuế: 0101234567",
		"- Kho Drive Đại lý: thư mục AK.",
		"- Xem https://drive.google.com/file/d/abc/view",
		"- Nguồn: tai-lieu/chinh-sach.pdf",
		"- Nguồn: dulieu/bang-gia",
		"- Xem memory/kien-thuc-gia-ak-tower.md",
		"- Bảng giá gốc: bang-gia-t11.pdf",
		"- Ảnh mặt bằng: mat-bang-a.png",
		"muc-bao-mat: noi-bo",
		"pham-vi: sale",
		"cap-nguon: CĐT",
		"- Đại lý được hoa hồng 2,5%.",
	}
	keep := []string{
		"- Ân hạn nợ gốc lên đến 36 tháng",
		"- Hotline dự án: 1900 6868.",
		"- Giá từ 4,2 tỷ đến 5,1 tỷ (2.150.000.000 đ/căn nhỏ nhất).",
		"- Ngày 12/05/2025 cấp giấy phép.",
		"- Trung tâm thương mại 3 tầng.",
		"- HS Holding là đại lý F1 của dự án.",
		"- Phạm vi dự án gồm 2 tháp.",
		"- Tặng gói nội thất 150 triệu.",
	}
	for _, l := range drop {
		if !dropLine(l) {
			t.Errorf("line %q should be dropped", l)
		}
	}
	for _, l := range keep {
		if dropLine(l) {
			t.Errorf("line %q should stay", l)
		}
	}
	// Decomposed (NFD) text is caught after normalise.
	if !dropLine(normalise(norm.NFD.String("- Thưởng đại lý 2%."))) {
		t.Errorf("NFD text slipped through")
	}
}

func TestFixFacts(t *testing.T) {
	x := &fixer{}
	run := func(l string) []string { return x.fix(l) }
	cases := []struct {
		in   string
		want []string
	}{
		{"- Bàn giao: Quý I/2031.", []string{"- Bàn giao: Quý I/2028."}},
		{"Bàn giao quý 1 năm 2031", []string{"Bàn giao Quý I/2028"}},
		{"Dự kiến Q1/2031", []string{"Dự kiến Quý I/2028"}},
		{"- Bàn giao cuối năm 2031.", nil},
		{"- Diện tích đất 9.366,6 m².", nil},
		{"- Diện tích khu đất 10.141 m².", []string{"- Diện tích khu đất 10.141 m²."}},
		{"- Thanh toán sớm chiết khấu 14,25% giá căn.", []string{"- " + FastPay}},
		{"- Thanh toán nhanh 95% được giảm 10%.", nil},                                               // written once only
		{"- Thanh toán sớm 30% khi ký hợp đồng.", []string{"- Thanh toán sớm 30% khi ký hợp đồng."}}, // no discount word
		{"- Ân hạn nợ gốc lên đến 36 tháng", []string{"- Ân hạn nợ gốc lên đến 36 tháng"}},
		{"- Năm 2031 mở tuyến metro số 2.", []string{"- Năm 2031 mở tuyến metro số 2."}}, // not about handover
	}
	for _, c := range cases {
		if got := run(c.in); !slices.Equal(got, c.want) {
			t.Errorf("fix(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFixFastPayInTable(t *testing.T) {
	doc := "| Phương án | Chiết khấu |\n|---|---|\n| Thanh toán sớm 95% | Chiết khấu 14,25% |\n\nSau bảng."
	got := clean(doc, &fixer{})
	if strings.Contains(got, "|") {
		t.Errorf("table should be gone:\n%s", got)
	}
	if !strings.Contains(got, FastPay) || !strings.Contains(got, "Sau bảng.") {
		t.Errorf("fast-pay line not written after the table:\n%s", got)
	}
	// Canonical phrasing is kept as is.
	x := &fixer{}
	if got := x.fix("- " + FastPay); !slices.Equal(got, []string{"- " + FastPay}) {
		t.Errorf("canonical line changed: %q", got)
	}
}

func TestCleanSections(t *testing.T) {
	doc := `## Giữ

- a

## 4. Chính Sách Thưởng Đại Lý & Chuyên Viên Tư Vấn (CVTV)

- tiền

### 4.1 Con

- tiền nữa

## Sau

- b

**Thưởng doanh số cho sale:**
- 1%
- 2%

- c
`
	got := clean(doc, &fixer{})
	want := "## Giữ\n\n- a\n\n## Sau\n\n- b\n\n- c"
	if got != want {
		t.Errorf("clean =\n%s\nwant\n%s", got, want)
	}
}

func TestTidyDropsEmpty(t *testing.T) {
	in := []string{"## A", "", "### A1", "", "## B", "- x", "", "| h | h |", "|---|---|", "", "## C", ""}
	if got, want := tidy(in), "## B\n- x"; got != want {
		t.Errorf("tidy = %q, want %q", got, want)
	}
}
