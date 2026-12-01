package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// zca-js "business" domain: conversation labels, quick messages, auto-reply,
// product catalog, bank accounts and Official Account helpers.

func init() {
	const d = "business"
	register("addConversationLabel", d, (*API).AddConversationLabel)
	register("addQuickMessage", d, (*API).AddQuickMessage)
	register("blockOA", d, (*API).BlockOA)
	register("convertOAIds", d, (*API).ConvertOAIds)
	register("createAutoReply", d, (*API).CreateAutoReply)
	register("createBankAccount", d, (*API).CreateBankAccount)
	register("createCatalog", d, (*API).CreateCatalog)
	register("createProductCatalog", d, (*API).CreateProductCatalog)
	register("deleteAutoReply", d, (*API).DeleteAutoReply)
	register("deleteBankAccount", d, (*API).DeleteBankAccount)
	register("deleteCatalog", d, (*API).DeleteCatalog)
	register("deleteConversationLabel", d, (*API).DeleteConversationLabel)
	register("deleteProductCatalog", d, (*API).DeleteProductCatalog)
	register("deleteSingleProduct", d, (*API).DeleteSingleProduct)
	register("getAutoReplyList", d, (*API).GetAutoReplyList)
	register("getBizAccount", d, (*API).GetBizAccount)
	register("getCatalogList", d, (*API).GetCatalogList)
	register("getLabels", d, (*API).GetLabels)
	register("getListBank", d, (*API).GetListBank)
	register("getListBankAccount", d, (*API).GetListBankAccount)
	register("getOAProfile", d, (*API).GetOAProfile)
	register("getProductCatalogList", d, (*API).GetProductCatalogList)
	register("getProductDetail", d, (*API).GetProductDetail)
	register("getQuickMessageList", d, (*API).GetQuickMessageList)
	register("registerCatalog", d, (*API).RegisterCatalog)
	register("removeQuickMessage", d, (*API).RemoveQuickMessage)
	register("reorderConversationLabels", d, (*API).ReorderConversationLabels)
	register("unblockOA", d, (*API).UnblockOA)
	register("updateAutoReply", d, (*API).UpdateAutoReply)
	register("updateBankAccount", d, (*API).UpdateBankAccount)
	register("updateCatalog", d, (*API).UpdateCatalog)
	register("updateConversationLabelItem", d, (*API).UpdateConversationLabelItem)
	register("updateLabels", d, (*API).UpdateLabels)
	register("updateProductCatalog", d, (*API).UpdateProductCatalog)
	register("updateQuickMessage", d, (*API).UpdateQuickMessage)
	register("uploadProductPhoto", d, (*API).UploadProductPhoto)
}

// ---------------------------------------------------------------------------
// shared helpers
// ---------------------------------------------------------------------------

// bizList is a JSON list that also accepts a single scalar, mirroring the
// zca-js `Array.isArray(x) ? x : [x]` idiom. Numbers keep their literal form.
type bizList []any

// UnmarshalJSON accepts either an array or a single value.
func (l *bizList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*l = nil
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if b[0] == '[' {
		var arr []any
		if err := dec.Decode(&arr); err != nil {
			return err
		}
		*l = arr
		return nil
	}
	var v any
	if err := dec.Decode(&v); err != nil {
		return err
	}
	*l = bizList{v}
	return nil
}

// values returns a non-nil slice (JSON `[]`, never `null`).
func (l bizList) values() []any {
	out := make([]any, 0, len(l))
	return append(out, l...)
}

// strings renders every element the way JS String(x) would.
func (l bizList) strings() []string {
	out := make([]string, 0, len(l))
	for _, v := range l {
		out = append(out, bizToString(v))
	}
	return out
}

func bizToString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		return fmt.Sprint(t)
	}
}

func bizStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// bizStrOrNil maps "" to nil so the key is dropped (JS undefined).
func bizStrOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func bizIntOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

// bizDecode unmarshals JSON keeping number literals intact.
func bizDecode(b []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// normalizeHolderName ports utils.normalizeHolderName: strip diacritics,
// đ/Đ → d, upper-case, collapse everything outside A-Z0-9 to single spaces.
// It returns "" (JS undefined) when the result is shorter than 5 characters.
//
// JS uses String.normalize("NFD"); the standard library has no normaliser, so
// precomposed letters are folded through a table covering Vietnamese and the
// common Latin-1 / Latin Extended-A letters. Combining marks U+0300–U+036F in
// already-decomposed input are dropped exactly like the JS regexp does.
func normalizeHolderName(input string) string {
	if input == "" {
		return ""
	}
	var sb strings.Builder
	for _, r := range input {
		if r >= 0x0300 && r <= 0x036f {
			continue
		}
		if r == 'đ' || r == 'Đ' {
			sb.WriteByte('D')
			continue
		}
		if base, ok := bizFoldTable[r]; ok {
			r = base
		}
		r = unicode.ToUpper(r)
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		} else {
			sb.WriteByte(' ')
		}
	}
	out := strings.Join(strings.Fields(sb.String()), " ")
	if len(out) < 5 {
		return ""
	}
	return out
}

var bizFoldTable = func() map[rune]rune {
	groups := map[rune]string{
		'a': "àáảãạăằắẳẵặâầấẩẫậäåāą",
		'A': "ÀÁẢÃẠĂẰẮẲẴẶÂẦẤẨẪẬÄÅĀĄ",
		'e': "èéẻẽẹêềếểễệëēėęě",
		'E': "ÈÉẺẼẸÊỀẾỂỄỆËĒĖĘĚ",
		'i': "ìíỉĩịîïīį",
		'I': "ÌÍỈĨỊÎÏĪĮİ",
		'o': "òóỏõọôồốổỗộơờớởỡợöōő",
		'O': "ÒÓỎÕỌÔỒỐỔỖỘƠỜỚỞỠỢÖŌŐ",
		'u': "ùúủũụưừứửữựüûūůűų",
		'U': "ÙÚỦŨỤƯỪỨỬỮỰÜÛŪŮŰŲ",
		'y': "ỳýỷỹỵÿ",
		'Y': "ỲÝỶỸỴŸ",
		'c': "çćč",
		'C': "ÇĆČ",
		'n': "ñńň",
		'N': "ÑŃŇ",
		's': "śšş",
		'S': "ŚŠŞ",
		'z': "źżž",
		'Z': "ŹŻŽ",
		'g': "ğ",
		'G': "Ğ",
		'r': "ř",
		'R': "Ř",
		't': "ť",
		'T': "Ť",
	}
	m := make(map[rune]rune, 256)
	for base, chars := range groups {
		for _, c := range chars {
			m[c] = base
		}
	}
	return m
}()

