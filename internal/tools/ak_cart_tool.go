package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// AKCartToolName is the tool that reads the A&K Tower sales cart.
const AKCartToolName = "ak_cart"

const (
	akCartDefaultLimit = 6
	akCartMaxLimit     = 20
	akCartMaxBody      = 4 << 20
	akCartTimeout      = 15 * time.Second
	// akCartStaleAfter is how old the upstream sync may be before the answer
	// carries a warning that the figures may have moved.
	akCartStaleAfter = 30 * time.Minute
)

// AKCartTool reads the live A&K Tower cart (units, status, prices) for sales
// staff.
//
// The API key lives in the gateway's environment and is attached here; the
// model never sees it, and there is no parameter that could carry one. The
// cart is company data, so only a verified internal person gets an answer.
type AKCartTool struct {
	baseURL string
	apiKey  string
	client  *http.Client
	now     func() time.Time
}

// NewAKCartTool returns the tool, or nil when either setting is missing.
func NewAKCartTool(baseURL, apiKey string) *AKCartTool {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	apiKey = strings.TrimSpace(apiKey)
	if baseURL == "" || apiKey == "" {
		return nil
	}
	return &AKCartTool{
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  &http.Client{Timeout: akCartTimeout},
		now:     time.Now,
	}
}

func (t *AKCartTool) Name() string { return AKCartToolName }

func (t *AKCartTool) Description() string {
	return "The live sales cart of the A&K Tower project: which apartments are still open for sale, " +
		"their type, area, direction, list price and the developer's fast-payment prices. " +
		"Use it for \"còn căn nào\", \"căn A.08.05 giá bao nhiêu\", \"gợi ý căn 2PN tháp A tầm 2,8 tỷ\". " +
		"Call it every time: the cart changes by the minute, never answer prices or availability from memory."
}

func (t *AKCartTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"code": map[string]any{
				"type":        "string",
				"description": "One apartment by its code, e.g. \"A.08.05\" (tower.floor.unit). Returns it whatever its status; the other filters are ignored.",
			},
			"status": map[string]any{
				"type":        "string",
				"enum":        []string{"available", "any"},
				"description": "available (default): only apartments that can be offered. any: every apartment on the cart, with its status.",
			},
			"tower": map[string]any{
				"type":        "string",
				"enum":        []string{"A", "B"},
				"description": "A = Akira, B = Koki.",
			},
			"bed": map[string]any{
				"type":        "string",
				"description": "Apartment type label exactly as the cart names it: Studio, 1PN, 1PN+, 2PN, 3PN…",
			},
			"min_price": map[string]any{
				"type":        "number",
				"description": "Lowest list price before VAT, in VND (2.8 tỷ = 2800000000).",
			},
			"max_price": map[string]any{
				"type":        "number",
				"description": "Highest list price before VAT, in VND.",
			},
			"direction": map[string]any{
				"type":        "string",
				"description": "Direction the apartment faces, e.g. \"Đông Nam\".",
			},
			"min_floor": map[string]any{"type": "number", "description": "Lowest floor."},
			"max_floor": map[string]any{"type": "number", "description": "Highest floor."},
			"sort": map[string]any{
				"type":        "string",
				"enum":        []string{"price", "price_per_m2", "floor", "area"},
				"description": "Ascending. Default price.",
			},
			"limit": map[string]any{
				"type":        "number",
				"description": fmt.Sprintf("How many apartments to list. Default %d, at most %d. The total matching is always reported.", akCartDefaultLimit, akCartMaxLimit),
			},
		},
	}
}

type akCartResponse struct {
	Project  string `json:"project"`
	SyncedAt string `json:"syncedAt"`
	Source   struct {
		OK     bool `json:"ok"`
		Closed bool `json:"closed"`
	} `json:"source"`
	Summary struct {
		Present  int            `json:"present"`
		ByStatus map[string]int `json:"byStatus"`
		Towers   []struct {
			Name      string `json:"name"`
			Available int    `json:"available"`
			Total     int    `json:"total"`
		} `json:"towers"`
	} `json:"summary"`
	Units []akCartUnit `json:"units"`
}

