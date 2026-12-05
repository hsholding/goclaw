package tools

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

// AKGiaToolName is the customer-safe price tool for A&K Tower.
const AKGiaToolName = "ak_gia"

const (
	akGiaDefaultLimit = 5
	akGiaMaxLimit     = 10
	akGiaMaxAlts      = 3
	akGiaSheetMaxRows = 15

	akGiaStatusOpen = "đang mở bán"
	akGiaStatusHeld = "đã có khách giữ chỗ"
	akGiaPriceSoon  = "giá đang được chủ đầu tư cập nhật"
)

// akVietnam is the time zone every customer-facing time is written in.
// Vietnam has no daylight saving, so a fixed zone needs no tzdata.
var akVietnam = time.FixedZone("ICT", 7*3600)

// AKGiaTool answers price and availability questions about A&K Tower for
// customers — strangers writing to the Facebook fan page.
//
// It reads the same live cart as ak_cart (same base URL and key, see
// fetchAKCart) but it has no caller check, so it must only ever print what a
// customer may see: unit, tower, floor, type, areas, direction, view, list
// prices, the developer's fast-payment prices and a two-word status. Who holds
// a unit, which agent it is allocated to, internal status labels, links and
// unconfirmed (provisional) prices never leave this tool.
//
// Registration: give this tool ONLY to the Facebook sales agent. Khởi Tâm and
// other staff-facing agents keep ak_cart, which carries the internal lines.
type AKGiaTool struct {
	baseURL   string
	apiKey    string
	workspace string // fallback when the run has no workspace in its context
	client    *http.Client
	now       func() time.Time
}

// NewAKGiaTool returns the tool, or nil when the cart URL or key is missing.
// workspace is where exports/ (the price-sheet PNG) goes when the run's
// context carries none; it may be empty.
func NewAKGiaTool(baseURL, apiKey, workspace string) *AKGiaTool {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	apiKey = strings.TrimSpace(apiKey)
	if baseURL == "" || apiKey == "" {
		return nil
	}
	return &AKGiaTool{
		baseURL:   baseURL,
		apiKey:    apiKey,
		workspace: workspace,
		client:    &http.Client{Timeout: akCartTimeout},
		now:       time.Now,
	}
}

func (t *AKGiaTool) Name() string { return AKGiaToolName }

func (t *AKGiaTool) Description() string {
	return "Live list prices and availability of A&K Tower apartments, safe to quote to a customer. " +
		"Use it for \"căn A.07.02 giá bao nhiêu\", \"còn căn 2PN tháp Akira tầm 2,8 tỷ không\", \"gửi bảng giá\". " +
		"Call it every time a price or availability comes up: the cart changes by the minute, never quote from memory. " +
		"Set sheet=true when the customer wants a price list; the image is sent to them automatically."
}

func (t *AKGiaTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"unit": map[string]any{
				"type":        "string",
				"description": "One apartment code, e.g. \"A.07.02\" or \"A-07-02\" (tower.floor.unit). The other filters are then ignored.",
			},
			"bed": map[string]any{
				"type":        "string",
				"enum":        []string{"studio", "1pn+", "2pn", "3pn"},
				"description": "Apartment type.",
			},
			"tower": map[string]any{
				"type":        "string",
				"description": "\"A\" or \"Akira\"; \"B\" or \"Koki\".",
			},
			"min_price": map[string]any{
				"type":        "number",
				"description": "Lowest list price before VAT, in VND (2,8 tỷ = 2800000000).",
			},
			"max_price": map[string]any{
				"type":        "number",
				"description": "Highest list price before VAT, in VND.",
			},
			"limit": map[string]any{
				"type":        "number",
				"description": fmt.Sprintf("How many apartments to describe. Default %d, at most %d.", akGiaDefaultLimit, akGiaMaxLimit),
			},
			"sheet": map[string]any{
				"type":        "boolean",
				"description": fmt.Sprintf("Also send the customer a price-sheet image of the matching open apartments (at most %d rows).", akGiaSheetMaxRows),
			},
		},
	}
}

