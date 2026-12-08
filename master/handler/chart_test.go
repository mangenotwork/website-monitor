package handler

import (
	"fmt"
	"strings"
	"testing"
)

func TestDownsampleChart(t *testing.T) {
	// 数据量没超过上限时原样返回
	small := [][]int64{{1, 10}, {2, 20}}
	if got := downsampleChart(small, 1500); len(got) != 2 {
		t.Fatalf("小数据不应降采样: %v", got)
	}
	if got := downsampleChart(small, 0); len(got) != 2 {
		t.Fatalf("max<=0 应原样返回: %v", got)
	}

	// 10 个点降到 3 个，每桶保留最大值
	list := make([][]int64, 0, 10)
	for i := 0; i < 10; i++ {
		list = append(list, []int64{int64(i * 1000), int64(i)})
	}
	// 让每个窗口的最大值都落在已知位置
	list[2][1] = 999 // 窗口 0..2
	list[4][1] = 888 // 窗口 3..5
	list[9][1] = 777 // 窗口 6..9

	out := downsampleChart(list, 3)
	if len(out) != 3 {
		t.Fatalf("降采样点数=%d want 3", len(out))
	}
	want := []int64{999, 888, 777}
	for i, v := range out {
		if v[1] != want[i] {
			t.Fatalf("第 %d 个点=%v want %d", i, v, want[i])
		}
	}

	// 时间戳必须保持递增，否则前端折线会错乱
	for i := 1; i < len(out); i++ {
		if out[i][0] <= out[i-1][0] {
			t.Fatalf("时间戳未递增: %v", out)
		}
	}

	// 不能修改原始数据
	if list[2][1] != 999 || list[0][1] != 0 {
		t.Fatalf("降采样不应修改入参: %v", list)
	}
}

func TestDownsampleChartBoundary(t *testing.T) {
	// 正好等于上限
	list := make([][]int64, 5)
	for i := range list {
		list[i] = []int64{int64(i), int64(i)}
	}
	if got := downsampleChart(list, 5); len(got) != 5 {
		t.Fatalf("等于上限时应原样返回: %d", len(got))
	}

	// 上限为 1 时只留一个点，且是最大值
	list[3][1] = 100
	got := downsampleChart(list, 1)
	if len(got) != 1 || got[0][1] != 100 {
		t.Fatalf("max=1 降采样异常: %v", got)
	}
}

func TestNormalizeAlertIds(t *testing.T) {
	got := normalizeAlertIds([]string{" a1 ", "a1", "", "a2", "  ", "a3"})
	if len(got) != 3 {
		t.Fatalf("去重后=%v want 3 个", got)
	}
	want := []string{"a1", "a2", "a3"}
	for i, v := range got {
		if v != want[i] {
			t.Fatalf("去重结果=%v want %v", got, want)
		}
	}

	// 上限 500
	ids := make([]string, 0, 600)
	for i := 0; i < 600; i++ {
		ids = append(ids, fmt.Sprintf("id-%d", i))
	}
	if got := normalizeAlertIds(ids); len(got) != 500 {
		t.Fatalf("超过上限应截断到 500，实际 %d", len(got))
	}

	if got := normalizeAlertIds(nil); len(got) != 0 {
		t.Fatalf("nil 应返回空: %v", got)
	}
}

func TestRequesterMethod(t *testing.T) {
	for _, m := range []string{"GET", "get", "Post", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"} {
		if !requesterMethod(strings.ToUpper(m)) {
			t.Errorf("requesterMethod(%q) 应为 true", m)
		}
	}
	for _, m := range []string{"", "TRACE", "GET2", " "} {
		if requesterMethod(m) {
			t.Errorf("requesterMethod(%q) 应为 false", m)
		}
	}
}
