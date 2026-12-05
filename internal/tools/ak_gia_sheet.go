package tools

import (
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"
)

// The price sheet is drawn in pure Go (image + golang.org/x/image/font/
// opentype), so it needs no system fonts or binaries in the container.
// Be Vietnam Pro (SIL OFL 1.1, see fonts/OFL.txt) is embedded because the Go
// fonts and the Alpine image have no Vietnamese glyphs.

//go:embed fonts/BeVietnamPro-Regular.ttf
var akFontRegularTTF []byte

//go:embed fonts/BeVietnamPro-Bold.ttf
var akFontBoldTTF []byte

const (
	akSheetWidth    = 1080
	akSheetMargin   = 40
	akSheetBandH    = 190 // title band
	akSheetGap      = 30
	akSheetHeadH    = 64 // table header row
	akSheetRowH     = 62
	akSheetFootLine = 40
	akSheetTitle    = "BẢNG GIÁ THAM KHẢO A&K TOWER"
	akSheetFoot1    = "Giá niêm yết của CĐT, chưa trừ ưu đãi. Liên hệ chuyên viên để nhận giá chính xác."
	akSheetFoot2    = "Thanh toán nhẹ: cọc 50 triệu, 0 đồng đến khi nhận nhà* · hoặc 25% đến khi nhận nhà* · hoặc 1%/tháng theo tiến độ."
	akSheetFoot3    = "* Giới hạn 25 suất, cần đủ điều kiện vay. Nhận nhà dự kiến Quý I/2028."
)

// akSheetHeight is the image height for n rows.
func akSheetHeight(n int) int {
	return akSheetBandH + akSheetGap + akSheetHeadH + n*akSheetRowH + akSheetGap + 3*akSheetFootLine + akSheetGap
}

type akSheetCol struct {
	title string
	width int
	right bool
}

// Columns fill the 1000 px between the margins.
var akSheetCols = []akSheetCol{
	{"Căn", 135, false},
	{"Loại", 115, false},
	{"DT (m²)", 120, true},
	{"Hướng", 160, false},
	{"Giá trước VAT", 235, true},
	{"Giá gồm VAT", 235, true},
}

var (
	akFontsOnce sync.Once
	akFontReg   *opentype.Font
	akFontBold  *opentype.Font
	akFontsErr  error
)

// akSheetFace makes a new face per render: a parsed font is safe to share,
// a face (it carries a glyph buffer) is not.
func akSheetFace(bold bool, size float64) (font.Face, error) {
	akFontsOnce.Do(func() {
		if akFontReg, akFontsErr = opentype.Parse(akFontRegularTTF); akFontsErr != nil {
			return
		}
		akFontBold, akFontsErr = opentype.Parse(akFontBoldTTF)
	})
	if akFontsErr != nil {
		return nil, akFontsErr
	}
	src := akFontReg
	if bold {
		src = akFontBold
	}
	return opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
}

type akSheetInfo struct {
	rows    []akCartUnit
	synced  time.Time
	hasSync bool
	stale   bool
	note    string // filter summary, e.g. "Tháp Akira · 2PN"
}

var (
	akInk       = color.RGBA{0x1A, 0x1A, 0x1A, 0xFF}
	akMuted     = color.RGBA{0x55, 0x5F, 0x5A, 0xFF}
	akBand      = color.RGBA{0x0B, 0x3D, 0x2E, 0xFF}
	akBandText  = color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}
	akBandSoft  = color.RGBA{0xC9, 0xE0, 0xD6, 0xFF}
	akHeadFill  = color.RGBA{0xDD, 0xEB, 0xE4, 0xFF}
	akZebra     = color.RGBA{0xF5, 0xF8, 0xF6, 0xFF}
	akRule      = color.RGBA{0xD5, 0xDD, 0xD9, 0xFF}
	akPriceText = color.RGBA{0x0B, 0x3D, 0x2E, 0xFF}
)