func (t *AKGiaTool) Execute(ctx context.Context, args map[string]any) *Result {
	unit := strings.TrimSpace(asString(args["unit"]))
	code := ""
	if unit != "" {
		code = normalizeAKCode(unit)
	}

	q := url.Values{}
	if code != "" {
		q.Set("all", "1") // a held unit is still an answer, and the open ones give alternatives
	} else {
		q.Set("status", "Available")
	}
	cart, errResult := fetchAKCart(ctx, t.client, t.baseURL, t.apiKey, q)
	if errResult != nil {
		return errResult
	}
	synced, hasSync, stale := akCartFreshness(cart, t.now())

	var b strings.Builder
	b.WriteString("A&K Tower — giá niêm yết từ giỏ hàng của chủ đầu tư.\n")

	var sheetRows []akCartUnit
	sheetNote := ""
	if code != "" {
		sheetRows, sheetNote = t.writeOneUnit(&b, cart.Units, code)
	} else {
		sheetRows, sheetNote = t.writeList(&b, cart.Units, args)
	}

	var media *bus.MediaFile
	if sheet, _ := args["sheet"].(bool); sheet {
		m, msg := t.makeSheet(ctx, sheetRows, synced, hasSync, stale, sheetNote)
		media = m
		b.WriteString("\n" + msg + "\n")
	}

	writeAKGiaFooter(&b, synced, hasSync, stale)

	if media == nil {
		return NewResult(b.String())
	}
	result := SilentResult(b.String())
	result.Media = []bus.MediaFile{*media}
	result.Deliverable = filepath.ToSlash(filepath.Join(exportExcelDir, media.Filename))
	return result
}

// writeOneUnit answers an exact code and returns what a price sheet would
// show: the unit itself when open, else the suggested alternatives.
func (t *AKGiaTool) writeOneUnit(b *strings.Builder, units []akCartUnit, code string) ([]akCartUnit, string) {
	var target *akCartUnit
	for i := range units {
		if normalizeAKCode(units[i].Code) == code {
			target = &units[i]
			break
		}
	}
	if target == nil {
		fmt.Fprintf(b, "\nKhông có căn mã %s trong dự án. Mã căn có dạng A.07.02 (tháp.tầng.căn); hỏi lại khách mã căn đúng.\n", code)
		return nil, ""
	}
	if akGiaOpen(target) {
		writeAKGiaUnit(b, target, true)
		return []akCartUnit{*target}, "Căn " + target.Code
	}

	// Not open: describe it without a price and offer the nearest open ones.
	writeAKGiaUnit(b, target, false)
	fmt.Fprintf(b, "Căn %s hiện không còn mở bán (%s). Do not quote its price.\n", target.Code, akGiaStatusHeld)
	alts := akGiaAlternatives(units, target)
	if len(alts) == 0 {
		fmt.Fprintf(b, "Hiện không còn căn %s nào đang mở bán có giá xác nhận. Offer to note the customer's phone number so a specialist calls when one opens.\n", akOrDash(target.BedLabel))
		return nil, ""
	}
	fmt.Fprintf(b, "\nCăn %s đang mở bán có giá gần nhất (gợi ý cho khách):\n", akOrDash(target.BedLabel))
	for i := range alts {
		writeAKGiaUnit(b, &alts[i], true)
	}
	return alts, "Gợi ý thay căn " + target.Code
}

// writeList answers a filtered search and returns the rows for a sheet.
func (t *AKGiaTool) writeList(b *strings.Builder, units []akCartUnit, args map[string]any) ([]akCartUnit, string) {
	matched := filterAKGiaUnits(units, args)
	limit := akGiaDefaultLimit
	if n, ok := akNumber(args["limit"]); ok && n >= 1 {
		limit = min(int(n), akGiaMaxLimit)
	}
	note := akGiaFilterNote(args)
	if len(matched) == 0 {
		b.WriteString("\nKhông có căn đang mở bán nào khớp yêu cầu. Say so, and offer to widen the search (another type, tower or price range) with another call.\n")
		return nil, note
	}
	fmt.Fprintf(b, "\nĐang mở bán khớp yêu cầu: %d căn", len(matched))
	shown := matched
	if len(shown) > limit {
		fmt.Fprintf(b, " (mô tả %d căn đầu, giá từ thấp đến cao)", limit)
		shown = shown[:limit]
	}
	b.WriteString("\n")
	for i := range shown {
		writeAKGiaUnit(b, &shown[i], true)
	}
	return matched, note
}

