package protocol

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
)

func init() {
	register("getAIStickerList", "sticker", (*API).GetAIStickerList)
	register("getDefaultGuggyGifs", "sticker", (*API).GetDefaultGuggyGifs)
	register("getGifCategories", "sticker", (*API).GetGifCategories)
	register("getGifDictionaries", "sticker", (*API).GetGifDictionaries)
	register("getGifsByCategory", "sticker", (*API).GetGifsByCategory)
	register("getGifsByDictionary", "sticker", (*API).GetGifsByDictionary)
	register("getMessageEffectById", "sticker", (*API).GetMessageEffectById)
	register("getMessageEffects", "sticker", (*API).GetMessageEffects)
	register("getPersonalizedStickerList", "sticker", (*API).GetPersonalizedStickerList)
	register("getRecommendedStickers", "sticker", (*API).GetRecommendedStickers)
	register("getStickerCategoriesV2", "sticker", (*API).GetStickerCategoriesV2)
	register("getStickerCategoryData", "sticker", (*API).GetStickerCategoryData)
	register("getStickerCategoryDetail", "sticker", (*API).GetStickerCategoryDetail)
	register("getStickerHello", "sticker", (*API).GetStickerHello)
	register("getStickerSuggestKeywords", "sticker", (*API).GetStickerSuggestKeywords)
	register("getStickerSuggestion", "sticker", (*API).GetStickerSuggestion)
	register("getStickers", "sticker", (*API).GetStickers)
	register("getStickersDetail", "sticker", (*API).GetStickersDetail)
	register("getTenorStickerMapping", "sticker", (*API).GetTenorStickerMapping)
	register("getTrendingGifs", "sticker", (*API).GetTrendingGifs)
	register("searchGifs", "sticker", (*API).SearchGifs)
	register("searchGuggyGifs", "sticker", (*API).SearchGuggyGifs)
	register("searchSticker", "sticker", (*API).SearchSticker)
	register("updatePersonalizedStickerList", "sticker", (*API).UpdatePersonalizedStickerList)
}

// stickerIntOr returns *p, or def when p is nil (a JS default argument).
func stickerIntOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

// stickerRawOrNil maps an absent raw JSON value to nil so the key is omitted,
// like a JS undefined.
func stickerRawOrNil(r json.RawMessage) any {
	if len(bytes.TrimSpace(r)) == 0 {
		return nil
	}
	return r
}

// stickerImeiGet is the shape shared by the GETs whose only param is the imei.
func (a *API) stickerImeiGet(ctx context.Context, op, path string) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return a.get(ctx, op, "sticker", path, map[string]any{"imei": a.sess.IMEI})
}

// GetAIStickerListParams has no fields: the JS function takes no arguments.
type GetAIStickerListParams struct{}

// GetAIStickerList ports zca-js sticker.getAIStickerList.
// GET {sticker}/api/message/sticker/ai/list (cmd 12190)
func (a *API) GetAIStickerList(ctx context.Context, _ GetAIStickerListParams) (Raw, error) {
	return a.stickerImeiGet(ctx, "getAIStickerList", "/api/message/sticker/ai/list")
}

// GetDefaultGuggyGifsParams: Limit defaults to 10.
type GetDefaultGuggyGifsParams struct {
	Limit *int `json:"limit"`
}

// GetDefaultGuggyGifs ports zca-js sticker.getDefaultGuggyGifs.
// GET {sticker}/api/message/guggy/default (cmd 11749)
func (a *API) GetDefaultGuggyGifs(ctx context.Context, p GetDefaultGuggyGifsParams) (Raw, error) {
	return a.get(ctx, "getDefaultGuggyGifs", "sticker", "/api/message/guggy/default", map[string]any{
		"limit": stickerIntOr(p.Limit, 10),
	})
}

// GetGifCategoriesParams: Offset defaults to 0, Limit to 10.
type GetGifCategoriesParams struct {
	Offset int  `json:"offset"`
	Limit  *int `json:"limit"`
}

// GetGifCategories ports zca-js sticker.getGifCategories.
// GET {sticker}/api/message/giphy/cates (cmd 11294)
func (a *API) GetGifCategories(ctx context.Context, p GetGifCategoriesParams) (Raw, error) {
	return a.get(ctx, "getGifCategories", "sticker", "/api/message/giphy/cates", map[string]any{
		"offset": p.Offset,
		"limit":  stickerIntOr(p.Limit, 10),
	})
}

