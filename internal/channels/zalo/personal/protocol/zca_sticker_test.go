package protocol

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func stickerInt(v int) *int { return &v }

func TestStickerAPIs_WireFormat(t *testing.T) {
	tests := []struct {
		name   string
		call   func(ctx context.Context, a *API) (Raw, error)
		path   string
		params string // canonical JSON of the decrypted params ("null" = none)
	}{
		{"getAIStickerList", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetAIStickerList(ctx, GetAIStickerListParams{})
		}, "/api/message/sticker/ai/list", `{"imei":"imei-test"}`},
		{"getDefaultGuggyGifs default", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetDefaultGuggyGifs(ctx, GetDefaultGuggyGifsParams{})
		}, "/api/message/guggy/default", `{"limit":10}`},
		{"getDefaultGuggyGifs explicit", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetDefaultGuggyGifs(ctx, GetDefaultGuggyGifsParams{Limit: stickerInt(0)})
		}, "/api/message/guggy/default", `{"limit":0}`},
		{"getGifCategories", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetGifCategories(ctx, GetGifCategoriesParams{})
		}, "/api/message/giphy/cates", `{"limit":10,"offset":0}`},
		{"getGifDictionaries", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetGifDictionaries(ctx, GetGifDictionariesParams{Offset: 5, Limit: stickerInt(3)})
		}, "/api/message/giphy/dicts", `{"limit":3,"offset":5}`},
		{"getGifsByCategory", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetGifsByCategory(ctx, GetGifsByCategoryParams{CateID: 7})
		}, "/api/message/giphy/gifs", `{"cate_id":7,"limit":10,"offset":0}`},
		{"getGifsByDictionary", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetGifsByDictionary(ctx, GetGifsByDictionaryParams{DicID: 9, Offset: 2})
		}, "/api/message/giphy/gifsbydict", `{"dic_id":9,"limit":10,"offset":2}`},
		{"getMessageEffectById number", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetMessageEffectById(ctx, GetMessageEffectByIdParams{ID: json.RawMessage(`12`)})
		}, "/api/message/effect/get", `{"id":12,"size":130}`},
		{"getMessageEffectById string", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetMessageEffectById(ctx, GetMessageEffectByIdParams{ID: json.RawMessage(`"12"`), Size: stickerInt(64)})
		}, "/api/message/effect/get", `{"id":"12","size":64}`},
		{"getMessageEffects default", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetMessageEffects(ctx, GetMessageEffectsParams{})
		}, "/api/message/effects", `{"effect_ids":[1]}`},
		{"getMessageEffects single", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetMessageEffects(ctx, GetMessageEffectsParams{EffectIds: json.RawMessage(`4`)})
		}, "/api/message/effects", `{"effect_ids":[4]}`},
		{"getMessageEffects list", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetMessageEffects(ctx, GetMessageEffectsParams{EffectIds: json.RawMessage(`[2,3]`)})
		}, "/api/message/effects", `{"effect_ids":[2,3]}`},
		{"getPersonalizedStickerList", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetPersonalizedStickerList(ctx, GetPersonalizedStickerListParams{})
		}, "/api/message/sticker/personalized/list", `{"imei":"imei-test"}`},
		{"getRecommendedStickers", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetRecommendedStickers(ctx, GetRecommendedStickersParams{})
		}, "/api/message/sticker/recommended", `null`},
		{"getStickerCategoriesV2", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickerCategoriesV2(ctx, GetStickerCategoriesV2Params{})
		}, "/api/message/sticker/category/list/v2", `null`},
		{"getStickerCategoryData", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickerCategoryData(ctx, GetStickerCategoryDataParams{Cid: 11})
		}, "/api/message/sticker/category/detail", `{"cid":11}`},
		{"getStickerCategoryDetail", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickerCategoryDetail(ctx, GetStickerCategoryDetailParams{CateID: 12})
		}, "/api/message/sticker/category/sticker_detail", `{"cid":12}`},
		{"getStickerHello", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickerHello(ctx, GetStickerHelloParams{})
		}, "/api/message/sticker/suggestion", `{"imei":"imei-test"}`},
		{"getStickerSuggestKeywords", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickerSuggestKeywords(ctx, GetStickerSuggestKeywordsParams{})
		}, "/api/message/sticker/suggest/keywords", `{"imei":"imei-test"}`},
		{"getStickerSuggestion default", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickerSuggestion(ctx, GetStickerSuggestionParams{Keyword: "hi"})
		}, "/api/message/sticker/suggest/stickers", `{"gif":1,"guggy":0,"imei":"imei-test","keyword":"hi"}`},
		{"getStickerSuggestion explicit", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickerSuggestion(ctx, GetStickerSuggestionParams{Keyword: "hi", Gif: stickerInt(0), Guggy: stickerInt(1)})
		}, "/api/message/sticker/suggest/stickers", `{"gif":0,"guggy":1,"imei":"imei-test","keyword":"hi"}`},
		{"getStickers", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickers(ctx, GetStickersParams{Keyword: "hello"})
		}, "/api/message/sticker/suggest/stickers", `{"gif":1,"guggy":0,"imei":"imei-test","keyword":"hello"}`},
		{"getStickersDetail", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetStickersDetail(ctx, GetStickersDetailParams{StickerIds: stickerIDList{55}})
		}, "/api/message/sticker/sticker_detail", `{"sid":55}`},
		{"getTenorStickerMapping", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetTenorStickerMapping(ctx, GetTenorStickerMappingParams{})
		}, "/api/message/sticker/tenor/mapping", `{"imei":"imei-test"}`},
		{"getTrendingGifs", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetTrendingGifs(ctx, GetTrendingGifsParams{})
		}, "/api/message/giphy/trending", `{"imei":"imei-test","limit":10,"offset":0}`},
		{"searchGifs", func(ctx context.Context, a *API) (Raw, error) {
			return a.SearchGifs(ctx, SearchGifsParams{Keyword: "cat"})
		}, "/api/message/giphy/search", `{"keyword":"cat","limit":10,"offset":0}`},
		{"searchGuggyGifs", func(ctx context.Context, a *API) (Raw, error) {
			return a.SearchGuggyGifs(ctx, SearchGuggyGifsParams{Keyword: "cat"})
		}, "/api/message/guggy/search", `{"keyword":"cat","limit":10}`},
		{"searchSticker", func(ctx context.Context, a *API) (Raw, error) {
			return a.SearchSticker(ctx, SearchStickerParams{Keyword: "cat"})
		}, "/api/message/sticker/search", `{"imei":"imei-test","keyword":"cat","limit":50,"srcType":0}`},
		{"updatePersonalizedStickerList", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdatePersonalizedStickerList(ctx, UpdatePersonalizedStickerListParams{StickerCateIds: []int64{1, 2}})
		}, "/api/message/sticker/personalized/update", `{"imei":"imei-test","sticker_cates":[1,2],"version":0}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, tc.call)
			if c.Method != http.MethodGet {
				t.Errorf("method = %s, want GET", c.Method)
			}
			if c.Path != tc.path {
				t.Errorf("path = %s, want %s", c.Path, tc.path)
			}
			if got := paramsJSON(t, c); got != tc.params {
				t.Errorf("params = %s, want %s", got, tc.params)
			}
		})
	}
}

func TestStickerNoParamsVariants(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.GetRecommendedStickers(ctx, GetRecommendedStickersParams{})
	})
	if c.Query.Has("params") {
		t.Error("getRecommendedStickers must not send params")
	}

	// JS encrypts the empty string: params is present and decrypts to "".
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.GetStickerCategoriesV2(ctx, GetStickerCategoriesV2Params{})
	})
	enc := c.Query.Get("params")
	if enc == "" {
		t.Fatal("getStickerCategoriesV2 must send an encrypted empty params")
	}
	plain, err := DecodeAESCBC([]byte("0123456789abcdef"), enc)
	if err != nil || len(plain) != 0 {
		t.Errorf("params decrypts to %q (err %v), want empty", plain, err)
	}
}

func TestStickerResponseShaping(t *testing.T) {
	f, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["sticker"] = []string{f.srv.URL}
	a := NewAPI(sess, nil)
	ctx := context.Background()

	f.handle = func(path string, params map[string]any) (any, int) {
		switch path {
		case "/api/message/sticker/suggest/stickers":
			return map[string]any{"sugg_sticker": []map[string]any{{"sticker_id": 10}, {"sticker_id": 20}}, "sugg_gif": []int{1}}, 0
		case "/api/message/sticker/sticker_detail":
			if params["sid"] == float64(2) {
				return nil, 114
			}
			return map[string]any{"id": params["sid"]}, 0
		case "/api/message/sticker/suggestion":
			return `{"stickers":[1]}`, 0
		}
		return nil, 0
	}

	raw, err := a.GetStickers(ctx, GetStickersParams{Keyword: "x"})
	if err != nil || string(raw) != `[10,20]` {
		t.Errorf("GetStickers = %s, %v", raw, err)
	}

	raw, err = a.GetStickersDetail(ctx, GetStickersDetailParams{StickerIds: stickerIDList{1, 2, 3}})
	if err != nil || string(raw) != `[{"id":1},{"id":3}]` {
		t.Errorf("GetStickersDetail = %s, %v (failed stickers must be skipped)", raw, err)
	}

	raw, err = a.GetStickerHello(ctx, GetStickerHelloParams{})
	if err != nil || string(raw) != `{"stickers":[1]}` {
		t.Errorf("GetStickerHello = %s, %v (string data must be parsed)", raw, err)
	}

	f.handle = func(string, map[string]any) (any, int) { return "not json", 0 }
	raw, err = a.GetStickerHello(ctx, GetStickerHelloParams{})
	if err != nil || string(raw) != `"not json"` {
		t.Errorf("GetStickerHello non-JSON string = %s, %v", raw, err)
	}

	f.handle = func(string, map[string]any) (any, int) { return map[string]any{}, 0 }
	raw, err = a.GetStickers(ctx, GetStickersParams{Keyword: "x"})
	if err != nil || string(raw) != `[]` {
		t.Errorf("GetStickers without suggestions = %s, %v", raw, err)
	}
}

func TestStickerValidationAndDynamicCall(t *testing.T) {
	a := NewAPI(NewSession(), nil)
	ctx := context.Background()
	if _, err := a.GetStickers(ctx, GetStickersParams{}); err == nil || !strings.Contains(err.Error(), "missing keyword") {
		t.Errorf("GetStickers without keyword: %v", err)
	}
	if _, err := a.GetStickersDetail(ctx, GetStickersDetailParams{}); err == nil || !strings.Contains(err.Error(), "missing sticker id") {
		t.Errorf("GetStickersDetail without ids: %v", err)
	}
	if _, err := a.Call(ctx, "getStickersDetail", json.RawMessage(`{"stickerIds":[]}`)); err == nil {
		t.Error("getStickersDetail with an empty list must fail")
	}

	// Dynamic call: a single number is accepted for stickerIds / effectIds.
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "getStickersDetail", json.RawMessage(`{"stickerIds":77}`))
	})
	if c.Params["sid"] != float64(77) {
		t.Errorf("sid = %v", c.Params["sid"])
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "searchSticker", json.RawMessage(`{"keyword":"k","limit":5}`))
	})
	if c.Params["limit"] != float64(5) || c.Params["keyword"] != "k" {
		t.Errorf("searchSticker params = %v", c.Params)
	}
	c = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "updatePersonalizedStickerList", json.RawMessage(`{"version":3}`))
	})
	if _, ok := c.Params["sticker_cates"]; ok || c.Params["version"] != float64(3) {
		t.Errorf("updatePersonalizedStickerList params = %v", c.Params)
	}
}

func TestStickerDomainComplete(t *testing.T) {
	want := []string{
		"getAIStickerList", "getDefaultGuggyGifs", "getGifCategories", "getGifDictionaries",
		"getGifsByCategory", "getGifsByDictionary", "getMessageEffectById", "getMessageEffects",
		"getPersonalizedStickerList", "getRecommendedStickers", "getStickerCategoriesV2",
		"getStickerCategoryData", "getStickerCategoryDetail", "getStickerHello",
		"getStickerSuggestKeywords", "getStickerSuggestion", "getStickers", "getStickersDetail",
		"getTenorStickerMapping", "getTrendingGifs", "searchGifs", "searchGuggyGifs",
		"searchSticker", "updatePersonalizedStickerList",
	}
	if got := APIDomains()["sticker"]; !reflect.DeepEqual(got, want) {
		t.Errorf("sticker domain = %v\nwant %v", got, want)
	}
}