type akCartUnit struct {
	Code        string `json:"code"`
	TowerName   string `json:"towerName"`
	Floor       string `json:"floor"`
	Status      string `json:"status"`
	StatusLabel string `json:"statusLabel"`
	Available   bool   `json:"available"`
	Present     bool   `json:"present"`
	BedLabel    string `json:"bedLabel"`
	Area        struct {
		GrossM2 float64 `json:"grossM2"`
		NetM2   float64 `json:"netM2"`
	} `json:"area"`
	Direction string `json:"direction"`
	View      string `json:"view"`
	Price     struct {
		ExVat       float64 `json:"exVat"`
		IncVat      float64 `json:"incVat"`
		PerM2ExVat  float64 `json:"perM2ExVat"`
		FastPayment []struct {
			Label       string  `json:"label"`
			DiscountPct float64 `json:"discountPct"`
			PriceIncVat float64 `json:"priceIncVat"`
		} `json:"fastPayment"`
	} `json:"price"`
	PriceProvisional bool   `json:"priceProvisional"`
	Holder           string `json:"holder"`
	AllocatedAgent   string `json:"allocatedAgent"`
	Link             string `json:"link"`
}

func (t *AKCartTool) Execute(ctx context.Context, args map[string]any) *Result {
	// Who is asking comes from the verified sender, never from the message.
	caller := store.VerifiedPersonFromContext(ctx)
	if caller == nil || caller.UserID == "" {
		return ErrorResult("this run has no verified sender; the A&K cart is only read for a person the system recognises")
	}
	if !caller.Internal() {
		slog.Warn("security.ak_cart.external_person_refused", "person", caller.UserID, "group", caller.ExternalGroup)
		return ErrorResult("the A&K cart is only for people inside the company, and this person is filed as external. " +
			"Tell them plainly that you cannot look this up for them; do not retry.")
	}

	code := strings.ToUpper(strings.TrimSpace(asString(args["code"])))
	anyStatus := code != "" || strings.EqualFold(strings.TrimSpace(asString(args["status"])), "any")

	q := url.Values{}
	if code != "" {
		q.Set("all", "1") // a unit that has left the cart is still an answer
	} else {
		if !anyStatus {
			q.Set("status", "Available")
		}
		if tower := strings.ToUpper(strings.TrimSpace(asString(args["tower"]))); tower != "" {
			q.Set("tower", tower)
		}
		if bed := strings.TrimSpace(asString(args["bed"])); bed != "" {
			q.Set("bed", bed)
		}
	}

	cart, errResult := t.fetch(ctx, q)
	if errResult != nil {
		return errResult
	}

	var b strings.Builder
	t.writeHeader(&b, cart)

	if code != "" {
		for i := range cart.Units {
			if strings.EqualFold(cart.Units[i].Code, code) {
				writeAKUnit(&b, &cart.Units[i], true)
				b.WriteString(akCartFooter)
				return NewResult(b.String())
			}
		}
		return NewResult(b.String() + "\nNo apartment with code " + code + " exists in this project. " +
			"Codes look like A.08.05 (tower.floor.unit); ask which one they mean.")
	}

	units, provisional := filterAKUnits(cart.Units, args, anyStatus)
	sortAKUnits(units, asString(args["sort"]))

	limit := akCartDefaultLimit
	if n, ok := akNumber(args["limit"]); ok && n >= 1 {
		limit = min(int(n), akCartMaxLimit)
	}
	fmt.Fprintf(&b, "\nMatching: %d", len(units))
	if len(units) > limit {
		fmt.Fprintf(&b, " (showing the first %d; narrow the filters or raise limit for more)", limit)
		units = units[:limit]
	}
	b.WriteString("\n")
	if provisional > 0 {
		fmt.Fprintf(&b, "Left out: %d apartment(s) whose price is waiting for the admin to confirm.\n", provisional)
	}
	if len(units) == 0 {
		b.WriteString("Nothing matches. Say so, and offer the nearest alternative only after widening the filters with another call.\n")
		return NewResult(b.String())
	}
	for i := range units {
		writeAKUnit(&b, &units[i], anyStatus)
	}
	b.WriteString(akCartFooter)
	return NewResult(b.String())
}

const akCartFooter = "\nPrices are the developer's list prices and do NOT include the company's own discount. " +
	"Quote the before-VAT price and say so. \"Internal\" lines are for staff only — never pass them to a customer.\n"

func (t *AKCartTool) fetch(ctx context.Context, q url.Values) (*akCartResponse, *Result) {
	return fetchAKCart(ctx, t.client, t.baseURL, t.apiKey, q)
}