// GetGifDictionariesParams: Offset defaults to 0, Limit to 10.
type GetGifDictionariesParams struct {
	Offset int  `json:"offset"`
	Limit  *int `json:"limit"`
}

// GetGifDictionaries ports zca-js sticker.getGifDictionaries.
// GET {sticker}/api/message/giphy/dicts (cmd 11298)
func (a *API) GetGifDictionaries(ctx context.Context, p GetGifDictionariesParams) (Raw, error) {
	return a.get(ctx, "getGifDictionaries", "sticker", "/api/message/giphy/dicts", map[string]any{
		"offset": p.Offset,
		"limit":  stickerIntOr(p.Limit, 10),
	})
}

// GetGifsByCategoryParams: Offset defaults to 0, Limit to 10.
type GetGifsByCategoryParams struct {
	CateID int64 `json:"cateId"`
	Offset int   `json:"offset"`
	Limit  *int  `json:"limit"`
}

// GetGifsByCategory ports zca-js sticker.getGifsByCategory.
// GET {sticker}/api/message/giphy/gifs (cmd 11295)
func (a *API) GetGifsByCategory(ctx context.Context, p GetGifsByCategoryParams) (Raw, error) {
	return a.get(ctx, "getGifsByCategory", "sticker", "/api/message/giphy/gifs", map[string]any{
		"cate_id": p.CateID,
		"offset":  p.Offset,
		"limit":   stickerIntOr(p.Limit, 10),
	})
}

// GetGifsByDictionaryParams: Offset defaults to 0, Limit to 10.
type GetGifsByDictionaryParams struct {
	DicID  int64 `json:"dicId"`
	Offset int   `json:"offset"`
	Limit  *int  `json:"limit"`
}

// GetGifsByDictionary ports zca-js sticker.getGifsByDictionary.
// GET {sticker}/api/message/giphy/gifsbydict (cmd 11299)
func (a *API) GetGifsByDictionary(ctx context.Context, p GetGifsByDictionaryParams) (Raw, error) {
	return a.get(ctx, "getGifsByDictionary", "sticker", "/api/message/giphy/gifsbydict", map[string]any{
		"dic_id": p.DicID,
		"offset": p.Offset,
		"limit":  stickerIntOr(p.Limit, 10),
	})
}

// GetMessageEffectByIdParams: ID is sent verbatim (JS accepts a number or a
// string); Size defaults to 130.
type GetMessageEffectByIdParams struct {
	ID   json.RawMessage `json:"id"`
	Size *int            `json:"size"`
}

// GetMessageEffectById ports zca-js sticker.getMessageEffectById.
// GET {sticker}/api/message/effect/get (cmd 11743)
func (a *API) GetMessageEffectById(ctx context.Context, p GetMessageEffectByIdParams) (Raw, error) {
	return a.get(ctx, "getMessageEffectById", "sticker", "/api/message/effect/get", map[string]any{
		"id":   stickerRawOrNil(p.ID),
		"size": stickerIntOr(p.Size, 130),
	})
}

// GetMessageEffectsParams: EffectIds is a number or an array of numbers; a
// single value is wrapped in an array and an absent one defaults to [1].
type GetMessageEffectsParams struct {
	EffectIds json.RawMessage `json:"effectIds"`
}

// GetMessageEffects ports zca-js sticker.getMessageEffects.
// GET {sticker}/api/message/effects (cmd 11742)
func (a *API) GetMessageEffects(ctx context.Context, p GetMessageEffectsParams) (Raw, error) {
	ids := bytes.TrimSpace(p.EffectIds)
	var effectIDs any
	switch {
	case len(ids) == 0:
		effectIDs = []int{1}
	case ids[0] == '[':
		effectIDs = json.RawMessage(ids)
	default:
		effectIDs = []json.RawMessage{json.RawMessage(ids)}
	}
	return a.get(ctx, "getMessageEffects", "sticker", "/api/message/effects", map[string]any{
		"effect_ids": effectIDs,
	})
}

// GetPersonalizedStickerListParams has no fields: the JS function takes no arguments.
type GetPersonalizedStickerListParams struct{}

