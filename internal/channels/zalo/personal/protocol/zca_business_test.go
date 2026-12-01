package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func bizInt(v int) *int { return &v }

func bizFake(t *testing.T) (*fakeZalo, *API) {
	t.Helper()
	f, sess := newFakeZalo(t)
	for _, k := range []string{"profile", "file", "catalog", "label", "zimsg", "quick_message", "auto_reply"} {
		sess.LoginInfo.ZpwServiceMapV3.All[k] = []string{f.srv.URL}
	}
	return f, NewAPI(sess, nil)
}

func bizTempImage(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(p, []byte("JPEGDATA!!"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBusiness_Endpoints(t *testing.T) {
	type tc struct {
		name   string
		call   func(ctx context.Context, a *API) (Raw, error)
		method string
		path   string
		params string // expected params as JSON; "" = skip exact compare
	}
	cases := []tc{
		{"addConversationLabel", func(ctx context.Context, a *API) (Raw, error) {
			return a.AddConversationLabel(ctx, AddConversationLabelParams{Text: "VIP", Color: 3, Emoji: "x", Conversations: []string{"u1", "g2"}})
		}, "POST", "/api/convlabel/manage/add", `{"add":["u1","g2"],"labelInfo":"{\"text\":\"VIP\",\"color\":3,\"emoji\":\"x\"}"}`},
		{"addConversationLabel defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.AddConversationLabel(ctx, AddConversationLabelParams{Text: "VIP", Color: 3})
		}, "POST", "/api/convlabel/manage/add", `{"add":[],"labelInfo":"{\"text\":\"VIP\",\"color\":3}"}`},
		{"updateConversationLabelItem", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateConversationLabelItem(ctx, UpdateConversationLabelItemParams{ID: 7, Text: "A", Color: 1, Offset: 2, Add: []string{"u1"}})
		}, "POST", "/api/convlabel/manage/update", `{"add":["u1"],"labelInfo":"{\"id\":7,\"text\":\"A\",\"color\":1,\"offset\":2}","remove":[]}`},
		{"deleteConversationLabel", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteConversationLabel(ctx, DeleteConversationLabelParams{LabelIDs: bizList{json.Number("5"), json.Number("6")}})
		}, "POST", "/api/convlabel/manage/delete", `{"labelIds":[5,6]}`},
		{"reorderConversationLabels", func(ctx context.Context, a *API) (Raw, error) {
			return a.ReorderConversationLabels(ctx, ReorderConversationLabelsParams{Items: []ReorderConversationLabelEntry{{ID: 2, Offset: 0}, {ID: 1, Offset: 1}}})
		}, "POST", "/api/convlabel/manage/reorder", `{"lsLabelInfo":"[{\"id\":2,\"offset\":0},{\"id\":1,\"offset\":1}]"}`},
		{"getLabels", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetLabels(ctx, GetLabelsParams{})
		}, "GET", "/api/convlabel/get", `{"imei":"imei-test"}`},
		{"updateLabels", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateLabels(ctx, UpdateLabelsParams{LabelData: []map[string]any{{"id": 1}}, Version: 4})
		}, "POST", "/api/convlabel/update", `{"imei":"imei-test","labelData":"[{\"id\":1}]","version":4}`},

		{"addQuickMessage", func(ctx context.Context, a *API) (Raw, error) {
			return a.AddQuickMessage(ctx, AddQuickMessageParams{Keyword: "hi", Title: "Hello"})
		}, "GET", "/api/quickmessage/create", `{"imei":"imei-test","keyword":"hi","message":{"params":"","title":"Hello"},"type":0}`},
		{"updateQuickMessage", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateQuickMessage(ctx, UpdateQuickMessageParams{ItemID: 9, Keyword: "hi", Title: "Hello"})
		}, "GET", "/api/quickmessage/update", `{"itemId":9,"keyword":"hi","message":{"params":"","title":"Hello"},"type":0}`},
		{"removeQuickMessage", func(ctx context.Context, a *API) (Raw, error) {
			return a.RemoveQuickMessage(ctx, RemoveQuickMessageParams{ItemIDs: bizList{json.Number("3")}})
		}, "GET", "/api/quickmessage/delete", `{"itemIds":[3]}`},
		{"getQuickMessageList", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetQuickMessageList(ctx, GetQuickMessageListParams{})
		}, "GET", "/api/quickmessage/list", `{"imei":"imei-test","lang":0,"version":0}`},

		{"createAutoReply scope 2", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateAutoReply(ctx, CreateAutoReplyParams{Content: "away", IsEnable: true, StartTime: 10, EndTime: 20, Scope: 2, Uids: bizList{"u1"}})
		}, "POST", "/api/autoreply/create", `{"cliLang":"vi","content":"away","enable":true,"endTime":20,"recurrence":["RRULE:FREQ=DAILY;"],"scope":2,"startTime":10,"uids":["u1"]}`},
		{"createAutoReply scope 0 drops uids", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateAutoReply(ctx, CreateAutoReplyParams{Content: "away", StartTime: 10, EndTime: 20, Scope: 0, Uids: bizList{"u1"}})
		}, "POST", "/api/autoreply/create", `{"cliLang":"vi","content":"away","enable":false,"endTime":20,"recurrence":["RRULE:FREQ=DAILY;"],"scope":0,"startTime":10,"uids":[]}`},
		{"updateAutoReply", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateAutoReply(ctx, UpdateAutoReplyParams{ID: 5, Content: "away", IsEnable: true, StartTime: 10, EndTime: 20, Scope: 3, Uids: bizList{"u1", "u2"}})
		}, "POST", "/api/autoreply/update", `{"cliLang":"vi","content":"away","enable":true,"endTime":20,"id":5,"recurrence":["RRULE:FREQ=DAILY;"],"scope":3,"startTime":10,"uids":["u1","u2"]}`},
		{"deleteAutoReply", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteAutoReply(ctx, DeleteAutoReplyParams{ID: 5})
		}, "POST", "/api/autoreply/delete", `{"cliLang":"vi","id":5}`},
		{"getAutoReplyList", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetAutoReplyList(ctx, GetAutoReplyListParams{})
		}, "GET", "/api/autoreply/list", `{"cliLang":"vi","version":0}`},

		{"createBankAccount", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateBankAccount(ctx, CreateBankAccountParams{BinBank: 970436, NumAccBank: "0123", NameAccBank: "Nguyễn Văn Đức"})
		}, "POST", "/api/transfer/create", `{"bank_number":"0123","bin":970436,"holder_name":"NGUYEN VAN DUC","language":"vi"}`},
		{"updateBankAccount short name omitted", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateBankAccount(ctx, UpdateBankAccountParams{AccountID: 11, BinBank: 970436, NumAccBank: "0123", NameAccBank: "An"})
		}, "POST", "/api/transfer/update", `{"account_id":11,"bank_number":"0123","bin":970436,"language":"vi"}`},
		{"deleteBankAccount", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteBankAccount(ctx, DeleteBankAccountParams{AccountID: 11, IsDefault: true})
		}, "POST", "/api/transfer/delete", `{"account_id":11,"is_default":true,"language":"vi"}`},
		{"getListBank", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListBank(ctx, GetListBankParams{})
		}, "GET", "/api/transfer/conf", `{}`},
		{"getListBankAccount defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListBankAccount(ctx, GetListBankAccountParams{})
		}, "GET", "/api/transfer/list", `{"limit":20,"page":0}`},
		{"getListBankAccount explicit", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetListBankAccount(ctx, GetListBankAccountParams{Page: bizInt(2), Limit: bizInt(5)})
		}, "GET", "/api/transfer/list", `{"limit":5,"page":2}`},

		{"createCatalog", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateCatalog(ctx, CreateCatalogParams{CatalogName: "Shoes"})
		}, "POST", "/api/prodcatalog/catalog/create", `{"catalog_name":"Shoes","catalog_photo":""}`},
		{"updateCatalog", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateCatalog(ctx, UpdateCatalogParams{CatalogID: "c1", CatalogName: "Shoes"})
		}, "POST", "/api/prodcatalog/catalog/update", `{"catalog_id":"c1","catalog_name":"Shoes","catalog_photo":""}`},
		{"deleteCatalog", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteCatalog(ctx, DeleteCatalogParams{CatalogID: "c1"})
		}, "POST", "/api/prodcatalog/catalog/delete", `{"catalog_id":"c1"}`},
		{"registerCatalog", func(ctx context.Context, a *API) (Raw, error) {
			return a.RegisterCatalog(ctx, RegisterCatalogParams{Enable: true})
		}, "POST", "/api/prodcatalog/catalog/register", `{"enable":1}`},
		{"getCatalogList defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetCatalogList(ctx, GetCatalogListParams{})
		}, "POST", "/api/prodcatalog/catalog/list", `{"last_product_id":-1,"limit":20,"page":0,"version_list_catalog":0}`},
		{"getProductCatalogList defaults", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetProductCatalogList(ctx, GetProductCatalogListParams{CatalogID: "c1"})
		}, "POST", "/api/prodcatalog/product/list", `{"catalog_id":"c1","last_product_id":-1,"limit":100,"page":0,"version_catalog":0}`},
		{"getProductCatalogList explicit", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetProductCatalogList(ctx, GetProductCatalogListParams{CatalogID: "c1", Limit: bizInt(10), VersionCatalog: bizInt(3), LastProductID: "p9", Page: bizInt(1)})
		}, "POST", "/api/prodcatalog/product/list", `{"catalog_id":"c1","last_product_id":"p9","limit":10,"page":1,"version_catalog":3}`},
		{"getProductDetail", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetProductDetail(ctx, GetProductDetailParams{ProductID: "p1"})
		}, "POST", "/api/prodcatalog/product/view", `{"product_id":"p1"}`},
		{"createProductCatalog", func(ctx context.Context, a *API) (Raw, error) {
			return a.CreateProductCatalog(ctx, CreateProductCatalogParams{CatalogID: "c1", ProductName: "Boot", Price: "100", Description: "d", ProductPhotos: []string{"http://x/1.jpg"}})
		}, "POST", "/api/prodcatalog/product/create", ""},
		{"updateProductCatalog", func(ctx context.Context, a *API) (Raw, error) {
			return a.UpdateProductCatalog(ctx, UpdateProductCatalogParams{CatalogID: "c1", ProductID: "p1", ProductName: "Boot", Price: "100", Description: "d", CreateTime: 1700000000000})
		}, "POST", "/api/prodcatalog/product/update", `{"catalog_id":"c1","create_time":1700000000000,"currency_unit":"₫","description":"d","price":"100","product_id":"p1","product_name":"Boot","product_photos":[]}`},
		{"deleteProductCatalog", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteProductCatalog(ctx, DeleteProductCatalogParams{ProductIDs: bizList{"p1", "p2"}, CatalogID: "c1"})
		}, "POST", "/api/prodcatalog/product/mdelete", `{"catalog_id":"c1","product_ids":["p1","p2"]}`},
		{"deleteSingleProduct", func(ctx context.Context, a *API) (Raw, error) {
			return a.DeleteSingleProduct(ctx, DeleteSingleProductParams{ProductID: "p1", CatalogID: "c1"})
		}, "POST", "/api/prodcatalog/product/delete", `{"catalog_id":"c1","product_id":"p1"}`},

		{"blockOA", func(ctx context.Context, a *API) (Raw, error) {
			return a.BlockOA(ctx, BlockOAParams{OaID: "oa1"})
		}, "POST", "/api/social/oa/block", `{"oaid":"oa1"}`},
		{"unblockOA", func(ctx context.Context, a *API) (Raw, error) {
			return a.UnblockOA(ctx, UnblockOAParams{OaID: "oa1"})
		}, "POST", "/api/social/oa/unblock", `{"oaid":"oa1"}`},
		{"convertOAIds", func(ctx context.Context, a *API) (Raw, error) {
			return a.ConvertOAIds(ctx, ConvertOAIdsParams{OaIDs: bizList{"oa1", json.Number("42")}})
		}, "GET", "/api/social/oa/convertid", `{"oa_ids":["oa1","42"]}`},
		{"getBizAccount", func(ctx context.Context, a *API) (Raw, error) {
			return a.GetBizAccount(ctx, GetBizAccountParams{FriendID: "f1"})
		}, "POST", "/api/social/friend/get-bizacc", `{"fid":"f1"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := callAndCapture(t, c.call)
			if got.Method != c.method || got.Path != c.path {
				t.Errorf("request = %s %s, want %s %s", got.Method, got.Path, c.method, c.path)
			}
			if c.params != "" {
				if pj := paramsJSON(t, got); pj != c.params {
					t.Errorf("params = %s\nwant     %s", pj, c.params)
				}
			}
		})
	}
}

func TestBusiness_CreateProductCatalogPayload(t *testing.T) {
	got := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.CreateProductCatalog(ctx, CreateProductCatalogParams{CatalogID: "c1", ProductName: "Boot", Price: "100", Description: "d", ProductPhotos: []string{"http://x/1.jpg"}})
	})
	p := got.Params
	if p["product_name"] != "Boot" || p["price"] != "100" || p["description"] != "d" || p["catalog_id"] != "c1" || p["currency_unit"] != "₫" {
		t.Errorf("unexpected params: %v", p)
	}
	if !reflect.DeepEqual(p["product_photos"], []any{"http://x/1.jpg"}) {
		t.Errorf("product_photos = %v", p["product_photos"])
	}
	if ts, ok := p["create_time"].(float64); !ok || ts < 1.6e12 {
		t.Errorf("create_time = %v", p["create_time"])
	}
}

func TestBusiness_UploadProductPhoto(t *testing.T) {
	img := bizTempImage(t)
	got := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.UploadProductPhoto(ctx, UploadProductPhotoParams{FilePath: img, Send2meID: "s2m"})
	})
	if got.Method != http.MethodPost || got.Path != "/api/product/upload/photo" {
		t.Errorf("request = %s %s", got.Method, got.Path)
	}
	p := got.Params
	if p["totalChunk"] != float64(1) || p["chunkId"] != float64(1) || p["featureId"] != float64(1) ||
		p["totalSize"] != float64(10) || p["imei"] != "imei-test" || p["toid"] != "s2m" {
		t.Errorf("unexpected params: %v", p)
	}
	name, _ := p["fileName"].(string)
	if !strings.HasPrefix(name, "Base64_Img_Picker_") || !strings.HasSuffix(name, ".jpg") {
		t.Errorf("fileName = %q", name)
	}
	if _, ok := p["clientId"].(float64); !ok {
		t.Errorf("clientId must be a number: %v", p["clientId"])
	}
	if !bytes.Contains(got.Body, []byte(`name="chunkContent"; filename="undefined"`)) || !bytes.Contains(got.Body, []byte("JPEGDATA!!")) {
		t.Errorf("unexpected multipart body: %s", got.Body)
	}

	// Without send2meId the toid key is omitted (JS undefined).
	got = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.UploadProductPhoto(ctx, UploadProductPhotoParams{FilePath: img})
	})
	if _, has := got.Params["toid"]; has {
		t.Error("toid must be omitted when send2meId is empty")
	}

	_, a := bizFake(t)
	if _, err := a.UploadProductPhoto(context.Background(), UploadProductPhotoParams{}); err == nil {
		t.Error("expected error for missing filePath")
	}
}

func bizUploadHandler(path string, _ map[string]any) (any, int) {
	if path == "/api/product/upload/photo" {
		return map[string]any{"photoId": "ph1", "thumbUrl": "http://t", "hdUrl": "http://hd"}, 0
	}
	return map[string]any{"ok": 1}, 0
}

func TestBusiness_QuickMessageWithMedia(t *testing.T) {
	f, a := bizFake(t)
	f.handle = bizUploadHandler
	img := bizTempImage(t)
	if _, err := a.AddQuickMessage(context.Background(), AddQuickMessageParams{Keyword: "k", Title: "T", FilePath: img}); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.calls[0].Path != "/api/product/upload/photo" {
		t.Fatalf("expected upload then create, got %d calls", len(f.calls))
	}
	c := f.last()
	if c.Method != http.MethodGet || c.Path != "/api/quickmessage/create" || c.Params["type"] != float64(1) {
		t.Errorf("unexpected create call: %s %s %v", c.Method, c.Path, c.Params)
	}
	want := `{"items":[{"hdUrl":"http://hd","height":"","normalUrl":"http://hd","photoId":"ph1","previewThumb":"http://t","rawUrl":"http://hd","thumbUrl":"http://t","title":"","type":0,"width":""}]}`
	if b, _ := json.Marshal(c.Params["media"]); string(b) != want {
		t.Errorf("media = %s\nwant    %s", b, want)
	}

	if _, err := a.UpdateQuickMessage(context.Background(), UpdateQuickMessageParams{ItemID: 4, Keyword: "k", Title: "T", FilePath: img}); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	if c.Path != "/api/quickmessage/update" || c.Params["type"] != float64(1) || c.Params["itemId"] != float64(4) || c.Params["media"] == nil {
		t.Errorf("unexpected update call: %s %v", c.Path, c.Params)
	}
	if _, has := c.Params["imei"]; has {
		t.Error("updateQuickMessage must not send imei")
	}
}

func TestBusiness_ProductCatalogUploadsFiles(t *testing.T) {
	f, a := bizFake(t)
	f.handle = bizUploadHandler
	img := bizTempImage(t)
	if _, err := a.CreateProductCatalog(context.Background(), CreateProductCatalogParams{
		CatalogID: "c1", ProductName: "n", Price: "1", Description: "d",
		ProductPhotos: []string{"http://a"}, FilePaths: []string{img},
	}); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if !reflect.DeepEqual(c.Params["product_photos"], []any{"http://a", "http://hd"}) {
		t.Errorf("product_photos = %v", c.Params["product_photos"])
	}

	six := []string{"1", "2", "3", "4", "5", "6"}
	if _, err := a.CreateProductCatalog(context.Background(), CreateProductCatalogParams{ProductPhotos: six}); err == nil {
		t.Error("expected max-5 error for product_photos")
	}
	if _, err := a.UpdateProductCatalog(context.Background(), UpdateProductCatalogParams{FilePaths: six}); err == nil {
		t.Error("expected max-5 error for files")
	}
}

func TestBusiness_LabelsResponseParsed(t *testing.T) {
	f, a := bizFake(t)
	f.handle = func(string, map[string]any) (any, int) {
		return map[string]any{"labelData": `[{"id":1,"text":"VIP"}]`, "version": 3, "lastUpdateTime": 99, "extra": true}, 0
	}
	for name, fn := range map[string]func() (Raw, error){
		"getLabels": func() (Raw, error) { return a.GetLabels(context.Background(), GetLabelsParams{}) },
		"updateLabels": func() (Raw, error) {
			return a.UpdateLabels(context.Background(), UpdateLabelsParams{LabelData: []any{}, Version: 2})
		},
	} {
		raw, err := fn()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(raw) != `{"labelData":[{"id":1,"text":"VIP"}],"lastUpdateTime":99,"version":3}` {
			t.Errorf("%s result = %s", name, raw)
		}
	}
}

func TestBusiness_GetOAProfile(t *testing.T) {
	f, a := bizFake(t)
	f.handle = func(path string, params map[string]any) (any, int) {
		if path == "/api/social/friend/get-bizacc" {
			return map[string]any{"biz": map[string]any{"desc": "biz desc", "addr": " 1 Street ", "email": "a@b.c",
				"cate": map[string]any{"name": "Retail"}}, "pkgId": 1}, 0
		}
		return map[string]any{"changed_profiles": map[string]any{"555": map[string]any{
			"userId": "555", "displayName": "Shop", "zaloName": "shopzalo", "avatar": "http://a", "type": 5,
			"oaInfo":    `{"group_msg":1,"hotline":{"value":" 1900 "},"appUrl":"zalo://x"}`,
			"oa_status": `{"blocked":1,"enable_dnr":0,"dnr_type":2,"dnr_string":{"vi":"tắt"}}`,
		}}}, 0
	}
	raw, err := a.GetOAProfile(context.Background(), GetOAProfileParams{OaID: " 555_3 "})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(f.calls))
	}
	pc := f.calls[0]
	if pc.Method != http.MethodPost || pc.Path != "/api/social/friend/getprofiles/v2" {
		t.Errorf("profile call = %s %s", pc.Method, pc.Path)
	}
	if pj := paramsJSON(t, pc); pj != `{"avatar_size":240,"friend_pversion_map":["555_0"],"imei":"imei-test","isReqOAInfo":1,"language":"vi","phonebook_version":0,"show_online_status":1}` {
		t.Errorf("profile params = %s", pj)
	}
	bc := f.calls[1]
	if bc.Method != http.MethodPost || bc.Path != "/api/social/friend/get-bizacc" || bc.Params["fid"] != "555" {
		t.Errorf("biz call = %s %s %v", bc.Method, bc.Path, bc.Params)
	}

	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"oaId": "555", "displayName": "Shop", "zaloName": "shopzalo", "username": "555", "avatar": "http://a",
		"cover": "", "globalId": "", "type": float64(5), "isOA": true, "isVerified": true, "isZaloBot": false,
		"isBlocked": true, "isGroupedMsg": true, "description": "biz desc", "category": "Retail",
		"address": "1 Street", "website": "", "hotline": "1900", "openTime": "", "email": "a@b.c", "appUrl": "zalo://x",
	}
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s = %#v, want %#v", k, got[k], v)
		}
	}
	dnr, _ := got["dnrStatus"].(map[string]any)
	if dnr["isBlocked"] != true || dnr["enableDnr"] != false || dnr["dnrType"] != float64(2) || dnr["dnrText"] != "tắt" {
		t.Errorf("dnrStatus = %v", dnr)
	}
	if got["rawProfile"] == nil || got["bizAccount"] == nil || got["oaInfo"] == nil {
		t.Errorf("rawProfile/bizAccount/oaInfo must be present: %v", got)
	}

	// includeBizAccount=false → single call, custom avatar size, bizAccount null.
	f.calls = nil
	no := false
	raw, err = a.GetOAProfile(context.Background(), GetOAProfileParams{OaID: "555", AvatarSize: bizInt(120), IncludeBizAccount: &no})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].Params["avatar_size"] != float64(120) {
		t.Errorf("expected one profile call with avatar_size 120, got %v", f.calls)
	}
	got = nil
	_ = json.Unmarshal(raw, &got)
	if v, has := got["bizAccount"]; !has || v != nil {
		t.Errorf("bizAccount = %v", v)
	}

	if _, err := a.GetOAProfile(context.Background(), GetOAProfileParams{OaID: "  "}); err == nil {
		t.Error("expected error for missing oaId")
	}
}

func TestBusiness_GetOAProfileIgnoresBizError(t *testing.T) {
	f, a := bizFake(t)
	f.handle = func(path string, _ map[string]any) (any, int) {
		if path == "/api/social/friend/get-bizacc" {
			return nil, 114
		}
		return map[string]any{"profiles": map[string]any{"777_0": map[string]any{"userId": "777"}}}, 0
	}
	raw, err := a.GetOAProfile(context.Background(), GetOAProfileParams{OaID: "777"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	if got["oaId"] != "777" || got["displayName"] != "777" || got["isOA"] != false || got["bizAccount"] != nil {
		t.Errorf("unexpected profile: %v", got)
	}
}

func TestBusiness_NormalizeHolderName(t *testing.T) {
	for in, want := range map[string]string{
		"Nguyễn Văn Đức":   "NGUYEN VAN DUC",
		"  trần-thị  b_1 ": "TRAN THI B 1",
		"Nguyên A":        "NGUYEN A",
		"An":               "",
		"":                 "",
		"José Müller":      "JOSE MULLER",
	} {
		if got := normalizeHolderName(in); got != want {
			t.Errorf("normalizeHolderName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBusiness_Validation(t *testing.T) {
	_, a := bizFake(t)
	ctx := context.Background()
	for name, fn := range map[string]func() (Raw, error){
		"deleteConversationLabel": func() (Raw, error) { return a.DeleteConversationLabel(ctx, DeleteConversationLabelParams{}) },
		"removeQuickMessage":      func() (Raw, error) { return a.RemoveQuickMessage(ctx, RemoveQuickMessageParams{}) },
		"deleteProductCatalog":    func() (Raw, error) { return a.DeleteProductCatalog(ctx, DeleteProductCatalogParams{}) },
		"convertOAIds":            func() (Raw, error) { return a.ConvertOAIds(ctx, ConvertOAIdsParams{}) },
		"updateLabels":            func() (Raw, error) { return a.UpdateLabels(ctx, UpdateLabelsParams{}) },
	} {
		if _, err := fn(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestBusiness_DynamicCallScalarOrList(t *testing.T) {
	got := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "removeQuickMessage", json.RawMessage(`{"itemIds": 12}`))
	})
	if pj := paramsJSON(t, got); pj != `{"itemIds":[12]}` {
		t.Errorf("scalar itemIds → %s", pj)
	}
	got = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "createAutoReply", json.RawMessage(`{"content":"x","isEnable":true,"startTime":1,"endTime":2,"scope":2,"uids":"u9"}`))
	})
	if !reflect.DeepEqual(got.Params["uids"], []any{"u9"}) {
		t.Errorf("uids = %v", got.Params["uids"])
	}
	got = callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.Call(ctx, "getCatalogList", nil)
	})
	if got.Params["limit"] != float64(20) || got.Params["last_product_id"] != float64(-1) {
		t.Errorf("getCatalogList defaults = %v", got.Params)
	}
}

func TestBusiness_AllAPIsRegistered(t *testing.T) {
	want := []string{
		"addConversationLabel", "addQuickMessage", "blockOA", "convertOAIds", "createAutoReply",
		"createBankAccount", "createCatalog", "createProductCatalog", "deleteAutoReply", "deleteBankAccount",
		"deleteCatalog", "deleteConversationLabel", "deleteProductCatalog", "deleteSingleProduct",
		"getAutoReplyList", "getBizAccount", "getCatalogList", "getLabels", "getListBank", "getListBankAccount",
		"getOAProfile", "getProductCatalogList", "getProductDetail", "getQuickMessageList", "registerCatalog",
		"removeQuickMessage", "reorderConversationLabels", "unblockOA", "updateAutoReply", "updateBankAccount",
		"updateCatalog", "updateConversationLabelItem", "updateLabels", "updateProductCatalog",
		"updateQuickMessage", "uploadProductPhoto",
	}
	if len(want) != 36 {
		t.Fatalf("expected list has %d names", len(want))
	}
	have := map[string]bool{}
	for _, n := range APIDomains()["business"] {
		have[n] = true
	}
	for _, n := range want {
		if !have[n] {
			t.Errorf("business API %q is not registered", n)
		}
	}
	if len(have) != len(want) {
		t.Errorf("business domain has %d APIs, want %d", len(have), len(want))
	}
}