// bizFormatLabels replicates the getLabels / updateLabels callback: the
// server returns `labelData` as a JSON string, zca-js resolves with it parsed
// and keeps only labelData / version / lastUpdateTime. A response without a
// string labelData is returned untouched.
func bizFormatLabels(raw Raw) (Raw, error) {
	var obj map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return raw, nil
	}
	var s string
	if ld, ok := obj["labelData"]; !ok || json.Unmarshal(ld, &s) != nil {
		return raw, nil
	}
	if !json.Valid([]byte(s)) {
		return nil, fmt.Errorf("zalo_personal: labels: labelData is not valid JSON")
	}
	out := map[string]json.RawMessage{"labelData": json.RawMessage(s)}
	for _, k := range []string{"version", "lastUpdateTime"} {
		if v, ok := obj[k]; ok {
			out[k] = v
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// ---------------------------------------------------------------------------
// conversation labels
// ---------------------------------------------------------------------------

// AddConversationLabelParams mirrors AddConversationLabelOptions.
type AddConversationLabelParams struct {
	Text          string   `json:"text"`
	Color         int      `json:"color"`
	Emoji         string   `json:"emoji,omitempty"`
	Conversations []string `json:"conversations,omitempty"`
}

// AddConversationLabel ports zca-js business.addConversationLabel.
// POST {label}/api/convlabel/manage/add (Zalo PC cmd 12163)
func (a *API) AddConversationLabel(ctx context.Context, p AddConversationLabelParams) (Raw, error) {
	labelInfo := struct {
		Text  string `json:"text"`
		Color int    `json:"color"`
		Emoji string `json:"emoji,omitempty"`
	}{p.Text, p.Color, p.Emoji}
	return a.post(ctx, "addConversationLabel", "label", "/api/convlabel/manage/add", map[string]any{
		"labelInfo": jsonString(labelInfo),
		"add":       bizStrings(p.Conversations),
	})
}

// UpdateConversationLabelItemParams mirrors UpdateConversationLabelItemOptions.
type UpdateConversationLabelItemParams struct {
	ID     int64    `json:"id"`
	Text   string   `json:"text"`
	Color  int      `json:"color"`
	Offset int      `json:"offset"`
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// UpdateConversationLabelItem ports zca-js business.updateConversationLabelItem.
// POST {label}/api/convlabel/manage/update (Zalo PC cmd 12164)
func (a *API) UpdateConversationLabelItem(ctx context.Context, p UpdateConversationLabelItemParams) (Raw, error) {
	labelInfo := struct {
		ID     int64  `json:"id"`
		Text   string `json:"text"`
		Color  int    `json:"color"`
		Offset int    `json:"offset"`
	}{p.ID, p.Text, p.Color, p.Offset}
	return a.post(ctx, "updateConversationLabelItem", "label", "/api/convlabel/manage/update", map[string]any{
		"labelInfo": jsonString(labelInfo),
		"add":       bizStrings(p.Add),
		"remove":    bizStrings(p.Remove),
	})
}

// DeleteConversationLabelParams: labelIds is one label ID or a list.
type DeleteConversationLabelParams struct {
	LabelIDs bizList `json:"labelIds"`
}

// DeleteConversationLabel ports zca-js business.deleteConversationLabel.
// POST {label}/api/convlabel/manage/delete (Zalo PC cmd 12165)
func (a *API) DeleteConversationLabel(ctx context.Context, p DeleteConversationLabelParams) (Raw, error) {
	if len(p.LabelIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: deleteConversationLabel: missing labelIds")
	}
	return a.post(ctx, "deleteConversationLabel", "label", "/api/convlabel/manage/delete", map[string]any{
		"labelIds": p.LabelIDs.values(),
	})
}

// ReorderConversationLabelEntry is one `{id, offset}` pair.
type ReorderConversationLabelEntry struct {
	ID     int64 `json:"id"`
	Offset int   `json:"offset"`
}

// ReorderConversationLabelsParams wraps the JS `items` argument.
type ReorderConversationLabelsParams struct {
	Items []ReorderConversationLabelEntry `json:"items"`
}

// ReorderConversationLabels ports zca-js business.reorderConversationLabels.
// POST {label}/api/convlabel/manage/reorder (Zalo PC cmd 12166)
func (a *API) ReorderConversationLabels(ctx context.Context, p ReorderConversationLabelsParams) (Raw, error) {
	items := p.Items
	if items == nil {
		items = []ReorderConversationLabelEntry{}
	}
	return a.post(ctx, "reorderConversationLabels", "label", "/api/convlabel/manage/reorder", map[string]any{
		"lsLabelInfo": jsonString(items),
	})
}

// GetLabelsParams is empty: getLabels takes no arguments.
type GetLabelsParams struct{}

// GetLabels ports zca-js business.getLabels.
// GET {label}/api/convlabel/get
// Like zca-js, the stringified `labelData` of the response is parsed, so the
// result is {labelData: [...], version, lastUpdateTime}.
func (a *API) GetLabels(ctx context.Context, _ GetLabelsParams) (Raw, error) {
	raw, err := a.get(ctx, "getLabels", "label", "/api/convlabel/get", map[string]any{
		"imei": a.sess.IMEI,
	})
	if err != nil {
		return nil, err
	}
	return bizFormatLabels(raw)
}

// UpdateLabelsParams mirrors UpdateLabelsPayload. LabelData is the full label
// list (array of label objects); it is sent stringified.
type UpdateLabelsParams struct {
	LabelData any   `json:"labelData"`
	Version   int64 `json:"version"`
}

// UpdateLabels ports zca-js business.updateLabels.
// POST {label}/api/convlabel/update
// Like zca-js, the stringified `labelData` of the response is parsed.
func (a *API) UpdateLabels(ctx context.Context, p UpdateLabelsParams) (Raw, error) {
	if p.LabelData == nil {
		return nil, fmt.Errorf("zalo_personal: updateLabels: missing labelData")
	}
	raw, err := a.post(ctx, "updateLabels", "label", "/api/convlabel/update", map[string]any{
		"labelData": jsonString(p.LabelData),
		"version":   p.Version,
		"imei":      a.sess.IMEI,
	})
	if err != nil {
		return nil, err
	}
	return bizFormatLabels(raw)
}

// ---------------------------------------------------------------------------
// quick messages
// ---------------------------------------------------------------------------

// bizQuickMedia uploads the quick-message photo and builds the `media` object.
func (a *API) bizQuickMedia(ctx context.Context, op, filePath, send2meID string) (map[string]any, error) {
	raw, err := a.bizUploadProductPhoto(ctx, op, filePath, send2meID)
	if err != nil {
		return nil, err
	}
	var up struct {
		PhotoID   any    `json:"photoId"`
		ThumbURL  string `json:"thumbUrl"`
		NormalURL string `json:"normalUrl"`
		HdURL     string `json:"hdUrl"`
	}
	if len(raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&up); err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: parse upload response: %w", op, err)
		}
	}
	normalOrHd, hdOrNormal := up.NormalURL, up.HdURL
	if normalOrHd == "" {
		normalOrHd = up.HdURL
	}
	if hdOrNormal == "" {
		hdOrNormal = up.NormalURL
	}
	item := compact(map[string]any{
		"type":         0,
		"photoId":      up.PhotoID,
		"title":        "",
		"width":        "",
		"height":       "",
		"previewThumb": bizStrOrNil(up.ThumbURL),
		"rawUrl":       bizStrOrNil(normalOrHd),
		"thumbUrl":     bizStrOrNil(up.ThumbURL),
		"normalUrl":    bizStrOrNil(normalOrHd),
		"hdUrl":        bizStrOrNil(hdOrNormal),
	})
	return map[string]any{"items": []any{item}}, nil
}

// AddQuickMessageParams mirrors AddQuickMessagePayload. FilePath is the JS
// `media` attachment (a local image path); leave empty for a text-only quick
// message. Send2meID is only used by the photo upload (see UploadProductPhoto).
type AddQuickMessageParams struct {
	Keyword   string `json:"keyword"`
	Title     string `json:"title"`
	FilePath  string `json:"filePath,omitempty"`
	Send2meID string `json:"send2meId,omitempty"`
}

// AddQuickMessage ports zca-js business.addQuickMessage.
// GET {quick_message}/api/quickmessage/create
// With FilePath set, the photo is first uploaded through uploadProductPhoto
// (POST {file}/api/product/upload/photo) and attached as `media`.
func (a *API) AddQuickMessage(ctx context.Context, p AddQuickMessageParams) (Raw, error) {
	payload := map[string]any{
		"keyword": p.Keyword,
		"message": map[string]any{"title": p.Title, "params": ""},
		"type":    0,
		"imei":    a.sess.IMEI,
	}
	if p.FilePath != "" {
		media, err := a.bizQuickMedia(ctx, "addQuickMessage", p.FilePath, p.Send2meID)
		if err != nil {
			return nil, err
		}
		payload["type"] = 1
		payload["media"] = media
	}
	return a.get(ctx, "addQuickMessage", "quick_message", "/api/quickmessage/create", payload)
}

// UpdateQuickMessageParams flattens the JS (updatePayload, itemId) arguments.
type UpdateQuickMessageParams struct {
	ItemID    int64  `json:"itemId"`
	Keyword   string `json:"keyword"`
	Title     string `json:"title"`
	FilePath  string `json:"filePath,omitempty"`
	Send2meID string `json:"send2meId,omitempty"`
}

// UpdateQuickMessage ports zca-js business.updateQuickMessage.
// GET {quick_message}/api/quickmessage/update
// With FilePath set, the photo is first uploaded through uploadProductPhoto.
func (a *API) UpdateQuickMessage(ctx context.Context, p UpdateQuickMessageParams) (Raw, error) {
	payload := map[string]any{
		"itemId":  p.ItemID,
		"keyword": p.Keyword,
		"message": map[string]any{"title": p.Title, "params": ""},
		"type":    0,
	}
	if p.FilePath != "" {
		media, err := a.bizQuickMedia(ctx, "updateQuickMessage", p.FilePath, p.Send2meID)
		if err != nil {
			return nil, err
		}
		payload["type"] = 1
		payload["media"] = media
	}
	return a.get(ctx, "updateQuickMessage", "quick_message", "/api/quickmessage/update", payload)
}

// RemoveQuickMessageParams: itemIds is one quick-message ID or a list.
type RemoveQuickMessageParams struct {
	ItemIDs bizList `json:"itemIds"`
}

// RemoveQuickMessage ports zca-js business.removeQuickMessage.
// GET {quick_message}/api/quickmessage/delete
func (a *API) RemoveQuickMessage(ctx context.Context, p RemoveQuickMessageParams) (Raw, error) {
	if len(p.ItemIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: removeQuickMessage: missing itemIds")
	}
	return a.get(ctx, "removeQuickMessage", "quick_message", "/api/quickmessage/delete", map[string]any{
		"itemIds": p.ItemIDs.values(),
	})
}

// GetQuickMessageListParams is empty: getQuickMessageList takes no arguments.
type GetQuickMessageListParams struct{}

// GetQuickMessageList ports zca-js business.getQuickMessageList.
// GET {quick_message}/api/quickmessage/list
func (a *API) GetQuickMessageList(ctx context.Context, _ GetQuickMessageListParams) (Raw, error) {
	return a.get(ctx, "getQuickMessageList", "quick_message", "/api/quickmessage/list", map[string]any{
		"version": 0,
		"lang":    0,
		"imei":    a.sess.IMEI,
	})
}

// ---------------------------------------------------------------------------
// auto reply
// ---------------------------------------------------------------------------

func bizAutoReplyUIDs(scope int, uids bizList) []any {
	if scope == 2 || scope == 3 {
		return uids.values()
	}
	return []any{}
}

// CreateAutoReplyParams mirrors CreateAutoReplyPayload. Uids (one ID or a
// list) is only sent for scope 2 or 3.
type CreateAutoReplyParams struct {
	Content   string  `json:"content"`
	IsEnable  bool    `json:"isEnable"`
	StartTime int64   `json:"startTime"`
	EndTime   int64   `json:"endTime"`
	Scope     int     `json:"scope"`
	Uids      bizList `json:"uids,omitempty"`
}

// CreateAutoReply ports zca-js business.createAutoReply.
// POST {auto_reply}/api/autoreply/create
func (a *API) CreateAutoReply(ctx context.Context, p CreateAutoReplyParams) (Raw, error) {
	return a.post(ctx, "createAutoReply", "auto_reply", "/api/autoreply/create", map[string]any{
		"cliLang":    a.sess.Language,
		"enable":     p.IsEnable,
		"content":    p.Content,
		"startTime":  p.StartTime,
		"endTime":    p.EndTime,
		"recurrence": []string{"RRULE:FREQ=DAILY;"},
		"scope":      p.Scope,
		"uids":       bizAutoReplyUIDs(p.Scope, p.Uids),
	})
}

// UpdateAutoReplyParams mirrors UpdateAutoReplyPayload.
type UpdateAutoReplyParams struct {
	ID        int64   `json:"id"`
	Content   string  `json:"content"`
	IsEnable  bool    `json:"isEnable"`
	StartTime int64   `json:"startTime"`
	EndTime   int64   `json:"endTime"`
	Scope     int     `json:"scope"`
	Uids      bizList `json:"uids,omitempty"`
}

// UpdateAutoReply ports zca-js business.updateAutoReply.
// POST {auto_reply}/api/autoreply/update
func (a *API) UpdateAutoReply(ctx context.Context, p UpdateAutoReplyParams) (Raw, error) {
	return a.post(ctx, "updateAutoReply", "auto_reply", "/api/autoreply/update", map[string]any{
		"cliLang":    a.sess.Language,
		"id":         p.ID,
		"enable":     p.IsEnable,
		"content":    p.Content,
		"startTime":  p.StartTime,
		"endTime":    p.EndTime,
		"recurrence": []string{"RRULE:FREQ=DAILY;"},
		"scope":      p.Scope,
		"uids":       bizAutoReplyUIDs(p.Scope, p.Uids),
	})
}

// DeleteAutoReplyParams wraps the JS `id` argument.
type DeleteAutoReplyParams struct {
	ID int64 `json:"id"`
}

// DeleteAutoReply ports zca-js business.deleteAutoReply.
// POST {auto_reply}/api/autoreply/delete
func (a *API) DeleteAutoReply(ctx context.Context, p DeleteAutoReplyParams) (Raw, error) {
	return a.post(ctx, "deleteAutoReply", "auto_reply", "/api/autoreply/delete", map[string]any{
		"cliLang": a.sess.Language,
		"id":      p.ID,
	})
}

// GetAutoReplyListParams is empty: getAutoReplyList takes no arguments.
type GetAutoReplyListParams struct{}

// GetAutoReplyList ports zca-js business.getAutoReplyList.
// GET {auto_reply}/api/autoreply/list
func (a *API) GetAutoReplyList(ctx context.Context, _ GetAutoReplyListParams) (Raw, error) {
	return a.get(ctx, "getAutoReplyList", "auto_reply", "/api/autoreply/list", map[string]any{
		"version": 0,
		"cliLang": a.sess.Language,
	})
}

// ---------------------------------------------------------------------------
// bank accounts
// ---------------------------------------------------------------------------

// CreateBankAccountParams mirrors CreateBankAccountPayload. BinBank is the
// numeric bank BIN (zca-js BinBankCard, e.g. 970436).
type CreateBankAccountParams struct {
	BinBank     int64  `json:"binBank"`
	NumAccBank  string `json:"numAccBank"`
	NameAccBank string `json:"nameAccBank"`
}

// CreateBankAccount ports zca-js business.createBankAccount.
// POST {zimsg}/api/transfer/create
// holder_name is normalised (no diacritics, upper-case) and omitted when the
// result is shorter than 5 characters, exactly as zca-js does.
func (a *API) CreateBankAccount(ctx context.Context, p CreateBankAccountParams) (Raw, error) {
	return a.post(ctx, "createBankAccount", "zimsg", "/api/transfer/create", map[string]any{
		"bin":         p.BinBank,
		"bank_number": p.NumAccBank,
		"holder_name": bizStrOrNil(normalizeHolderName(p.NameAccBank)),
		"language":    a.sess.Language,
	})
}

// UpdateBankAccountParams mirrors UpdateBankAccountPayload.
type UpdateBankAccountParams struct {
	AccountID   int64  `json:"accountId"`
	BinBank     int64  `json:"binBank"`
	NumAccBank  string `json:"numAccBank"`
	NameAccBank string `json:"nameAccBank"`
}

// UpdateBankAccount ports zca-js business.updateBankAccount.
// POST {zimsg}/api/transfer/update
func (a *API) UpdateBankAccount(ctx context.Context, p UpdateBankAccountParams) (Raw, error) {
	return a.post(ctx, "updateBankAccount", "zimsg", "/api/transfer/update", map[string]any{
		"account_id":  p.AccountID,
		"bin":         p.BinBank,
		"bank_number": p.NumAccBank,
		"holder_name": bizStrOrNil(normalizeHolderName(p.NameAccBank)),
		"language":    a.sess.Language,
	})
}

// DeleteBankAccountParams mirrors DeleteBankAccountPayload.
type DeleteBankAccountParams struct {
	AccountID int64 `json:"accountId"`
	IsDefault bool  `json:"isDefault"`
}

// DeleteBankAccount ports zca-js business.deleteBankAccount.
// POST {zimsg}/api/transfer/delete
func (a *API) DeleteBankAccount(ctx context.Context, p DeleteBankAccountParams) (Raw, error) {
	return a.post(ctx, "deleteBankAccount", "zimsg", "/api/transfer/delete", map[string]any{
		"account_id": p.AccountID,
		"is_default": p.IsDefault,
		"language":   a.sess.Language,
	})
}

// GetListBankParams is empty: getListBank takes no arguments.
type GetListBankParams struct{}

// GetListBank ports zca-js business.getListBank.
// GET {zimsg}/api/transfer/conf (encrypted empty params object)
func (a *API) GetListBank(ctx context.Context, _ GetListBankParams) (Raw, error) {
	return a.get(ctx, "getListBank", "zimsg", "/api/transfer/conf", map[string]any{})
}

// GetListBankAccountParams: page defaults to 0, limit to 20.
type GetListBankAccountParams struct {
	Page  *int `json:"page,omitempty"`
	Limit *int `json:"limit,omitempty"`
}

// GetListBankAccount ports zca-js business.getListBankAccount.
// GET {zimsg}/api/transfer/list
func (a *API) GetListBankAccount(ctx context.Context, p GetListBankAccountParams) (Raw, error) {
	return a.get(ctx, "getListBankAccount", "zimsg", "/api/transfer/list", map[string]any{
		"page":  bizIntOr(p.Page, 0),
		"limit": bizIntOr(p.Limit, 20),
	})
}

// ---------------------------------------------------------------------------
// product catalog
// ---------------------------------------------------------------------------

// CreateCatalogParams wraps the JS `catalogName` argument.
type CreateCatalogParams struct {
	CatalogName string `json:"catalogName"`
}

// CreateCatalog ports zca-js business.createCatalog.
// POST {catalog}/api/prodcatalog/catalog/create
func (a *API) CreateCatalog(ctx context.Context, p CreateCatalogParams) (Raw, error) {
	return a.post(ctx, "createCatalog", "catalog", "/api/prodcatalog/catalog/create", map[string]any{
		"catalog_name":  p.CatalogName,
		"catalog_photo": "",
	})
}

// UpdateCatalogParams mirrors UpdateCatalogPayload.
type UpdateCatalogParams struct {
	CatalogID   string `json:"catalogId"`
	CatalogName string `json:"catalogName"`
}

// UpdateCatalog ports zca-js business.updateCatalog.
// POST {catalog}/api/prodcatalog/catalog/update
func (a *API) UpdateCatalog(ctx context.Context, p UpdateCatalogParams) (Raw, error) {
	return a.post(ctx, "updateCatalog", "catalog", "/api/prodcatalog/catalog/update", map[string]any{
		"catalog_id":    p.CatalogID,
		"catalog_name":  p.CatalogName,
		"catalog_photo": "",
	})
}

// DeleteCatalogParams wraps the JS `catalogId` argument.
type DeleteCatalogParams struct {
	CatalogID string `json:"catalogId"`
}

// DeleteCatalog ports zca-js business.deleteCatalog.
// POST {catalog}/api/prodcatalog/catalog/delete
func (a *API) DeleteCatalog(ctx context.Context, p DeleteCatalogParams) (Raw, error) {
	return a.post(ctx, "deleteCatalog", "catalog", "/api/prodcatalog/catalog/delete", map[string]any{
		"catalog_id": p.CatalogID,
	})
}

// RegisterCatalogParams wraps the JS `enable` argument.
type RegisterCatalogParams struct {
	Enable bool `json:"enable"`
}

// RegisterCatalog ports zca-js business.registerCatalog.
// POST {catalog}/api/prodcatalog/catalog/register
func (a *API) RegisterCatalog(ctx context.Context, p RegisterCatalogParams) (Raw, error) {
	enable := 0
	if p.Enable {
		enable = 1
	}
	return a.post(ctx, "registerCatalog", "catalog", "/api/prodcatalog/catalog/register", map[string]any{
		"enable": enable,
	})
}

// GetCatalogListParams mirrors GetCatalogListPayload (limit 20,
// lastProductId -1, page 0 by default).
type GetCatalogListParams struct {
	Limit         *int `json:"limit,omitempty"`
	LastProductID any  `json:"lastProductId,omitempty"`
	Page          *int `json:"page,omitempty"`
}

// GetCatalogList ports zca-js business.getCatalogList.
// POST {catalog}/api/prodcatalog/catalog/list
func (a *API) GetCatalogList(ctx context.Context, p GetCatalogListParams) (Raw, error) {
	last := p.LastProductID
	if last == nil {
		last = -1
	}
	return a.post(ctx, "getCatalogList", "catalog", "/api/prodcatalog/catalog/list", map[string]any{
		"version_list_catalog": 0,
		"limit":                bizIntOr(p.Limit, 20),
		"last_product_id":      last,
		"page":                 bizIntOr(p.Page, 0),
	})
}

// GetProductCatalogListParams mirrors GetProductCatalogListPayload (limit
// 100, versionCatalog 0, lastProductId -1, page 0 by default).
type GetProductCatalogListParams struct {
	CatalogID      string `json:"catalogId"`
	Limit          *int   `json:"limit,omitempty"`
	VersionCatalog *int   `json:"versionCatalog,omitempty"`
	LastProductID  any    `json:"lastProductId,omitempty"`
	Page           *int   `json:"page,omitempty"`
}

// GetProductCatalogList ports zca-js business.getProductCatalogList.
// POST {catalog}/api/prodcatalog/product/list
func (a *API) GetProductCatalogList(ctx context.Context, p GetProductCatalogListParams) (Raw, error) {
	last := p.LastProductID
	if last == nil {
		last = -1
	}
	return a.post(ctx, "getProductCatalogList", "catalog", "/api/prodcatalog/product/list", map[string]any{
		"catalog_id":      p.CatalogID,
		"limit":           bizIntOr(p.Limit, 100),
		"version_catalog": bizIntOr(p.VersionCatalog, 0),
		"last_product_id": last,
		"page":            bizIntOr(p.Page, 0),
	})
}

// GetProductDetailParams wraps the JS `productId` argument.
type GetProductDetailParams struct {
	ProductID string `json:"productId"`
}

// GetProductDetail ports zca-js business.getProductDetail.
// POST {catalog}/api/prodcatalog/product/view (Zalo PC cmd 12057)
func (a *API) GetProductDetail(ctx context.Context, p GetProductDetailParams) (Raw, error) {
	return a.post(ctx, "getProductDetail", "catalog", "/api/prodcatalog/product/view", map[string]any{
		"product_id": p.ProductID,
	})
}

// bizProductPhotos resolves the product_photos list: the given URLs plus one
// uploaded URL per local file. At most 5 photos are allowed.
//
// Note: in both JS sources the upload loop is guarded by
// `payload.files.length == 0`, so `files` is in practice never uploaded (an
// upstream bug). The Go port implements the documented intent and uploads
// every FilePaths entry; with FilePaths empty the wire format is identical.
func (a *API) bizProductPhotos(ctx context.Context, op string, photos, files []string, send2meID string) ([]string, error) {
	out := append([]string{}, photos...)
	if len(files) > 5 {
		return nil, fmt.Errorf("zalo_personal: %s: maximum 5 media files are allowed", op)
	}
	for _, f := range files {
		raw, err := a.bizUploadProductPhoto(ctx, op, f, send2meID)
		if err != nil {
			return nil, err
		}
		var up struct {
			NormalURL string `json:"normalUrl"`
			HdURL     string `json:"hdUrl"`
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &up); err != nil {
				return nil, fmt.Errorf("zalo_personal: %s: parse upload response: %w", op, err)
			}
		}
		u := up.NormalURL
		if u == "" {
			u = up.HdURL
		}
		out = append(out, u)
	}
	if len(out) > 5 {
		return nil, fmt.Errorf("zalo_personal: %s: maximum 5 media files are allowed", op)
	}
	return out, nil
}

