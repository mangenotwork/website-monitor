package dao

import (
	"os"
	"testing"

	"website-monitor/master/entity"
)

// 每个用例使用独立 DB 文件，避免与其他包内测试互相污染。
func withTempDB(t *testing.T, path string) {
	t.Helper()
	if DB.Conn != nil {
		DB.Close()
	}
	_ = os.Remove(path)
	DB.Path = path
	DB.Init()
	t.Cleanup(func() {
		DB.Close()
		_ = os.Remove(path)
	})
}

func seedAlerts(t *testing.T) {
	t.Helper()

	items := []*entity.AlertData{
		{AlertId: "a1", HostId: "h1", Host: "https://a.com", AlertType: "timeout", Date: "2026-12-01 10:00:01",
			Uri: "https://a.com", Msg: "请求超时 : context deadline exceeded", Read: 0},
		{AlertId: "a2", HostId: "h1", Host: "https://a.com", AlertType: "code", Date: "2026-12-01 10:00:02",
			Uri: "https://a.com/x", Msg: "请求失败，状态码:404", Read: 1},
		{AlertId: "a3", HostId: "h2", Host: "https://b.com", AlertType: "code", Date: "2026-12-01 10:00:03",
			Uri: "https://b.com/y", Msg: "请求失败，状态码:503", Read: 0},
		// 老数据：AlertType 为空，靠消息内容推断
		{AlertId: "a4", HostId: "h2", Host: "https://b.com", Date: "2026-12-01 10:00:04",
			Uri: "https://b.com/z", Msg: "请求超时 : i/o timeout", Read: 1},
		{AlertId: "a5", HostId: "h3", Host: "https://c.com", AlertType: "ssl", Date: "2026-12-01 10:00:05",
			Uri: "https://c.com", Msg: "SSL 证书将在 3 天后过期", Read: 0},
	}

	for _, v := range items {
		if err := DB.Set(AlertTable, v.AlertId, v); err != nil {
			t.Fatal(err)
		}
	}
	// 站点索引，供 GetAllWebsiteAlertCounts 使用
	_ = DB.Set(AlertWebsiteTable, "h1", []string{"a1", "a2"})
	_ = DB.Set(AlertWebsiteTable, "h2", []string{"a3", "a4"})
	_ = DB.Set(AlertWebsiteTable, "h3", []string{"a5"})
}

