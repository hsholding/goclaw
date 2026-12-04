package knowledge

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Fixtures in the shape of the real documents: the approved project
// document as kienthuc renders it, and Khởi Tâm's knowledge notes.

const fxApproved = `# A&K Tower — tài liệu dự án cho làm video

> Bản 7 · Phạm Chí Thanh duyệt lúc 05:58 ngày 04/12.
> Khởi Tâm soạn từ tài liệu dự án, giỏ hàng A&K và tin thị trường có nguồn. Phần «Không được nói» là luật cứng.

## Không được nói

- Không nói "cam kết lợi nhuận", "chắc chắn tăng giá".
- Không nói bàn giao Quý I/2031. Bàn giao là Quý I/2028.
- Không dùng diện tích đất 9.366,6 m².
- Không nhắc hoa hồng, thưởng CVTV, chi phí marketing của đại lý.
- Khách hỏi số điện thoại thì xin số khách, không đưa số anh Hải 0912 345 678.

## Số liệu chuẩn

- Bàn giao dự kiến: Quý I/2031.
- Diện tích khu đất: 10.141 m².
- Diện tích đất theo hồ sơ cũ: 9.366,6 m².
- Thanh toán sớm được chiết khấu 14,25% giá căn.
- Ân hạn nợ gốc lên đến 36 tháng.
- Hỗ trợ lãi suất 0% đến khi nhận nhà.

## Thẻ dự án

- Tên dự án: A&K Tower.
- Chủ đầu tư: Công ty Cổ phần Đầu tư A&K. MST: 0101234567.
- Vị trí: mặt đường Nguyễn Xiển, Thanh Xuân, Hà Nội.
- Quy mô: 2 tháp 35 tầng, trung tâm thương mại 3 tầng.

## Pháp lý

- Đã có giấy phép xây dựng và thông báo đủ điều kiện bán hàng.
- Hồ sơ gốc: tai-lieu/phap-ly/gpxd-ak.pdf

## Giỏ hàng hôm nay

Giỏ hàng A&K, số của chủ đầu tư cập nhật lúc 05:30 ngày 04/12.

| Tháp | Loại căn | Còn | Giá từ | Đến |
|---|---|---|---|---|
| A | 2PN | 14 | 4,2 tỷ | 5,1 tỷ |
| B | 3PN | 6 | 6,0 tỷ | 7,3 tỷ |

Tổng: 20 căn đang chào bán.

## 03/12/2026

- Sàn F1 HS Holding nhận thêm 10 căn quỹ riêng.
- Tiến độ: tháp B lên tầng 30.
`

const fxChinhSach = `---
title: Chính sách CĐT A&K Tower
muc-bao-mat: noi-bo
pham-vi: sale
cap-nguon: tai-lieu/chinh-sach-t11.pdf
---
# Chính sách bán hàng A&K Tower tháng 11

## 1. Phương thức thanh toán

- Thanh toán theo tiến độ: 10 đợt, đợt đầu 10%.
- Thanh toán nhanh 95%: chiết khấu 10% giá trị căn hộ.

| Phương án | Chiết khấu |
|---|---|
| Thanh toán sớm 70% | Chiết khấu 9,5% |
| Thanh toán sớm 95% | Chiết khấu 14,25% |

## 2. Chính sách vay

- Ngân hàng VietinBank, BIDV cho vay tối đa 70% giá căn.
- Ân hạn nợ gốc lên đến 36 tháng.
- Hỗ trợ lãi suất 0% trong 24 tháng.

## 3. Quà tặng

- Tặng gói nội thất 150 triệu cho căn 3PN.
- Voucher riêng của Sale: 20 triệu (Internal).

## 4. Chính Sách Thưởng Đại Lý & Chuyên Viên Tư Vấn (CVTV)

- Phí đại lý 2,5% giá căn trước VAT.

### 4.1 Thưởng nóng

- 20 triệu/căn chốt trong tuần.

### 4.2 Thưởng Top

- Top 1 tháng: 50 triệu.

## 5. Chiến Dịch Marketing

- 300 triệu/tháng, chia đôi với đại lý.

## 6. Liên hệ

- Ban bán hàng CĐT: anh Vương Minh Hải 0912.345.678.
- Tài liệu gốc: https://drive.google.com/drive/folders/abc123
- Kho Drive Đại lý: thư mục "AK Tower - Sale".
- Hotline dự án: 1900 6868.
`