// filterAKGiaUnits keeps open units that match the customer's filters,
// cheapest first. A unit whose price is not confirmed stays in the list
// (without a number) unless a price range was asked for, since its price
// cannot be said to be inside one.
func filterAKGiaUnits(all []akCartUnit, args map[string]any) []akCartUnit {
	bed := akBedKey(asString(args["bed"]))
	tower := akTowerLetter(asString(args["tower"]))
	minPrice, hasMin := akNumber(args["min_price"])
	maxPrice, hasMax := akNumber(args["max_price"])

	out := make([]akCartUnit, 0, len(all))
	for _, u := range all {
		if !akGiaOpen(&u) {
			continue
		}
		if bed != "" && akBedKey(u.BedLabel) != bed {
			continue
		}
		if tower != "" && akUnitTower(&u) != tower {
			continue
		}
		if hasMin || hasMax {
			if u.PriceProvisional || u.Price.ExVat <= 0 {
				continue
			}
			if (hasMin && u.Price.ExVat < minPrice) || (hasMax && u.Price.ExVat > maxPrice) {
				continue
			}
		}
		out = append(out, u)
	}
	sortAKGiaByPrice(out)
	return out
}

// sortAKGiaByPrice orders by list price, units without a confirmed price last.
func sortAKGiaByPrice(units []akCartUnit) {
	sort.SliceStable(units, func(i, j int) bool {
		pi, pj := akGiaQuotable(&units[i]), akGiaQuotable(&units[j])
		if pi != pj {
			return pi
		}
		if pi && units[i].Price.ExVat != units[j].Price.ExVat {
			return units[i].Price.ExVat < units[j].Price.ExVat
		}
		return units[i].Code < units[j].Code
	})
}

// akGiaAlternatives picks up to three open units of the same type with a
// confirmed price, nearest to the target's list price (or, when the target
// has no usable price, nearest in area).
func akGiaAlternatives(all []akCartUnit, target *akCartUnit) []akCartUnit {
	bed := akBedKey(target.BedLabel)
	var cands []akCartUnit
	for _, u := range all {
		if !akGiaOpen(&u) || !akGiaQuotable(&u) || u.Code == target.Code {
			continue
		}
		if bed != "" && akBedKey(u.BedLabel) != bed {
			continue
		}
		cands = append(cands, u)
	}
	dist := func(u *akCartUnit) float64 {
		if target.Price.ExVat > 0 {
			return math.Abs(u.Price.ExVat - target.Price.ExVat)
		}
		return math.Abs(u.Area.GrossM2 - target.Area.GrossM2)
	}
	sort.SliceStable(cands, func(i, j int) bool {
		di, dj := dist(&cands[i]), dist(&cands[j])
		if di != dj {
			return di < dj
		}
		return cands[i].Price.ExVat < cands[j].Price.ExVat
	})
	if len(cands) > akGiaMaxAlts {
		cands = cands[:akGiaMaxAlts]
	}
	sortAKGiaByPrice(cands)
	return cands
}

func akGiaOpen(u *akCartUnit) bool { return u.Available && u.Present }

// akGiaQuotable reports whether the unit's list price may be said aloud.
func akGiaQuotable(u *akCartUnit) bool { return !u.PriceProvisional && u.Price.ExVat > 0 }