// GetPersonalizedStickerList ports zca-js sticker.getPersonalizedStickerList.
// GET {sticker}/api/message/sticker/personalized/list (cmd 11745)
func (a *API) GetPersonalizedStickerList(ctx context.Context, _ GetPersonalizedStickerListParams) (Raw, error) {
	return a.stickerImeiGet(ctx, "getPersonalizedStickerList", "/api/message/sticker/personalized/list")
}

// GetRecommendedStickersParams has no fields: the JS function takes no arguments.
type GetRecommendedStickersParams struct{}

// GetRecommendedStickers ports zca-js sticker.getRecommendedStickers.
// GET {sticker}/api/message/sticker/recommended (cmd 11748)
// The request carries no encrypted params.
func (a *API) GetRecommendedStickers(ctx context.Context, _ GetRecommendedStickersParams) (Raw, error) {
	return a.do(ctx, req{Op: "getRecommendedStickers", Service: "sticker",
		Path: "/api/message/sticker/recommended", Method: http.MethodGet, NoParams: true})
}

// GetStickerCategoriesV2Params has no fields: the JS function takes no arguments.
type GetStickerCategoriesV2Params struct{}

// GetStickerCategoriesV2 ports zca-js sticker.getStickerCategoriesV2.
// GET {sticker}/api/message/sticker/category/list/v2 (cmd 12020)
// JS encrypts the EMPTY STRING (not "{}") as params; that is reproduced here.
func (a *API) GetStickerCategoriesV2(ctx context.Context, _ GetStickerCategoriesV2Params) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	key, err := base64.StdEncoding.DecodeString(a.sess.SecretKey)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: getStickerCategoriesV2: decode secret key: %w", err)
	}
	enc, err := EncodeAESCBC(key, "", false)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: getStickerCategoriesV2: encrypt params: %w", err)
	}
	return a.do(ctx, req{Op: "getStickerCategoriesV2", Service: "sticker",
		Path: "/api/message/sticker/category/list/v2", Method: http.MethodGet,
		NoParams: true, Query: map[string]any{"params": enc}})
}

// GetStickerCategoryDataParams: Cid is the sticker category ID.
type GetStickerCategoryDataParams struct {
	Cid int64 `json:"cid"`
}

// GetStickerCategoryData ports zca-js sticker.getStickerCategoryData.
// GET {sticker}/api/message/sticker/category/detail (cmd 11156)
func (a *API) GetStickerCategoryData(ctx context.Context, p GetStickerCategoryDataParams) (Raw, error) {
	return a.get(ctx, "getStickerCategoryData", "sticker", "/api/message/sticker/category/detail", map[string]any{
		"cid": p.Cid,
	})
}

// GetStickerCategoryDetailParams: CateID is the sticker category ID.
type GetStickerCategoryDetailParams struct {
	CateID int64 `json:"cateId"`
}

// GetStickerCategoryDetail ports zca-js sticker.getStickerCategoryDetail.
// GET {sticker}/api/message/sticker/category/sticker_detail
func (a *API) GetStickerCategoryDetail(ctx context.Context, p GetStickerCategoryDetailParams) (Raw, error) {
	return a.get(ctx, "getStickerCategoryDetail", "sticker", "/api/message/sticker/category/sticker_detail", map[string]any{
		"cid": p.CateID,
	})
}

// GetStickerHelloParams has no fields: the JS function takes no arguments.
type GetStickerHelloParams struct{}

