package business

import "testing"

// master 业务失败时返回 code!=0 + data=null，不能被当成空配置成功处理。
func TestAnalysisDataRejectsErrorResponse(t *testing.T) {
	if err := AnalysisData(`{"code":1,"msg":"db error","data":null}`, &[]*Website{}); err == nil {
		t.Fatal("code!=0 应返回错误")
	}
	if err := AnalysisData(`{"code":0,"msg":"","data":null}`, &[]*Website{}); err == nil {
		t.Fatal("data 为空应返回错误，避免清空探针本地站点")
	}
}

func TestAnalysisWebsiteSlowResponseTime(t *testing.T) {
	// master /data/website/:hostId 的实际返回结构
	raw := `{"code":0,"msg":"","data":{"host":"https://example.com","hostID":"h1","monitorRate":15,"websiteSlowResponseTime":4321}}`

	data := &Website{}
	if err := AnalysisData(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.WebsiteSlowResponseTime != 4321 {
		t.Fatalf("websiteSlowResponseTime=%d, want 4321", data.WebsiteSlowResponseTime)
	}

	// 兼容旧字段名（大写开头）
	legacy := &Website{}
	if err := AnalysisData(`{"code":0,"data":{"host":"https://example.com","WebsiteSlowResponseTime":3111}}`, &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.WebsiteSlowResponseTime != 3111 {
		t.Fatalf("legacy websiteSlowResponseTime=%d, want 3111", legacy.WebsiteSlowResponseTime)
	}
}