// CreateProductCatalogParams mirrors CreateProductCatalogPayload. FilePaths
// is the JS `files` list (local image paths, uploaded first); ProductPhotos
// are already-uploaded photo URLs. Send2meID is only used by the uploads.
type CreateProductCatalogParams struct {
	CatalogID     string   `json:"catalogId"`
	ProductName   string   `json:"productName"`
	Price         string   `json:"price"`
	Description   string   `json:"description"`
	FilePaths     []string `json:"filePaths,omitempty"`
	ProductPhotos []string `json:"product_photos,omitempty"`
	Send2meID     string   `json:"send2meId,omitempty"`
}

// CreateProductCatalog ports zca-js business.createProductCatalog.
// POST {catalog}/api/prodcatalog/product/create
func (a *API) CreateProductCatalog(ctx context.Context, p CreateProductCatalogParams) (Raw, error) {
	photos, err := a.bizProductPhotos(ctx, "createProductCatalog", p.ProductPhotos, p.FilePaths, p.Send2meID)
	if err != nil {
		return nil, err
	}
	return a.post(ctx, "createProductCatalog", "catalog", "/api/prodcatalog/product/create", map[string]any{
		"product_name":   p.ProductName,
		"price":          p.Price,
		"description":    p.Description,
		"product_photos": photos,
		"catalog_id":     p.CatalogID,
		"currency_unit":  "₫",
		"create_time":    time.Now().UnixMilli(),
	})
}

