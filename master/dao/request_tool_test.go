package dao

import (
	"testing"

	"website-monitor/master/entity"
)

func TestRequesterDraftAndRecords(t *testing.T) {
	cleanup := initAPITestDB(t, "_requester_records")
	defer cleanup()

	daoObj := NewRequestTool()
	tab := &entity.RequestNowList{Id: "tab1", Name: "新建请求", Method: "GET", Time: 100}
	if err := daoObj.SetRequestNowList(tab); err != nil {
		t.Fatal(err)
	}

	draft := &entity.RequestTool{
		ID: "tab1", TabID: "tab1", Name: "登录", Method: "POST", Url: "https://example.com/login",
		Header: map[string]string{"X-T": "1"}, BodyType: "json", BodyJson: `{"a":1}`,
		TimeoutMs: 15000,
	}
	if err := daoObj.SaveDraft(draft); err != nil {
		t.Fatal(err)
	}
	got, err := daoObj.GetDraft("tab1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Method != "POST" || got.Name != "登录" || got.BodyJson != `{"a":1}` || got.Header["X-T"] != "1" {
		t.Fatalf("草稿读取异常: %+v", got)
	}

	// 同一标签执行两次，应生成两条记录，而不是覆盖
	rec1 := &entity.RequestTool{
		ID: "rec1", TabID: "tab1", Name: "登录", Method: "POST", Url: "https://example.com/login",
		ResponseCode: 200, Created: 1000,
	}
	if err := daoObj.Add(rec1); err != nil {
		t.Fatal(err)
	}
	rec2 := &entity.RequestTool{
		ID: "rec2", TabID: "tab1", Name: "登录2", Method: "GET", Url: "https://example.com/me",
		ResponseCode: 200, Created: 2000,
	}
	if err := daoObj.Add(rec2); err != nil {
		t.Fatal(err)
	}

	list, err := daoObj.History(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("记录数=%d want 2", len(list))
	}
	if list[0].ID != "rec2" {
		t.Fatalf("最新记录应排第一: %+v", list)
	}
	limited, _ := daoObj.History(1)
	if len(limited) != 1 || limited[0].ID != "rec2" {
		t.Fatalf("limit 未生效: %+v", limited)
	}

	// 记录不应覆盖标签草稿
	draft2, _ := daoObj.GetDraft("tab1")
	if draft2.Method != "POST" {
		t.Fatalf("记录污染了草稿: %+v", draft2)
	}

	// Add 会同步标签页显示信息
	tabs, _ := daoObj.GetRequestNowList()
	found := false
	for _, item := range tabs {
		if item.Id == "tab1" {
			found = true
			if item.Name != "登录2" || item.Method != "GET" {
				t.Fatalf("标签页未同步: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("找不到标签页 tab1")
	}

	if err := daoObj.HistoryDelete("rec1"); err != nil {
		t.Fatal(err)
	}
	if _, err := daoObj.GetAtID("rec1"); err != ISNULL {
		t.Fatalf("删除记录失败: %v", err)
	}
	if err := daoObj.HistoryClear(); err != nil {
		t.Fatal(err)
	}
	list, _ = daoObj.History(0)
	if len(list) != 0 {
		t.Fatalf("清空记录失败: %d", len(list))
	}
	if err := daoObj.DeleteDraft("tab1"); err != nil {
		t.Fatal(err)
	}
	if _, err := daoObj.GetDraft("tab1"); err != ISNULL {
		t.Fatalf("删除草稿失败: %v", err)
	}
}

func TestRequesterDraftLegacyFallback(t *testing.T) {
	cleanup := initAPITestDB(t, "_requester_legacy")
	defer cleanup()

	daoObj := NewRequestTool()
	legacy := &entity.RequestTool{
		ID: "tab-old", Name: "旧标签", Method: "GET", Url: "https://example.com",
		ResponseCode: 200, ResponseBody: "old body",
	}
	if err := DB.Set(RequestTable, "tab-old", legacy); err != nil {
		t.Fatal(err)
	}

	got, err := daoObj.GetDraft("tab-old")
	if err != nil {
		t.Fatal(err)
	}
	if got.TabID != "tab-old" || got.ResponseBody != "" || got.ResponseCode != 0 {
		t.Fatalf("旧标签回退未清理响应: %+v", got)
	}
}

func TestSavedRequestCRUD(t *testing.T) {
	cleanup := initAPITestDB(t, "_saved_request")
	defer cleanup()

	daoObj := NewSavedRequest()
	saved := &entity.SavedRequest{
		ID: "s1", Name: "登录", Folder: "账号", Method: "POST", URL: "https://example.com/login",
		Header: map[string]string{"X-T": "1"}, BodyType: "json", BodyJSON: `{"a":1}`,
		Created: 1000,
	}
	if err := daoObj.Save(saved); err != nil {
		t.Fatal(err)
	}
	got, err := daoObj.Get("s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "登录" || got.Folder != "账号" || got.BodyJSON != `{"a":1}` {
		t.Fatalf("保存请求读取异常: %+v", got)
	}

	list, err := daoObj.List("", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("列表异常: %+v", list)
	}
	list, _ = daoObj.List("登录", "", 0)
	if len(list) != 1 {
		t.Fatalf("关键字过滤失败")
	}
	list, _ = daoObj.List("", "其他", 0)
	if len(list) != 0 {
		t.Fatalf("目录过滤失败: %+v", list)
	}

	folders, err := daoObj.Folders()
	if err != nil || len(folders) != 1 || folders[0] != "账号" {
		t.Fatalf("目录列表异常: %+v %v", folders, err)
	}

	// 更新保留 Created
	created := got.Created
	got.Name = "登录（改）"
	got.Created = 0
	if err := daoObj.Save(got); err != nil {
		t.Fatal(err)
	}
	got, _ = daoObj.Get("s1")
	if got.Created != created || got.Name != "登录（改）" {
		t.Fatalf("更新异常: %+v", got)
	}

	if err := daoObj.Delete("s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := daoObj.Get("s1"); err != ISNULL {
		t.Fatalf("删除失败: %v", err)
	}
}