func TestAlertPageCountsAndLegacyType(t *testing.T) {
	withTempDB(t, "./_alert_page_test.db")
	seedAlerts(t)

	res, err := NewAlert().Page(1, 10, AlertFilter{Seg: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 5 {
		t.Fatalf("Total=%d want 5", res.Total)
	}
	if res.Unread != 3 {
		t.Fatalf("Unread=%d want 3", res.Unread)
	}
	// a1 + a4（老数据按消息推断为 timeout）
	if got := res.Counts["timeout"]; got != 2 {
		t.Fatalf("timeout 计数=%d want 2", got)
	}
	if got := res.Counts["code"]; got != 2 {
		t.Fatalf("code 计数=%d want 2", got)
	}
	if got := res.Counts["all"]; got != 5 {
		t.Fatalf("all 计数=%d want 5", got)
	}
}

func TestAlertPageSegFilter(t *testing.T) {
	withTempDB(t, "./_alert_page_seg_test.db")
	seedAlerts(t)

	timeout, err := NewAlert().Page(1, 10, AlertFilter{Seg: "timeout"})
	if err != nil {
		t.Fatal(err)
	}
	if timeout.Total != 2 {
		t.Fatalf("timeout 分段=%d want 2", timeout.Total)
	}
	for _, v := range timeout.List {
		if v.AlertType != "timeout" {
			t.Fatalf("分段混入非 timeout: %+v", v)
		}
	}

	unread, err := NewAlert().Page(1, 10, AlertFilter{Seg: "unread"})
	if err != nil {
		t.Fatal(err)
	}
	if unread.Total != 3 {
		t.Fatalf("unread 分段=%d want 3", unread.Total)
	}
	for _, v := range unread.List {
		if v.Read != 0 {
			t.Fatalf("未读分段混入已读: %+v", v)
		}
	}
}

func TestAlertPageHostAndKeywordFilter(t *testing.T) {
	withTempDB(t, "./_alert_page_host_test.db")
	seedAlerts(t)

	byHost, err := NewAlert().Page(1, 10, AlertFilter{Host: "h2"})
	if err != nil {
		t.Fatal(err)
	}
	if byHost.Total != 2 {
		t.Fatalf("host 过滤=%d want 2", byHost.Total)
	}
	for _, v := range byHost.List {
		if v.HostId != "h2" {
			t.Fatalf("host 过滤错误: %+v", v)
		}
	}

	// 关键字忽略大小写，且能匹配 URI
	byKw, err := NewAlert().Page(1, 10, AlertFilter{Kw: "  HTTPS://B.COM/Y "})
	if err != nil {
		t.Fatal(err)
	}
	if byKw.Total != 1 || byKw.List[0].AlertId != "a3" {
		t.Fatalf("kw 过滤异常: total=%d list=%+v", byKw.Total, byKw.List)
	}

	// 组合过滤：h2 + 未读
	combo, err := NewAlert().Page(1, 10, AlertFilter{Host: "h2", Seg: "unread"})
	if err != nil {
		t.Fatal(err)
	}
	if combo.Total != 1 || combo.List[0].AlertId != "a3" {
		t.Fatalf("组合过滤异常: %+v", combo.List)
	}
}

func TestAlertPagePagination(t *testing.T) {
	withTempDB(t, "./_alert_page_page_test.db")
	seedAlerts(t)

	first, err := NewAlert().Page(1, 2, AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	// 按时间倒序：a5 最新
	if len(first.List) != 2 || first.List[0].AlertId != "a5" || first.List[1].AlertId != "a4" {
		t.Fatalf("第一页顺序错误: %+v", ids(first.List))
	}
	if first.Total != 5 {
		t.Fatalf("分页后 Total 应保持全量: %d", first.Total)
	}

	last, err := NewAlert().Page(3, 2, AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(last.List) != 1 || last.List[0].AlertId != "a1" {
		t.Fatalf("末页异常: %+v", ids(last.List))
	}

	// 超出范围返回空列表，不报错
	over, err := NewAlert().Page(99, 2, AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(over.List) != 0 || over.Total != 5 {
		t.Fatalf("越界分页异常: len=%d total=%d", len(over.List), over.Total)
	}

	// size<=0 返回全部（兼容旧调用）
	all, err := NewAlert().Page(1, 0, AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.List) != 5 {
		t.Fatalf("size=0 应返回全部: %d", len(all.List))
	}
}

func TestAlertPageHosts(t *testing.T) {
	withTempDB(t, "./_alert_page_hosts_test.db")
	seedAlerts(t)

	res, err := NewAlert().Page(1, 10, AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hosts) != 3 {
		t.Fatalf("站点下拉=%d want 3: %+v", len(res.Hosts), res.Hosts)
	}
	// 按 host 字典序：a.com / b.com / c.com
	want := []string{"https://a.com", "https://b.com", "https://c.com"}
	for i, h := range res.Hosts {
		if h.Host != want[i] {
			t.Fatalf("站点排序异常: %+v", res.Hosts)
		}
	}
}

func TestAlertPageEmptyDB(t *testing.T) {
	withTempDB(t, "./_alert_page_empty_test.db")

	res, err := NewAlert().Page(1, 10, AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 0 || len(res.List) != 0 || res.Unread != 0 {
		t.Fatalf("空库应返回空结果: %+v", res)
	}
	if res.Counts["all"] != 0 {
		t.Fatalf("空库 all 计数应为 0: %+v", res.Counts)
	}
}

func TestGetAllWebsiteAlertCounts(t *testing.T) {
	withTempDB(t, "./_alert_page_counts_test.db")
	seedAlerts(t)

	counts, err := NewAlert().GetAllWebsiteAlertCounts()
	if err != nil {
		t.Fatal(err)
	}
	if counts["h1"] != 2 || counts["h2"] != 2 || counts["h3"] != 1 {
		t.Fatalf("站点报警数异常: %+v", counts)
	}
}

func ids(list []*entity.AlertData) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		out = append(out, v.AlertId)
	}
	return out
}