// UpdateProductCatalogParams mirrors UpdateProductCatalogPayload.
type UpdateProductCatalogParams struct {
	CatalogID     string   `json:"catalogId"`
	ProductID     string   `json:"productId"`
	ProductName   string   `json:"productName"`
	Price         string   `json:"price"`
	Description   string   `json:"description"`
	CreateTime    int64    `json:"createTime"`
	FilePaths     []string `json:"filePaths,omitempty"`
	ProductPhotos []string `json:"product_photos,omitempty"`
	Send2meID     string   `json:"send2meId,omitempty"`
}

// UpdateProductCatalog ports zca-js business.updateProductCatalog.
// POST {catalog}/api/prodcatalog/product/update
func (a *API) UpdateProductCatalog(ctx context.Context, p UpdateProductCatalogParams) (Raw, error) {
	photos, err := a.bizProductPhotos(ctx, "updateProductCatalog", p.ProductPhotos, p.FilePaths, p.Send2meID)
	if err != nil {
		return nil, err
	}
	var createTime any
	if p.CreateTime != 0 {
		createTime = p.CreateTime
	}
	return a.post(ctx, "updateProductCatalog", "catalog", "/api/prodcatalog/product/update", map[string]any{
		"product_id":     p.ProductID,
		"product_name":   p.ProductName,
		"price":          p.Price,
		"description":    p.Description,
		"product_photos": photos,
		"catalog_id":     p.CatalogID,
		"currency_unit":  "₫",
		"create_time":    createTime,
	})
}

