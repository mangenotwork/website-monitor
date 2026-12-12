package routers

import (
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// 邮件与 Webhook 的保存必须拆开：各自分区内各有保存按钮，底部只负责关闭。
func TestMailModalSplitsMailAndWebhookSaves(t *testing.T) {
	loadViews(t)

	data := gin.H{"nav": "home", "Title": "t", "Version": "v", "TimeStamp": "0"}
	body := renderView(t, "home.html", data)

	// 两个分区各自的保存入口
	for _, want := range []string{
		"保存邮件配置",     // 邮件分区
		"保存 Webhook", // Webhook 分区
		"测试发送并保存",    // 邮件测试
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("邮件弹窗缺少按钮 %q", want)
		}
	}

	// 底部不应再有一键「保存」同时触发两套校验
	footer := body[strings.LastIndex(body, "modal-footer"):]
	if !strings.Contains(footer, "关闭") {
		t.Fatalf("弹窗底部应有「关闭」按钮")
	}
	if strings.Contains(footer, `@click="mail.setConf()"`) {
		t.Fatalf("弹窗底部不应再直接触发邮件保存（会连带校验邮件字段）")
	}

	// 提示文案要说明两者独立
	if !strings.Contains(body, "各自独立保存") {
		t.Fatalf("应提示邮件与 Webhook 独立保存")
	}
}

// 「邮件与通知」里不应再出现正文关键词配置（已迁到全局设置）。
func TestMailModalHasNoKeywordSection(t *testing.T) {
	loadViews(t)
	body := renderView(t, "home.html", gin.H{"nav": "home", "Title": "t", "Version": "v", "TimeStamp": "0"})

	// 只截取「邮件与通知」弹窗到「全局设置」弹窗之间的片段，
	// 否则会把全局设置里的关键词配置误判进来。
	start := strings.Index(body, `id="mailSetModal"`)
	next := strings.Index(body, `id="globalSetModal"`)
	if start < 0 || next <= start {
		t.Fatalf("页面里找不到两个弹窗：mailSetModal=%d globalSetModal=%d", start, next)
	}
	mailModal := body[start:next]

	if strings.Contains(mailModal, "保存关键词配置") {
		t.Fatal("关键词配置不应再出现在「邮件与通知」里")
	}
	if strings.Contains(mailModal, "全局追加词") {
		t.Fatal("全局追加词应只在「全局设置」里")
	}
}