// renderAKPriceSheet draws the sheet; the caller has already kept only open
// units and capped the rows.
func renderAKPriceSheet(info akSheetInfo) (_ *image.RGBA, err error) {
	var faces []font.Face
	defer func() {
		for _, f := range faces {
			_ = f.Close()
		}
	}()
	face := func(bold bool, size float64) font.Face {
		if err != nil {
			return nil
		}
		var f font.Face
		if f, err = akSheetFace(bold, size); err == nil {
			faces = append(faces, f)
		}
		return f
	}
	title, sub, small := face(true, 42), face(false, 26), face(false, 24)
	head, cell, cellBold := face(true, 24), face(false, 26), face(true, 26)
	if err != nil {
		return nil, err
	}

	h := akSheetHeight(len(info.rows))
	img := image.NewRGBA(image.Rect(0, 0, akSheetWidth, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	fill := func(x0, y0, x1, y1 int, c color.Color) {
		draw.Draw(img, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}

	// Title band.
	fill(0, 0, akSheetWidth, akSheetBandH, akBand)
	akText(img, title, akSheetTitle, akSheetMargin, 80, akSheetWidth-2*akSheetMargin, false, akBandText)
	when := "Dữ liệu giỏ hàng: chưa rõ thời điểm"
	if info.hasSync {
		when = "Dữ liệu giỏ hàng lúc " + info.synced.In(akVietnam).Format("15:04 ngày 02/01/2006")
	}
	if info.stale {
		when += " (cần xác nhận lại)"
	}
	akText(img, sub, when, akSheetMargin, 126, akSheetWidth-2*akSheetMargin, false, akBandSoft)
	if info.note != "" {
		akText(img, small, info.note, akSheetMargin, 164, akSheetWidth-2*akSheetMargin, false, akBandSoft)
	}

	// Table header.
	y := akSheetBandH + akSheetGap
	fill(akSheetMargin, y, akSheetWidth-akSheetMargin, y+akSheetHeadH, akHeadFill)
	x := akSheetMargin
	for _, c := range akSheetCols {
		akText(img, head, c.title, x+10, y+41, c.width-20, c.right, akInk)
		x += c.width
	}
	y += akSheetHeadH

	// Rows.
	for i := range info.rows {
		u := &info.rows[i]
		if i%2 == 1 {
			fill(akSheetMargin, y, akSheetWidth-akSheetMargin, y+akSheetRowH, akZebra)
		}
		fill(akSheetMargin, y+akSheetRowH-1, akSheetWidth-akSheetMargin, y+akSheetRowH, akRule)
		exVat, incVat := "Đang cập nhật", "Đang cập nhật"
		if akGiaQuotable(u) {
			exVat = akMoney(u.Price.ExVat)
			incVat = "—"
			if u.Price.IncVat > 0 {
				incVat = akMoney(u.Price.IncVat)
			}
		}
		area := "—"
		if u.Area.GrossM2 > 0 {
			area = akDecimal(u.Area.GrossM2)
		}
		cells := []string{u.Code, akOrDash(u.BedLabel), area, akOrDash(u.Direction), exVat, incVat}
		x := akSheetMargin
		for j, c := range akSheetCols {
			face, ink := cell, akInk
			switch j {
			case 0:
				face = cellBold
			case 5:
				face, ink = cellBold, akPriceText
			}
			akText(img, face, cells[j], x+10, y+40, c.width-20, c.right, ink)
			x += c.width
		}
		y += akSheetRowH
	}

	// Footer.
	y += akSheetGap
	akText(img, sub, akSheetFoot1, akSheetMargin, y+28, akSheetWidth-2*akSheetMargin, false, akMuted)
	akText(img, sub, akSheetFoot2, akSheetMargin, y+28+akSheetFootLine, akSheetWidth-2*akSheetMargin, false, akInk)
	akText(img, sub, akSheetFoot3, akSheetMargin, y+28+2*akSheetFootLine, akSheetWidth-2*akSheetMargin, false, akMuted)
	return img, nil
}

// akText draws s with its baseline at y inside a box maxW wide starting at x,
// right-aligned when asked, cut with "…" when it does not fit. Text is NFC
// so Vietnamese tone marks use the font's precomposed glyphs.
func akText(dst draw.Image, face font.Face, s string, x, y, maxW int, right bool, c color.Color) {
	s = norm.NFC.String(s)
	limit := fixed.I(maxW)
	if font.MeasureString(face, s) > limit {
		r := []rune(s)
		for len(r) > 0 && font.MeasureString(face, string(r)+"…") > limit {
			r = r[:len(r)-1]
		}
		s = string(r) + "…"
	}
	dot := fixed.P(x, y)
	if right {
		dot.X = fixed.I(x+maxW) - font.MeasureString(face, s)
	}
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: face, Dot: dot}
	d.DrawString(s)
}

// writeAKPriceSheet renders the sheet into path (already reserved).
func writeAKPriceSheet(path string, info akSheetInfo) error {
	img, err := renderAKPriceSheet(info)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