// DeleteProductCatalogParams mirrors DeleteProductCatalogPayload; productIds
// is one product ID or a list.
type DeleteProductCatalogParams struct {
	ProductIDs bizList `json:"productIds"`
	CatalogID  string  `json:"catalogId"`
}

// DeleteProductCatalog ports zca-js business.deleteProductCatalog.
// POST {catalog}/api/prodcatalog/product/mdelete
func (a *API) DeleteProductCatalog(ctx context.Context, p DeleteProductCatalogParams) (Raw, error) {
	if len(p.ProductIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: deleteProductCatalog: missing productIds")
	}
	return a.post(ctx, "deleteProductCatalog", "catalog", "/api/prodcatalog/product/mdelete", map[string]any{
		"product_ids": p.ProductIDs.values(),
		"catalog_id":  p.CatalogID,
	})
}

// DeleteSingleProductParams mirrors DeleteSingleProductOptions.
type DeleteSingleProductParams struct {
	ProductID string `json:"productId"`
	CatalogID string `json:"catalogId"`
}

// DeleteSingleProduct ports zca-js business.deleteSingleProduct.
// POST {catalog}/api/prodcatalog/product/delete (Zalo PC cmd 12042)
func (a *API) DeleteSingleProduct(ctx context.Context, p DeleteSingleProductParams) (Raw, error) {
	return a.post(ctx, "deleteSingleProduct", "catalog", "/api/prodcatalog/product/delete", map[string]any{
		"product_id": p.ProductID,
		"catalog_id": p.CatalogID,
	})
}

