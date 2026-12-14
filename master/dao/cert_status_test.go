package dao

import (
	"os"
	"testing"

	"website-monitor/master/entity"
)

func TestHealthStatusRecordsCertificate(t *testing.T) {
	const dbPath = "./_cert_status_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	rule := &entity.WebsiteAlarmRule{HostID: "h1", Host: "https://a.com", WarmupSec: -1}
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", rule); err != nil {
		t.Fatal(err)
	}

	pass := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Info", Msg: "passed", MonitorName: "p1",
		Metrics: `{"certDays":12,"tlsVersion":"TLS 1.3"}`,
	}
	if st, _ := UpdateHealthStatus(pass); st == nil || st.CertDays != 12 {
		t.Fatalf("UpdateHealthStatus 返回状态未带证书字段: %+v", st)
	}

	st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &st); err != nil {
		t.Fatal(err)
	}
	if st.CertDays != 12 || st.CertTLSVersion != "TLS 1.3" || st.CertAt <= 0 {
		t.Fatalf("证书字段未落库: %+v", st)
	}

	// HTTP 站点没有 tlsVersion：不能覆盖已有证书状态
	httpLog := &entity.MonitorLog{
		HostId: "h2", Host: "http://b.com", UriType: "Health",
		Uri: "http://b.com", LogType: "Info", Msg: "passed", MonitorName: "p1",
		Metrics: `{"certDays":0}`,
	}
	_, _ = UpdateHealthStatus(httpLog)
	st2 := &MonitorStatus{}
	_ = DB.Get(WebsiteStatusTable, statusKey("h2", "p1"), &st2)
	if st2.CertAt != 0 || st2.CertTLSVersion != "" {
		t.Fatalf("无 TLS 信息不应写证书状态: %+v", st2)
	}
}

func TestRecordCertStatusSkipsStateMachine(t *testing.T) {
	const dbPath = "./_cert_record_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	// 关键词命中时业务层不会调用 UpdateHealthStatus，证书状态要单独更新
	log := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Alert", AlertType: "keyword",
		Msg: "页面正文命中敏感词", MonitorName: "p1",
		Metrics: `{"certDays":5,"tlsVersion":"TLS 1.2"}`,
	}
	RecordCertStatus(log)

	st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &st); err != nil {
		t.Fatal(err)
	}
	if st.CertDays != 5 || st.CertTLSVersion != "TLS 1.2" || st.CertAt <= 0 {
		t.Fatalf("关键词样本的证书状态未更新: %+v", st)
	}
	if st.State != 0 || st.AlertOpen {
		t.Fatalf("RecordCertStatus 不应改变 Health 状态机: %+v", st)
	}
}

func TestSaveCertificateInfoKeepsOtherFields(t *testing.T) {
	const dbPath = "./_cert_save_info_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	info := &entity.WebsiteInfo{HostID: "h1", Host: "https://a.com", Title: "旧标题", Description: "desc"}
	if err := DB.Set(WebSiteInfoTable, "h1", info); err != nil {
		t.Fatal(err)
	}

	cert := &entity.SSLCertificateInfo{
		Url: "https://a.com", NotBefore: 1700000000, NotAfter: 1800000000,
		Issuer: "CN=Test CA", Subject: "CN=a.com", DNSName: "a.com",
	}
	if err := NewWebsite().SaveCertificateInfo("h1", cert); err != nil {
		t.Fatalf("保存证书失败: %v", err)
	}

	got, err := NewWebsite().GetInfo("h1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "旧标题" || got.Description != "desc" {
		t.Fatalf("证书保存不应覆盖其它采集字段: %+v", got)
	}
	if got.SSLCertificateInfo == nil || got.SSLCertificateInfo.NotAfter != 1800000000 {
		t.Fatalf("证书字段未写入: %+v", got.SSLCertificateInfo)
	}
	if got.CollectedAt <= 0 {
		t.Fatalf("采集时间未更新: %+v", got)
	}

	all, err := NewWebsite().GetAllInfo()
	if err != nil {
		t.Fatal(err)
	}
	if all["h1"] == nil || all["h1"].SSLCertificateInfo == nil {
		t.Fatalf("批量读取站点信息失败: %+v", all)
	}
}

func TestSaveCertificateInfoArgs(t *testing.T) {
	if err := NewWebsite().SaveCertificateInfo("", &entity.SSLCertificateInfo{}); err == nil {
		t.Fatal("空 hostID 应报错")
	}
	if err := NewWebsite().SaveCertificateInfo("h1", nil); err == nil {
		t.Fatal("空证书应报错")
	}
}