// fetchAKCart reads GET <base>/api/v1/cart with the gateway's key. It is
// shared by ak_cart (staff) and ak_gia (customers); the error results are
// written for the model and never carry the key.
func fetchAKCart(ctx context.Context, client *http.Client, baseURL, apiKey string, q url.Values) (*akCartResponse, *Result) {
	endpoint := baseURL + "/api/v1/cart"
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, ErrorResult("ak_cart: could not build the request")
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		// The error text can carry the URL but never the key (it is a header).
		slog.Warn("ak_cart: request failed", "error", err)
		return nil, ErrorResult("the A&K cart did not answer just now. Say the figures cannot be checked at the moment; do not quote from memory.")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, akCartMaxBody+1))
	if err != nil || len(body) > akCartMaxBody {
		return nil, ErrorResult("the A&K cart sent an answer that could not be read. Say the figures cannot be checked at the moment.")
	}
	if resp.StatusCode != http.StatusOK {
		slog.Warn("ak_cart: unexpected status", "status", resp.StatusCode)
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, ErrorResult("the A&K cart refused the gateway's key. This is a set-up problem: tell the person the admin has to check the key; do not retry.")
		case http.StatusServiceUnavailable, http.StatusNotFound:
			return nil, ErrorResult("the A&K cart API is not switched on at the server. Tell the person the admin has to enable it; do not retry.")
		}
		return nil, ErrorResult(fmt.Sprintf("the A&K cart answered with an error (HTTP %d). Say the figures cannot be checked at the moment.", resp.StatusCode))
	}
	var cart akCartResponse
	if err := json.Unmarshal(body, &cart); err != nil {
		return nil, ErrorResult("the A&K cart sent an answer that could not be read. Say the figures cannot be checked at the moment.")
	}
	return &cart, nil
}

func (t *AKCartTool) writeHeader(b *strings.Builder, cart *akCartResponse) {
	project := cart.Project
	if project == "" {
		project = "A&K TOWER"
	}
	fmt.Fprintf(b, "%s — live cart.", project)
	synced, hasSync, stale := akCartFreshness(cart, t.now())
	if hasSync {
		fmt.Fprintf(b, " Data from the developer's CRM as of %s.", synced.In(time.Local).Format("15:04 02/01/2006"))
	}
	if stale {
		b.WriteString("\nWARNING: this data may be out of date (the developer's cart is closed or the last sync is old). " +
			"Say so, and that it must be confirmed before closing a deal.")
	}
	fmt.Fprintf(b, "\nOn the cart: %d apartments", cart.Summary.Present)
	if n, ok := cart.Summary.ByStatus["Available"]; ok {
		fmt.Fprintf(b, ", %d open for sale", n)
	}
	for _, tw := range cart.Summary.Towers {
		fmt.Fprintf(b, "; %s %d/%d open", tw.Name, tw.Available, tw.Total)
	}
	b.WriteString(".\n")
}

// akCartFreshness reads when the cart was last synced and whether its
// figures may have moved: the developer's cart is closed or unreachable, the
// sync time is missing, or it is older than akCartStaleAfter.
func akCartFreshness(cart *akCartResponse, now time.Time) (synced time.Time, hasSync, stale bool) {
	stale = cart.Source.Closed || !cart.Source.OK
	synced, err := time.Parse(time.RFC3339, cart.SyncedAt)
	if err != nil {
		return time.Time{}, false, true
	}
	if now.Sub(synced) > akCartStaleAfter {
		stale = true
	}
	return synced, true, stale
}

// filterAKUnits applies the filters the API does not have. Unless every
// status was asked for, only offerable apartments with a confirmed price
// pass; the second value counts those dropped for a provisional price.
func filterAKUnits(all []akCartUnit, args map[string]any, anyStatus bool) ([]akCartUnit, int) {
	minPrice, hasMin := akNumber(args["min_price"])
	maxPrice, hasMax := akNumber(args["max_price"])
	minFloor, hasMinFloor := akNumber(args["min_floor"])
	maxFloor, hasMaxFloor := akNumber(args["max_floor"])
	direction := strings.ToLower(strings.TrimSpace(asString(args["direction"])))

	out := make([]akCartUnit, 0, len(all))
	provisional := 0
	for _, u := range all {
		if !anyStatus && !u.Available {
			continue
		}
		if hasMin && u.Price.ExVat < minPrice {
			continue
		}
		if hasMax && (u.Price.ExVat > maxPrice || u.Price.ExVat == 0) {
			continue
		}
		if direction != "" && !strings.Contains(strings.ToLower(u.Direction), direction) {
			continue
		}
		if hasMinFloor || hasMaxFloor {
			floor, err := strconv.Atoi(strings.TrimSpace(u.Floor))
			if err != nil {
				continue
			}
			if (hasMinFloor && float64(floor) < minFloor) || (hasMaxFloor && float64(floor) > maxFloor) {
				continue
			}
		}
		if !anyStatus && u.PriceProvisional {
			provisional++
			continue
		}
		out = append(out, u)
	}
	return out, provisional
}