// UploadProductPhotoParams: FilePath is the JS `file` (a local image path).
// Send2meID stands in for ctx.loginInfo.send2me_id, which the Go Session does
// not keep; when empty the `toid` key is omitted (JS undefined).
type UploadProductPhotoParams struct {
	FilePath  string `json:"filePath"`
	Send2meID string `json:"send2meId,omitempty"`
}

// UploadProductPhoto ports zca-js business.uploadProductPhoto.
// POST {file}/api/product/upload/photo (multipart field "chunkContent",
// encrypted params in the query string)
// totalSize is the file size in bytes (zca-js takes it from its
// imageMetadataGetter, which reports the same value).
func (a *API) UploadProductPhoto(ctx context.Context, p UploadProductPhotoParams) (Raw, error) {
	return a.bizUploadProductPhoto(ctx, "uploadProductPhoto", p.FilePath, p.Send2meID)
}

func (a *API) bizUploadProductPhoto(ctx context.Context, op, filePath, send2meID string) (Raw, error) {
	if filePath == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing filePath", op)
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: read file: %w", op, err)
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	now := time.Now().UnixMilli()
	return a.doUpload(ctx, upload{
		Op:      op,
		Service: "file",
		Path:    "/api/product/upload/photo",
		Payload: map[string]any{
			"totalChunk": 1,
			"fileName":   fmt.Sprintf("Base64_Img_Picker_%d.jpg", now),
			"clientId":   now,
			"totalSize":  len(data),
			"imei":       a.sess.IMEI,
			"chunkId":    1,
			"toid":       bizStrOrNil(send2meID),
			"featureId":  1,
		},
		FieldName: "chunkContent",
		FileName:  "undefined",
		MimeType:  "application/octet-stream",
		Data:      data,
	})
}

