package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

func withMailDB(t *testing.T, path string) {
	t.Helper()
	// 邮件授权码落库需要加密密钥，测试里给一个固定值
	dao.SetConfigSecret("unit-test-config-secret")
	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	_ = os.Remove(path)
	dao.DB.Path = path
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(path)
	})
}

// 只配 Webhook、不配邮件时，「保存邮件配置」不应再被「发件人不能为空」拦住。
func TestMailConfBlankRepresentsDisabled(t *testing.T) {
	withMailDB(t, "./_handler_mail_blank_test.db")
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/mail/conf",
		strings.NewReader(`{"host":"","port":0,"from":"","authCode":"","toList":"","open":false}`))
	c.Request.Header.Set("Content-Type", "application/json")

	MailConf(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if reply.Code != 0 {
		t.Fatalf("空邮件配置应视为关闭并保存成功: %s", w.Body.String())
	}

	// 落库为关闭状态，且不会写入半截配置
	m, err := dao.NewMail().GetMail()
	if err != nil {
		t.Fatal(err)
	}
	if m.Open {
		t.Fatalf("空配置不应把邮件通知打开: %+v", m)
	}
	if m.From != "" || m.Host != "" {
		t.Fatalf("空配置不应被补出内容: %+v", m)
	}
}

// 开启邮件通知但字段不全时，仍然要报错（避免存下一份发不出去的配置）。
func TestMailConfRequiresFieldsWhenOpen(t *testing.T) {
	withMailDB(t, "./_handler_mail_open_test.db")
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/mail/conf",
		strings.NewReader(`{"host":"smtp.qq.com","port":465,"from":"","authCode":"x","toList":"","open":true}`))
	c.Request.Header.Set("Content-Type", "application/json")

	MailConf(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if reply.Code == 0 {
		t.Fatalf("开启邮件但缺发件人应报错: %s", w.Body.String())
	}
	if !strings.Contains(reply.Msg, "发件人") {
		t.Fatalf("应提示发件人不能为空: %q", reply.Msg)
	}
}

// 完整邮件配置能正常保存。
func TestMailConfSavesCompleteConfig(t *testing.T) {
	withMailDB(t, "./_handler_mail_full_test.db")
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/mail/conf",
		strings.NewReader(`{"host":"smtp.qq.com","port":465,"from":"alert@example.com","authCode":"secret","toList":"a@b.com","open":true}`))
	c.Request.Header.Set("Content-Type", "application/json")

	MailConf(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if reply.Code != 0 {
		t.Fatalf("完整配置应保存成功: %s", w.Body.String())
	}

	m, err := dao.NewMail().GetMail()
	if err != nil {
		t.Fatal(err)
	}
	if !m.Open || m.From != "alert@example.com" || m.Host != "smtp.qq.com" {
		t.Fatalf("保存内容异常: %+v", m)
	}
}

// Webhook 保存与邮件完全独立：邮件是空的时候也能单独保存 Webhook。
func TestWebhookConfIndependentOfMail(t *testing.T) {
	withMailDB(t, "./_handler_webhook_indep_test.db")
	gin.SetMode(gin.TestMode)

	// 先把邮件清空（只配 Webhook 的典型状态）
	if err := dao.NewMail().SetMail(&entity.Mail{}); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/webhook/conf",
		strings.NewReader(`{"url":"https://example.com/hook","open":true,"method":"POST","contentType":"application/json"}`))
	c.Request.Header.Set("Content-Type", "application/json")

	WebhookConf(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if reply.Code != 0 {
		t.Fatalf("邮件为空时 Webhook 仍应能保存: %s", w.Body.String())
	}

	// 邮件配置未受影响
	m, err := dao.NewMail().GetMail()
	if err != nil {
		t.Fatal(err)
	}
	if m.Open || m.From != "" {
		t.Fatalf("保存 Webhook 不应改动邮件配置: %+v", m)
	}
}