func sortAKUnits(units []akCartUnit, by string) {
	key := func(u *akCartUnit) float64 {
		switch strings.ToLower(strings.TrimSpace(by)) {
		case "price_per_m2":
			return u.Price.PerM2ExVat
		case "floor":
			f, _ := strconv.Atoi(strings.TrimSpace(u.Floor))
			return float64(f)
		case "area":
			return u.Area.GrossM2
		}
		return u.Price.ExVat
	}
	sort.SliceStable(units, func(i, j int) bool {
		a, b := key(&units[i]), key(&units[j])
		if a != b {
			return a < b
		}
		return units[i].Code < units[j].Code
	})
}

func writeAKUnit(b *strings.Builder, u *akCartUnit, withStatus bool) {
	fmt.Fprintf(b, "\n- %s · %s · %s · floor %s", u.Code, akOrDash(u.BedLabel), akOrDash(u.TowerName), akOrDash(u.Floor))
	if u.Area.GrossM2 > 0 {
		fmt.Fprintf(b, " · %s m² gross", akDecimal(u.Area.GrossM2))
		if u.Area.NetM2 > 0 {
			fmt.Fprintf(b, " / %s m² net", akDecimal(u.Area.NetM2))
		}
	}
	if u.Direction != "" {
		fmt.Fprintf(b, " · faces %s", u.Direction)
	}
	if u.View != "" {
		fmt.Fprintf(b, " · view %s", u.View)
	}
	b.WriteString("\n")
	if withStatus {
		switch {
		case !u.Present:
			b.WriteString("  Status: no longer on the cart (withdrawn by the developer) — cannot be offered\n")
		case u.Available:
			fmt.Fprintf(b, "  Status: %s — can be offered\n", akOrDash(u.StatusLabel))
		default:
			fmt.Fprintf(b, "  Status: %s — CANNOT be offered\n", akOrDash(u.StatusLabel))
		}
	}
	if u.Price.ExVat > 0 {
		fmt.Fprintf(b, "  Price before VAT: %s đ", akMoney(u.Price.ExVat))
		if u.Price.IncVat > 0 {
			fmt.Fprintf(b, " · with VAT: %s đ", akMoney(u.Price.IncVat))
		}
		if u.Price.PerM2ExVat > 0 {
			fmt.Fprintf(b, " · %s đ/m² before VAT", akMoney(u.Price.PerM2ExVat))
		}
		b.WriteString("\n")
	}
	if u.PriceProvisional {
		b.WriteString("  PRICE NOT CONFIRMED: the developer is updating it. Do not quote it; say it will be confirmed with the admin.\n")
	}
	if len(u.Price.FastPayment) > 0 {
		b.WriteString("  Fast payment (with VAT, after the developer's discount):")
		for i, f := range u.Price.FastPayment {
			if i > 0 {
				b.WriteString(";")
			}
			fmt.Fprintf(b, " %s −%s%% → %s đ", f.Label, akDecimal(f.DiscountPct), akMoney(f.PriceIncVat))
		}
		b.WriteString("\n")
	}
	if u.Holder != "" || u.AllocatedAgent != "" {
		b.WriteString("  Internal:")
		if u.Holder != "" {
			fmt.Fprintf(b, " held by %s.", u.Holder)
		}
		if u.AllocatedAgent != "" {
			fmt.Fprintf(b, " allocated to %s.", u.AllocatedAgent)
		}
		b.WriteString("\n")
	}
	if u.Link != "" {
		fmt.Fprintf(b, "  Link: %s\n", u.Link)
	}
}

func akOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// akMoney writes whole đồng with dots between thousands, the way prices are
// written in Vietnamese.
func akMoney(v float64) string {
	s := strconv.FormatInt(int64(v+0.5), 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// akDecimal writes a short decimal with a comma, e.g. 46,5.
func akDecimal(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', -1, 64), ".", ",", 1)
}

// akNumber reads a number the model may have sent as a number or as digits
// in a string.
func akNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

// OpenUnits lists the apartments open for sale, with only what the HS Studio
// document may show: tower, type and list price. Who holds a unit, which
// agent it is allocated to and the internal price lines stay out.
func (t *AKCartTool) OpenUnits(ctx context.Context) ([]kienthuc.Unit, time.Time, error) {
	cart, errResult := t.fetch(ctx, url.Values{"status": {"Available"}})
	if errResult != nil {
		return nil, time.Time{}, errors.New(errResult.ForLLM)
	}
	// The developer's cart may be closed at dawn; its last sync is still the
	// best figure, and the file says when it is from.
	synced, _ := time.Parse(time.RFC3339, cart.SyncedAt)
	var out []kienthuc.Unit
	for _, u := range cart.Units {
		if !u.Available || !u.Present {
			continue
		}
		out = append(out, kienthuc.Unit{
			Tower: u.TowerName, Bed: u.BedLabel, Price: u.Price.ExVat, Provisional: u.PriceProvisional,
		})
	}
	return out, synced, nil
}