// ---------------------------------------------------------------------------
// Official Account helpers
// ---------------------------------------------------------------------------

// BlockOAParams wraps the JS `oaId` argument.
type BlockOAParams struct {
	OaID string `json:"oaId"`
}

// BlockOA ports zca-js business.blockOA.
// POST {profile}/api/social/oa/block (Zalo PC cmd 12681)
func (a *API) BlockOA(ctx context.Context, p BlockOAParams) (Raw, error) {
	return a.post(ctx, "blockOA", "profile", "/api/social/oa/block", map[string]any{
		"oaid": p.OaID,
	})
}

// UnblockOAParams wraps the JS `oaId` argument.
type UnblockOAParams struct {
	OaID string `json:"oaId"`
}

// UnblockOA ports zca-js business.unblockOA.
// POST {profile}/api/social/oa/unblock (Zalo PC cmd 12682)
func (a *API) UnblockOA(ctx context.Context, p UnblockOAParams) (Raw, error) {
	return a.post(ctx, "unblockOA", "profile", "/api/social/oa/unblock", map[string]any{
		"oaid": p.OaID,
	})
}

// ConvertOAIdsParams: oaIds is one OA ID or a list.
type ConvertOAIdsParams struct {
	OaIDs bizList `json:"oaIds"`
}

// ConvertOAIds ports zca-js business.convertOAIds.
// GET {profile}/api/social/oa/convertid (Zalo PC cmd 11863)
func (a *API) ConvertOAIds(ctx context.Context, p ConvertOAIdsParams) (Raw, error) {
	if len(p.OaIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: convertOAIds: missing oaIds")
	}
	return a.get(ctx, "convertOAIds", "profile", "/api/social/oa/convertid", map[string]any{
		"oa_ids": p.OaIDs.strings(),
	})
}

// GetBizAccountParams wraps the JS `friendId` argument.
type GetBizAccountParams struct {
	FriendID string `json:"friendId"`
}

// GetBizAccount ports zca-js business.getBizAccount.
// POST {profile}/api/social/friend/get-bizacc
func (a *API) GetBizAccount(ctx context.Context, p GetBizAccountParams) (Raw, error) {
	return a.post(ctx, "getBizAccount", "profile", "/api/social/friend/get-bizacc", map[string]any{
		"fid": p.FriendID,
	})
}

// GetOAProfileParams flattens the JS (oaId, options) arguments. AvatarSize
// defaults to 240; IncludeBizAccount defaults to true.
type GetOAProfileParams struct {
	OaID              string `json:"oaId"`
	AvatarSize        *int   `json:"avatarSize,omitempty"`
	IncludeBizAccount *bool  `json:"includeBizAccount,omitempty"`
}

// GetOAProfile ports zca-js business.getOAProfile.
// POST {profile}/api/social/friend/getprofiles/v2 (+ POST {profile}/api/social/friend/get-bizacc)
// The two responses are merged into the normalised OAProfileInfo object that
// zca-js resolves with (models/OAMessage.normalizeOAProfile). A failing
// get-bizacc call is ignored, as in JS. JS fires both calls in parallel; the
// Go port sends them one after the other.
func (a *API) GetOAProfile(ctx context.Context, p GetOAProfileParams) (Raw, error) {
	cleanID := strings.TrimSpace(p.OaID)
	if i := strings.IndexByte(cleanID, '_'); i >= 0 {
		cleanID = cleanID[:i]
	}
	if cleanID == "" {
		return nil, fmt.Errorf("zalo_personal: getOAProfile: missing oaId")
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	lang := a.sess.Language
	if lang == "" {
		lang = "vi"
	}
	profileRaw, err := a.post(ctx, "getOAProfile", "profile", "/api/social/friend/getprofiles/v2", map[string]any{
		"phonebook_version":   0,
		"friend_pversion_map": []string{cleanID + "_0"},
		"avatar_size":         bizIntOr(p.AvatarSize, 240),
		"language":            lang,
		"show_online_status":  1,
		"isReqOAInfo":         1,
		"imei":                a.sess.IMEI,
	})
	if err != nil {
		return nil, err
	}

	var biz map[string]any
	if p.IncludeBizAccount == nil || *p.IncludeBizAccount {
		if bizRaw, bizErr := a.post(ctx, "getOAProfile", "profile", "/api/social/friend/get-bizacc",
			map[string]any{"fid": cleanID}); bizErr == nil && len(bizRaw) > 0 {
			if v, ok := bizDecode(bizRaw); ok {
				biz, _ = v.(map[string]any)
			}
		}
	}

	var rawProfile map[string]any
	if v, ok := bizDecode(profileRaw); ok {
		if data, ok := v.(map[string]any); ok {
			changed, _ := data["changed_profiles"].(map[string]any)
			if data["changed_profiles"] == nil {
				changed, _ = data["profiles"].(map[string]any)
			}
			rawProfile = bizPickProfile(changed, cleanID)
		}
	}

	out, err := json.Marshal(normalizeOAProfile(cleanID, rawProfile, biz))
	if err != nil {
		return nil, err
	}
	return out, nil
}

func bizPickProfile(profiles map[string]any, id string) map[string]any {
	for _, k := range []string{id, id + "_0"} {
		if v, ok := profiles[k]; ok && v != nil {
			m, _ := v.(map[string]any)
			return m
		}
	}
	keys := make([]string, 0, len(profiles))
	for k := range profiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if profiles[k] != nil {
			m, _ := profiles[k].(map[string]any)
			return m
		}
	}
	return nil
}