// writeAKGiaUnit prints one unit with customer-safe fields only. withPrice
// is false for a unit that is not open: its specs, never its price.
func writeAKGiaUnit(b *strings.Builder, u *akCartUnit, withPrice bool) {
	fmt.Fprintf(b, "\n- Căn %s · %s · tầng %s · %s", u.Code, akOrDash(u.TowerName), akOrDash(u.Floor), akOrDash(u.BedLabel))
	if u.Area.GrossM2 > 0 {
		fmt.Fprintf(b, " · %s m² tim tường", akDecimal(u.Area.GrossM2))
		if u.Area.NetM2 > 0 {
			fmt.Fprintf(b, " / %s m² thông thủy", akDecimal(u.Area.NetM2))
		}
	}
	if u.Direction != "" {
		fmt.Fprintf(b, " · hướng %s", u.Direction)
	}
	if u.View != "" {
		fmt.Fprintf(b, " · view %s", u.View)
	}
	b.WriteString("\n")
	if akGiaOpen(u) {
		b.WriteString("  Tình trạng: " + akGiaStatusOpen + "\n")
	} else {
		b.WriteString("  Tình trạng: " + akGiaStatusHeld + "\n")
	}
	if !withPrice {
		return
	}
	if !akGiaQuotable(u) {
		b.WriteString("  Giá: " + akGiaPriceSoon + " (no figure — do not guess one).\n")
		return
	}
	fmt.Fprintf(b, "  Giá niêm yết trước VAT: %s đ", akMoney(u.Price.ExVat))
	if u.Price.IncVat > 0 {
		fmt.Fprintf(b, " · gồm VAT: %s đ", akMoney(u.Price.IncVat))
	}
	if u.Price.PerM2ExVat > 0 {
		fmt.Fprintf(b, " · đơn giá %s đ/m² (trước VAT)", akMoney(u.Price.PerM2ExVat))
	}
	b.WriteString("\n")
	wrote := false
	for _, f := range u.Price.FastPayment {
		if f.PriceIncVat <= 0 {
			continue
		}
		if !wrote {
			b.WriteString("  Thanh toán nhanh (giá gồm VAT, sau chiết khấu của CĐT):")
			wrote = true
		} else {
			b.WriteString(";")
		}
		fmt.Fprintf(b, " %s −%s%% → %s đ", akOrDash(f.Label), akDecimal(f.DiscountPct), akMoney(f.PriceIncVat))
	}
	if wrote {
		b.WriteString("\n")
	}
}

func writeAKGiaFooter(b *strings.Builder, synced time.Time, hasSync, stale bool) {
	b.WriteString("\n---\nFor you, not to paste: these are the developer's list prices (\"giá niêm yết\") BEFORE HS Holding's own " +
		"discounts and policy deductions. Quote them as \"giá niêm yết\", and invite the customer to leave a phone number " +
		"so a specialist can send the exact price after discounts. ALWAYS pair a price with one or two easy ways to pay from your " +
		"knowledge, written gently — e.g. cọc 50 triệu và 0 đồng đến khi nhận nhà (gói 0 đồng, 25 suất), chỉ đóng 25% đến khi nhận nhà, " +
		"or 1%/tháng theo tiến độ (say roughly what 1% of this unit is) — so the customer sees what they pay now and monthly, not only the total.")
	if hasSync {
		fmt.Fprintf(b, " Tell them the data is as of %s.", synced.In(akVietnam).Format("15:04 ngày 02/01/2006"))
	}
	if stale {
		b.WriteString(" The data may be out of date (the developer's cart is closed or the last sync is old): " +
			"say the figures are for reference and must be confirmed by a specialist.")
	}
	b.WriteString("\n")
}