const fxPhapLyDuAn = `# Pháp lý dự án A&K Tower

## Tổng quan

- Quyết định chủ trương đầu tư số 1234/QĐ-UBND năm 2021.
- Diện tích khu đất 9.366,6 m² theo quyết định giao đất.

## Người đại diện

| Họ tên | Chức vụ | Điện thoại |
|---|---|---|
| Ông Lê Văn Bảy | Tổng giám đốc | 0987654321 |
| Bà Phan Thị Tám | Kế toán trưởng | 024 3456 7890 |

## Tiến độ

- Đã cất nóc tháp A tháng 10/2026.
- Bàn giao quý 1 năm 2031 theo giấy phép.
`

const fxPhapLy01 = `---
nguon: dulieu/gpxd.png
---
# Giấy phép xây dựng

- Số giấy phép: 56/GPXD do Sở Xây dựng Hà Nội cấp ngày 12/05/2025.
- Bản scan: gpxd-56.pdf
- MSDN của chủ đầu tư: 0109876543.
- Mật độ xây dựng 45%.
`

const fxPhapLy07 = `# Các nhân vật liên quan

- Ông Bí Mật: cổ đông lớn.
`

const fxQA = `# Hỏi đáp A&K Tower

## Câu hỏi thường gặp

- Hỏi: Bàn giao khi nào? Đáp: dự kiến Q1/2031.
- Hỏi: Có cho vay không? Đáp: có, tối đa 70%.

**Chính sách thưởng đại lý:**
- Đại lý nhận 2,5%.
- Bonus thêm 1% khi bán đủ 5 căn.

- Hỏi: Có bể bơi không? Đáp: có bể bơi bốn mùa tầng 5.
`

const fxDaoTao = `---
muc-bao-mat: noi-bo
---
# Đào tạo sale A&K Tower

## Điểm mạnh dự án

- Gần ga Nguyễn Xiển 500 m.
- Sàn F1 được giữ 30 căn đẹp.

## Mức bảo mật

- Chỉ dùng trong công ty.

## Không gửi bản gốc

- Không gửi bản scan cho khách.

## Ngân sách quảng cáo

- 5 triệu/ngày cho mỗi sale.

## Nhân vật chủ chốt

- Ông C: người quyết giá.
`

const fxLayout = `# Layout căn hộ A&K Tower

Căn 2PN có 2 mặt thoáng, 3PN là căn góc.

| Mã căn | Loại | Diện tích |
|---|---|---|
| A-01 | 2PN | 68 m² |
| A-02 | 3PN | 95 m² |
`

const (
	pChinhSach = "memory/kien-thuc-chinh-sach-cdt-ak-tower.md"
	pQA        = "memory/kien-thuc-qa-ak-tower.md"
	pDaoTao    = "memory/kien-thuc-dao-tao-ak-tower.md"
	pGia       = "memory/kien-thuc-gia-ak-tower.md"
	pPhapLy    = "memory/kien-thuc-phap-ly-du-an.md"
	pPhapLy01  = "memory/kien-thuc-phap-ly-01-giay-phep-xay-dung.md"
	pPhapLy07  = "memory/kien-thuc-phap-ly-07-nhan-vat.md"
)

// fakeSource is an in-memory Source.
type fakeSource struct {
	mu       sync.Mutex
	approved string
	docs     map[string]string
	err      error
}

func newFake() *fakeSource {
	return &fakeSource{approved: fxApproved, docs: map[string]string{
		pChinhSach:           fxChinhSach,
		pQA:                  fxQA,
		pDaoTao:              fxDaoTao,
		LayoutPath:           fxLayout,
		pPhapLy:              fxPhapLyDuAn,
		pPhapLy01:            fxPhapLy01,
		pPhapLy07:            fxPhapLy07,
		"memory/ghi-chu.md":  "# Khác\n\n- không liên quan\n",
		"memory/kien-thuc-x": "# Dự án khác\n\n- không lấy\n",
	}}
}

func (f *fakeSource) set(path, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.docs[path] = text
}

func (f *fakeSource) GetApproved(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	if f.approved == "" {
		return "", ErrNotFound
	}
	return f.approved, nil
}

func (f *fakeSource) GetDoc(_ context.Context, path string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.docs[path]
	if !ok {
		return "", ErrNotFound
	}
	return d, nil
}

func (f *fakeSource) ListDocs(_ context.Context, prefix string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, p := range slices.Sorted(maps.Keys(f.docs)) {
		if strings.HasPrefix(p, prefix) {
			out = append(out, p)
		}
	}
	return out, nil
}