// --- normalizeOAProfile and its helpers (models/OAMessage.js) ---

// bizSafeJSONParse ports safeJsonParse: objects/arrays pass through, strings
// are parsed, everything else (and parse failures) yields nil.
func bizSafeJSONParse(v any) any {
	switch t := v.(type) {
	case map[string]any, []any:
		return t
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		parsed, ok := bizDecode([]byte(s))
		if !ok {
			return nil
		}
		return parsed
	}
	return nil
}

func bizMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// bizNumber reports v as a number when it is a JSON number (typeof "number").
func bizNumber(v any) (float64, bool) {
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	}
	return 0, false
}

// bizTruthyNumber ports Boolean(Number(v)).
func bizTruthyNumber(v any) bool {
	if f, ok := bizNumber(v); ok {
		return f != 0
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return false
		}
		f, err := strconv.ParseFloat(s, 64)
		return err == nil && f != 0
	}
	return false
}

func bizString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// bizNonEmpty returns the string when v is a non-empty string.
func bizNonEmpty(v any) string {
	s, _ := v.(string)
	return s
}

func bizTrimmed(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func bizFirst(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func bizOATypeBits(t float64) string {
	if !(t > 0) {
		return ""
	}
	return strconv.FormatInt(int64(t), 2)
}

// parseOADnrStatus ports models/OAMessage.parseOADnrStatus.
func parseOADnrStatus(oaStatus, fallbackIsBlocked any) map[string]any {
	parsedAny := bizSafeJSONParse(oaStatus)
	parsed := bizMap(parsedAny)

	isBlocked := bizTruthyNumber(fallbackIsBlocked)
	if v, ok := parsed["blocked"]; ok {
		isBlocked = bizTruthyNumber(v)
	}
	enableDnr := false
	if v, ok := parsed["enable_dnr"]; ok {
		enableDnr = bizTruthyNumber(v)
	}
	var dnrType any
	if _, ok := bizNumber(parsed["dnr_type"]); ok {
		dnrType = parsed["dnr_type"]
	}
	var dnrText any
	switch t := parsed["dnr_string"].(type) {
	case string:
		if t != "" {
			dnrText = t
		}
	case map[string]any:
		if s := bizFirst(bizNonEmpty(t["vi"]), bizNonEmpty(t["en"])); s != "" {
			dnrText = s
		}
	}
	raw := parsedAny
	if raw == nil {
		raw = oaStatus
	}
	return map[string]any{
		"isBlocked": isBlocked,
		"enableDnr": enableDnr,
		"dnrType":   dnrType,
		"dnrText":   dnrText,
		"raw":       raw,
	}
}

// normalizeOAProfile ports models/OAMessage.normalizeOAProfile.
func normalizeOAProfile(oaID string, rawProfile, bizAccount map[string]any) map[string]any {
	prof := rawProfile
	if prof == nil {
		prof = map[string]any{}
	}
	oaInfoAny := bizSafeJSONParse(prof["oaInfo"])
	oaInfo := bizMap(oaInfoAny)
	biz := bizMap(bizSafeJSONParse(bizAccount["biz"]))

	var typ any
	typeNum, isNum := bizNumber(prof["type"])
	switch {
	case isNum:
		typ = prof["type"]
	case oaInfoAny != nil:
		typ, typeNum = 1, 1
	default:
		typ, typeNum = 0, 0
	}
	dnr := parseOADnrStatus(prof["oa_status"], prof["isBlocked"])

	pick := func(entry any, fallback any) string {
		if e := bizMap(entry); e != nil {
			if s := bizTrimmed(e["value"]); s != "" {
				return s
			}
		}
		return bizTrimmed(fallback)
	}

	cateObj := bizMap(bizSafeJSONParse(biz["cate"]))
	fallbackCategory := bizFirst(bizNonEmpty(cateObj["name"]), bizNonEmpty(cateObj["vi"]), bizNonEmpty(biz["cate"]))

	displayName := bizFirst(bizNonEmpty(prof["displayName"]), bizNonEmpty(prof["zaloName"]), oaID)
	zaloName := bizFirst(bizNonEmpty(prof["zaloName"]), displayName)

	userID := oaID
	if prof["userId"] != nil {
		userID = bizToString(prof["userId"])
	}
	username := userID
	if s, ok := bizString(prof["username"]); ok {
		username = s
	}

	bits := bizOATypeBits(typeNum)
	groupMsg := false
	if v, ok := oaInfo["group_msg"]; ok && v != nil {
		if f, ok := bizNumber(v); ok {
			groupMsg = f == 1
		} else if s, ok := v.(string); ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			groupMsg = err == nil && f == 1
		} else if b, ok := v.(bool); ok {
			groupMsg = b
		}
	}

	var appURL any
	if s, ok := bizString(oaInfo["appUrl"]); ok {
		appURL = s
	}
	var bizOut any
	if bizAccount != nil {
		bizOut = bizAccount
	}

	return map[string]any{
		"oaId":         userID,
		"displayName":  displayName,
		"zaloName":     zaloName,
		"username":     username,
		"avatar":       bizNonEmpty(prof["avatar"]),
		"cover":        bizNonEmpty(prof["cover"]),
		"globalId":     bizNonEmpty(prof["globalId"]),
		"type":         typ,
		"isOA":         typeNum > 0 || oaInfoAny != nil,
		"isVerified":   len(bits) >= 3 && bits[2] == '1',
		"isZaloBot":    len(bits) >= 4 && bits[0] == '1',
		"isBlocked":    dnr["isBlocked"],
		"isGroupedMsg": groupMsg,
		"description":  bizFirst(bizTrimmed(oaInfo["description"]), bizTrimmed(biz["desc"]), bizTrimmed(prof["status"])),
		"category":     pick(oaInfo["category"], fallbackCategory),
		"address":      pick(oaInfo["address"], biz["addr"]),
		"website":      pick(oaInfo["website"], biz["website"]),
		"hotline":      pick(oaInfo["hotline"], prof["phoneNumber"]),
		"openTime":     pick(oaInfo["openTime"], nil),
		"email":        bizTrimmed(biz["email"]),
		"appUrl":       appURL,
		"dnrStatus":    dnr,
		"oaInfo":       oaInfoAny,
		"rawProfile":   prof,
		"bizAccount":   bizOut,
	}
}