// GetStickerHello ports zca-js sticker.getStickerHello.
// GET {sticker}/api/message/sticker/suggestion (cmd 11751)
// Like JS, a response whose data is a JSON-encoded string is parsed once more;
// if that inner string is not valid JSON the string is returned as-is.
func (a *API) GetStickerHello(ctx context.Context, _ GetStickerHelloParams) (Raw, error) {
	raw, err := a.stickerImeiGet(ctx, "getStickerHello", "/api/message/sticker/suggestion")
	if err != nil {
		return nil, err
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && json.Valid([]byte(s)) {
		return Raw(s), nil
	}
	return raw, nil
}

// GetStickerSuggestKeywordsParams has no fields: the JS function takes no arguments.
type GetStickerSuggestKeywordsParams struct{}

// GetStickerSuggestKeywords ports zca-js sticker.getStickerSuggestKeywords.
// GET {sticker}/api/message/sticker/suggest/keywords (cmd 11740)
func (a *API) GetStickerSuggestKeywords(ctx context.Context, _ GetStickerSuggestKeywordsParams) (Raw, error) {
	return a.stickerImeiGet(ctx, "getStickerSuggestKeywords", "/api/message/sticker/suggest/keywords")
}

// GetStickerSuggestionParams: Gif defaults to 1, Guggy to 0.
type GetStickerSuggestionParams struct {
	Keyword string `json:"keyword"`
	Gif     *int   `json:"gif"`
	Guggy   *int   `json:"guggy"`
}

// GetStickerSuggestion ports zca-js sticker.getStickerSuggestion.
// GET {sticker}/api/message/sticker/suggest/stickers (cmd 11741)
func (a *API) GetStickerSuggestion(ctx context.Context, p GetStickerSuggestionParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return a.get(ctx, "getStickerSuggestion", "sticker", "/api/message/sticker/suggest/stickers", map[string]any{
		"keyword": p.Keyword,
		"gif":     stickerIntOr(p.Gif, 1),
		"guggy":   stickerIntOr(p.Guggy, 0),
		"imei":    a.sess.IMEI,
	})
}

// GetStickersParams: Keyword is required.
type GetStickersParams struct {
	Keyword string `json:"keyword"`
}

// GetStickers ports zca-js sticker.getStickers.
// GET {sticker}/api/message/sticker/suggest/stickers
// Like JS, the response is reduced to a JSON array of the sticker IDs found
// in `sugg_sticker` (sugg_gif / sugg_guggy are ignored).
func (a *API) GetStickers(ctx context.Context, p GetStickersParams) (Raw, error) {
	if p.Keyword == "" {
		return nil, fmt.Errorf("zalo_personal: getStickers: missing keyword")
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	raw, err := a.get(ctx, "getStickers", "sticker", "/api/message/sticker/suggest/stickers", map[string]any{
		"keyword": p.Keyword,
		"gif":     1,
		"guggy":   0,
		"imei":    a.sess.IMEI,
	})
	if err != nil {
		return nil, err
	}
	var suggestions struct {
		SuggSticker []struct {
			StickerID json.RawMessage `json:"sticker_id"`
		} `json:"sugg_sticker"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &suggestions); err != nil {
			return nil, fmt.Errorf("zalo_personal: getStickers: parse response: %w", err)
		}
	}
	ids := make([]json.RawMessage, 0, len(suggestions.SuggSticker))
	for _, s := range suggestions.SuggSticker {
		if len(s.StickerID) == 0 {
			continue
		}
		ids = append(ids, s.StickerID)
	}
	return json.Marshal(ids)
}

// GetStickersDetailParams: StickerIds is one sticker ID or a list of them.
type GetStickersDetailParams struct {
	StickerIds stickerIDList `json:"stickerIds"`
}

// stickerIDList decodes a JSON number or an array of numbers.
type stickerIDList []int64

func (l *stickerIDList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		var ids []int64
		if err := json.Unmarshal(data, &ids); err != nil {
			return err
		}
		*l = ids
		return nil
	}
	var id int64
	if err := json.Unmarshal(data, &id); err != nil {
		return err
	}
	*l = []int64{id}
	return nil
}

// GetStickersDetail ports zca-js sticker.getStickersDetail.
// GET {sticker}/api/message/sticker/sticker_detail (one request per sticker ID)
// Returns a JSON array of the details; like JS (Promise.allSettled), stickers
// whose request fails are left out. JS fires the requests concurrently, the
// Go port sends them one after another.
func (a *API) GetStickersDetail(ctx context.Context, p GetStickersDetailParams) (Raw, error) {
	if len(p.StickerIds) == 0 {
		return nil, fmt.Errorf("zalo_personal: getStickersDetail: missing sticker id")
	}
	stickers := make([]json.RawMessage, 0, len(p.StickerIds))
	for _, id := range p.StickerIds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, err := a.get(ctx, "getStickersDetail", "sticker", "/api/message/sticker/sticker_detail", map[string]any{
			"sid": id,
		})
		if err != nil {
			continue
		}
		if len(raw) == 0 {
			raw = Raw("null")
		}
		stickers = append(stickers, raw)
	}
	return json.Marshal(stickers)
}

// GetTenorStickerMappingParams has no fields: the JS function takes no arguments.
type GetTenorStickerMappingParams struct{}

// GetTenorStickerMapping ports zca-js sticker.getTenorStickerMapping.
// GET {sticker}/api/message/sticker/tenor/mapping (cmd 12015)
func (a *API) GetTenorStickerMapping(ctx context.Context, _ GetTenorStickerMappingParams) (Raw, error) {
	return a.stickerImeiGet(ctx, "getTenorStickerMapping", "/api/message/sticker/tenor/mapping")
}

// GetTrendingGifsParams: Offset defaults to 0, Limit to 10.
type GetTrendingGifsParams struct {
	Offset int  `json:"offset"`
	Limit  *int `json:"limit"`
}

// GetTrendingGifs ports zca-js sticker.getTrendingGifs.
// GET {sticker}/api/message/giphy/trending (cmd 11296)
func (a *API) GetTrendingGifs(ctx context.Context, p GetTrendingGifsParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return a.get(ctx, "getTrendingGifs", "sticker", "/api/message/giphy/trending", map[string]any{
		"offset": p.Offset,
		"limit":  stickerIntOr(p.Limit, 10),
		"imei":   a.sess.IMEI,
	})
}

// SearchGifsParams: Offset defaults to 0, Limit to 10.
type SearchGifsParams struct {
	Keyword string `json:"keyword"`
	Offset  int    `json:"offset"`
	Limit   *int   `json:"limit"`
}

// SearchGifs ports zca-js sticker.searchGifs.
// GET {sticker}/api/message/giphy/search (cmd 11297)
func (a *API) SearchGifs(ctx context.Context, p SearchGifsParams) (Raw, error) {
	return a.get(ctx, "searchGifs", "sticker", "/api/message/giphy/search", map[string]any{
		"keyword": p.Keyword,
		"offset":  p.Offset,
		"limit":   stickerIntOr(p.Limit, 10),
	})
}

// SearchGuggyGifsParams: Limit defaults to 10.
type SearchGuggyGifsParams struct {
	Keyword string `json:"keyword"`
	Limit   *int   `json:"limit"`
}

// SearchGuggyGifs ports zca-js sticker.searchGuggyGifs.
// GET {sticker}/api/message/guggy/search (cmd 11750)
func (a *API) SearchGuggyGifs(ctx context.Context, p SearchGuggyGifsParams) (Raw, error) {
	return a.get(ctx, "searchGuggyGifs", "sticker", "/api/message/guggy/search", map[string]any{
		"keyword": p.Keyword,
		"limit":   stickerIntOr(p.Limit, 10),
	})
}

// SearchStickerParams: Limit defaults to 50.
type SearchStickerParams struct {
	Keyword string `json:"keyword"`
	Limit   *int   `json:"limit"`
}

// SearchSticker ports zca-js sticker.searchSticker.
// GET {sticker}/api/message/sticker/search
func (a *API) SearchSticker(ctx context.Context, p SearchStickerParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return a.get(ctx, "searchSticker", "sticker", "/api/message/sticker/search", map[string]any{
		"keyword": p.Keyword,
		"limit":   stickerIntOr(p.Limit, 50),
		"srcType": 0,
		"imei":    a.sess.IMEI,
	})
}

// UpdatePersonalizedStickerListParams: Version defaults to 0.
type UpdatePersonalizedStickerListParams struct {
	StickerCateIds []int64 `json:"stickerCateIds"`
	Version        int     `json:"version"`
}

// UpdatePersonalizedStickerList ports zca-js sticker.updatePersonalizedStickerList.
// GET {sticker}/api/message/sticker/personalized/update (cmd 11746)
func (a *API) UpdatePersonalizedStickerList(ctx context.Context, p UpdatePersonalizedStickerListParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	var cates any // a missing list is omitted, like a JS undefined
	if p.StickerCateIds != nil {
		cates = p.StickerCateIds
	}
	return a.get(ctx, "updatePersonalizedStickerList", "sticker", "/api/message/sticker/personalized/update", map[string]any{
		"version":       p.Version,
		"sticker_cates": cates,
		"imei":          a.sess.IMEI,
	})
}