// makeSheet renders the price-sheet PNG into <workspace>/exports/ and returns
// it as media, with a line for the model either way.
func (t *AKGiaTool) makeSheet(ctx context.Context, units []akCartUnit, synced time.Time, hasSync, stale bool, note string) (*bus.MediaFile, string) {
	if IsDelegationArtifactRun(ctx) {
		return nil, "Price sheet not made: files are published only after a delegated run completes."
	}
	var rows []akCartUnit
	for _, u := range units {
		if akGiaOpen(&u) {
			rows = append(rows, u)
		}
	}
	if len(rows) == 0 {
		return nil, "Price sheet not made: no open apartment to put on it."
	}
	if len(rows) > akGiaSheetMaxRows {
		rows = rows[:akGiaSheetMaxRows]
	}
	workspace := ToolWorkspaceFromCtx(ctx)
	if workspace == "" {
		workspace = t.workspace
	}
	if workspace == "" {
		return nil, "Price sheet not made: no workspace to save it in. Answer in text."
	}
	dir := filepath.Join(workspace, exportExcelDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, "Price sheet not made: the exports folder could not be created. Answer in text."
	}
	stamp := t.now()
	if hasSync {
		stamp = synced
	}
	base := sanitizeExportFilename("bang-gia-ak-tower-" + stamp.In(akVietnam).Format("20060102-1504"))
	path, err := reserveExportPathExt(dir, base, ".png")
	if err != nil {
		return nil, "Price sheet not made: " + err.Error() + ". Answer in text."
	}
	if err := writeAKPriceSheet(path, akSheetInfo{rows: rows, synced: synced, hasSync: hasSync, stale: stale, note: note}); err != nil {
		_ = os.Remove(path)
		return nil, "Price sheet not made (rendering failed). Answer in text."
	}
	if dm := DeliveredMediaFromCtx(ctx); dm != nil {
		dm.Mark(path)
	}
	media := &bus.MediaFile{Path: path, Filename: filepath.Base(path), MimeType: "image/png", Caption: "Bảng giá tham khảo A&K Tower"}
	return media, fmt.Sprintf("Price sheet image (%d apartment(s)) will be sent to the customer automatically — do NOT send it again; "+
		"just mention it in your reply.", len(rows))
}

func akGiaFilterNote(args map[string]any) string {
	var parts []string
	switch akTowerLetter(asString(args["tower"])) {
	case "A":
		parts = append(parts, "Tháp Akira")
	case "B":
		parts = append(parts, "Tháp Koki")
	}
	if bed := strings.TrimSpace(asString(args["bed"])); bed != "" {
		parts = append(parts, akBedDisplay(bed))
	}
	minPrice, hasMin := akNumber(args["min_price"])
	maxPrice, hasMax := akNumber(args["max_price"])
	switch {
	case hasMin && hasMax:
		parts = append(parts, fmt.Sprintf("%s – %s tỷ", akBillions(minPrice), akBillions(maxPrice)))
	case hasMin:
		parts = append(parts, "từ "+akBillions(minPrice)+" tỷ")
	case hasMax:
		parts = append(parts, "đến "+akBillions(maxPrice)+" tỷ")
	}
	return strings.Join(parts, " · ")
}

func akBillions(v float64) string {
	return akDecimal(math.Round(v/1e7) / 100)
}

var (
	akCodeSplit   = regexp.MustCompile(`^([A-Z])[\s._/-]*(\d{1,2})[\s._/-]+(\d{1,2})$`)
	akCodeCompact = regexp.MustCompile(`^([A-Z])(\d{2})(\d{2})$`)
)

// normalizeAKCode turns "a-7-2", "A 07 02", "A0702" into "A.07.02". Anything
// else is upper-cased with separators turned into dots.
func normalizeAKCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	for _, re := range []*regexp.Regexp{akCodeSplit, akCodeCompact} {
		if m := re.FindStringSubmatch(s); m != nil {
			floor, _ := strconv.Atoi(m[2])
			unit, _ := strconv.Atoi(m[3])
			return fmt.Sprintf("%s.%02d.%02d", m[1], floor, unit)
		}
	}
	return strings.Map(func(r rune) rune {
		switch r {
		case '-', '_', '/', ' ':
			return '.'
		}
		return r
	}, s)
}

// akBedKey compares types loosely: "1PN+" = "1pn +", "Studio" = "studio".
func akBedKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

func akBedDisplay(s string) string {
	if k := akBedKey(s); k == "studio" {
		return "Studio"
	}
	return strings.ToUpper(akBedKey(s))
}

// akTowerLetter maps "A"/"Akira" to "A" and "B"/"Koki" to "B".
func akTowerLetter(s string) string {
	k := strings.ToLower(strings.TrimSpace(s))
	switch {
	case k == "":
		return ""
	case k == "a" || strings.Contains(k, "akira") || k == "tháp a":
		return "A"
	case k == "b" || strings.Contains(k, "koki") || k == "tháp b":
		return "B"
	}
	return strings.ToUpper(k) // unknown tower: matches nothing
}

func akUnitTower(u *akCartUnit) string {
	if c := normalizeAKCode(u.Code); c != "" {
		return c[:1]
	}
	return akTowerLetter(u.TowerName)
}
