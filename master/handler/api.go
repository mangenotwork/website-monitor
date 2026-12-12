package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"website-monitor/master/auth"
	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"
)

// 登录失败限流：
//   - 同一 IP+用户名 5 次失败锁定 15 分钟，挡住针对单账号的爆破；
//   - 同一 IP 累计 20 次失败锁定 15 分钟，挡住换用户名喷洒。
var (
	loginLimiter   = auth.NewLoginLimiter(5, 15*time.Minute)
	loginIPLimiter = auth.NewLoginLimiter(20, 15*time.Minute)
)

// Login 校验 CSRF 与账号密码，成功后写入会话 cookie。
// 口令支持 pbkdf2 哈希与历史明文两种格式；prod 环境拒绝弱口令登录。
func Login(c *gin.Context) {
	user := strings.TrimSpace(c.PostForm("user"))
	password := c.PostForm("password")

	// 同一来源连续失败会锁定，避免在线爆破
	ip := c.ClientIP()
	key := ip + "|" + user
	loginLimiter.Cleanup()
	loginIPLimiter.Cleanup()
	if allowed, wait := loginLimiter.Allowed(key); !allowed {
		renderLoginError(c, http.StatusTooManyRequests,
			fmt.Sprintf("尝试次数过多，请 %.0f 分钟后再试", wait.Minutes()+0.9), user)
		return
	}
	if allowed, wait := loginIPLimiter.Allowed(ip); !allowed {
		renderLoginError(c, http.StatusTooManyRequests,
			fmt.Sprintf("该地址尝试次数过多，请 %.0f 分钟后再试", wait.Minutes()+0.9), user)
		return
	}

	for _, v := range conf.Conf.Default.User {
		if user != v.Name {
			continue
		}

		ok, legacy := auth.VerifyPassword(v.Password, password)
		if !ok {
			loginLimiter.Fail(key)
			loginIPLimiter.Fail(ip)
			renderLoginError(c, http.StatusOK, "账号或密码错误", user)
			return
		}

		// 生产环境不允许默认/弱口令，即使配置里写的是明文弱口令
		if isProd() && auth.IsWeakPassword(password) {
			log.WarnF("用户 %s 在 prod 环境使用弱口令，登录被拒绝", user)
			renderLoginError(c, http.StatusForbidden,
				"检测到弱口令，请修改 conf/app.yaml 后再登录（./master -genpass '新密码'）", user)
			return
		}
		if legacy {
			log.WarnF("用户 %s 的口令仍是明文，建议改为 -genpass 生成的哈希", user)
		}

		loginLimiter.Reset(key)

		token, err := auth.Issue(v.Name, v.Name)
		if err != nil {
			log.Error("生成会话令牌失败: ", err)
			renderLoginError(c, http.StatusInternalServerError, "登录失败，请稍后重试", user)
			return
		}

		// SameSite=Lax：跨站 POST 不会携带会话 cookie，配合 OriginGuard 防 CSRF
		c.SetSameSite(http.SameSiteLaxMode)
		// cookie 有效期与会话令牌保持一致，避免 cookie 还在但令牌已过期
		c.SetCookie(constname.UserToken, token, int(auth.TTL().Seconds()),
			"/", "", false, true)
		log.InfoF("用户 %s 登录成功, ip=%s", user, c.ClientIP())

		c.Redirect(http.StatusFound, "/home")
		return
	}

	// 用户名不存在也走同样的失败计数与提示，避免枚举账号
	loginLimiter.Fail(key)
	loginIPLimiter.Fail(ip)
	renderLoginError(c, http.StatusOK, "账号或密码错误", user)
}

// renderLoginError 渲染登录页错误提示。
func renderLoginError(c *gin.Context, status int, msg, user string) {
	c.HTML(status, "login.html", ginH(gin.H{
		"csrf": ginHelper.FormSetCSRF(c.Request),
		"err":  msg,
		"user": user,
	}))
}

// isProd 判断是否运行在生产模式（app.yaml: app.runType）。
func isProd() bool {
	if conf.Conf.Default.App == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(conf.Conf.Default.App.RunType), "prod")
}

// Out 退出登录并清除 token cookie。
func Out(c *gin.Context) {
	// MaxAge=-1 让浏览器立即删除 cookie
	c.SetCookie(constname.UserToken, "", -1, "/", "", false, true)
	c.Redirect(http.StatusFound, "/")
	return
}

// MailInit 返回邮件通知是否已初始化。
func MailInit(c *ginHelper.GinCtx) {
	data := dao.NewMail().IsMail()
	c.APIOutPut(data, "")
	return
}

func mailSet(c *ginHelper.GinCtx) error {
	param := &entity.Mail{}
	err := c.GetPostArgs(param)
	if err != nil {
		log.Error(err)
		return err
	}

	mailDao := dao.NewMail()

	// 邮件与 Webhook 各自独立保存：这里只处理邮件。
	// 整块留空且未开启邮件通知时，视为「关闭邮件通知」，不做必填校验，
	// 避免只想用 Webhook 的用户被「发件人不能为空」拦住。
	if isBlankMail(param) {
		return mailDao.SetMail(param)
	}

	// 前端把掩码原样传回来时，保留已保存的授权码
	if param.AuthCode == dao.MaskedSecret {
		old, oldErr := mailDao.GetMail()
		if oldErr != nil || old.AuthCode == "" {
			return fmt.Errorf("请填写邮件授权码")
		}
		param.AuthCode = old.AuthCode
	}

	err = mailDao.Check(param)
	if err != nil {
		return err
	}

	err = mailDao.SetMail(param)
	if err != nil {
		return err
	}

	return nil
}

// isBlankMail 判断邮件配置是否为空（用于「只配 Webhook、不配邮件」的场景）。
// 只有全部字段为空且没开启邮件通知时才算空，此时跳过必填校验。
func isBlankMail(m *entity.Mail) bool {
	if m == nil {
		return false
	}
	if m.Open {
		return false
	}
	return strings.TrimSpace(m.From) == "" &&
		strings.TrimSpace(m.Host) == "" &&
		strings.TrimSpace(m.AuthCode) == "" &&
		strings.TrimSpace(m.ToList) == ""
}

// MailConf 保存邮件配置。
func MailConf(c *ginHelper.GinCtx) {
	err := mailSet(c)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut("设置成功", "设置成功!")
	return
}

// MailInfo 返回当前邮件配置。
// 授权码不回传明文，只给占位符；保存时原样回传表示不修改。
func MailInfo(c *ginHelper.GinCtx) {
	data, err := dao.NewMail().GetMail()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	if data.AuthCode != "" {
		data.AuthCode = dao.MaskedSecret
	}

	c.APIOutPut(data, "")
	return
}

// MailSendTest 发送一封测试邮件。
func MailSendTest(c *ginHelper.GinCtx) {
	err := mailSet(c)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	title := "Website Monitor 邮件通知测验"

	body := `<p>您好欢迎使用Website Monitor，这是一封邮件通知测验的邮件，你收到此邮件说明监测平台通知配置成功!</p>` +
		`<p> 开源地址: </p>` +
		`<p><a href="https://github.com/mangenotwork/website-monitor">https://github.com/mangenotwork/website-monitor</a></p>` +
		`<p>ManGe : ` + time.Now().String() + `</p>`

	// 同步发送并如实返回结果，避免“没发出去却提示成功”
	if err := dao.NewMail().SendSync(title, body); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("", "测试邮件已发送请注意查收!")
	return
}

// webhookSet 校验并保存全局 Webhook 配置。
func webhookSet(c *ginHelper.GinCtx) (*entity.Webhook, error) {
	param := &entity.Webhook{}
	if err := c.GetPostArgs(param); err != nil {
		log.Error(err)
		return nil, err
	}

	webhookDao := dao.NewWebhook()
	if err := webhookDao.Check(param); err != nil {
		return nil, err
	}
	if err := webhookDao.Set(param); err != nil {
		return nil, err
	}
	return param, nil
}

// WebhookInfo 返回全局 Webhook 配置。
func WebhookInfo(c *ginHelper.GinCtx) {
	data, err := dao.NewWebhook().Get()
	if err != nil {
		c.APIOutPut(&entity.Webhook{}, "")
		return
	}
	c.APIOutPut(data, "")
	return
}

// WebhookConf 保存全局 Webhook 配置。
func WebhookConf(c *ginHelper.GinCtx) {
	if _, err := webhookSet(c); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut("设置成功", "设置成功!")
	return
}

// WebhookTest 保存全局 Webhook 配置并同步发送一条测试消息。
// 同步发送是为了如实返回结果，避免“没发出去却提示成功”；
// 返回值带上接收端状态码、请求体/响应体摘要，页面可直接排错。
func WebhookTest(c *ginHelper.GinCtx) {
	param, err := webhookSet(c)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	webhookDao := dao.NewWebhook()
	result, sendErr := webhookDao.SendTest(param.URL, param)
	if result == nil {
		result = &dao.WebhookSendResult{URL: param.URL, Method: param.Method}
	}
	_ = webhookDao.Set(param)
	if sendErr != nil {
		result.OK = false
		result.Message = sendErr.Error()
		// 业务失败时仍返回结构化结果（含接收端原始响应），页面可直接展示排错信息
		c.IndentedJSON(http.StatusOK, ginHelper.ResponseJson{
			Code:      ginHelper.ErrorCode,
			Msg:       sendErr.Error(),
			Date:      result,
			TimeStamp: time.Now().Unix(),
		})
		return
	}
	result.OK = true
	if result.Message == "" {
		result.Message = "测试消息已发送，接收端返回成功"
	}
	c.APIOutPut(result, "测试消息已发送，接收端返回成功")
	return
}

// WebhookPreset 返回内置的厂商模板（企业微信/钉钉/飞书/Slack 等）。
func WebhookPreset(c *ginHelper.GinCtx) {
	c.APIOutPut(entity.WebhookPresets(), "")
	return
}

// ToolHistorySet 保存工具历史记录。
func ToolHistorySet(c *ginHelper.GinCtx) {
	toolID := c.GetQueryInt("toolID")

	value := c.GetQuery("value")
	if len(value) < 1 {
		c.APIOutPutError(fmt.Errorf("参数不能为空"), "参数不能为空")
		return
	}

	h, err := dao.NewHistory(toolID)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	err = h.Set(value)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut("", "成功")
	return
}

// ToolHistoryGet 读取工具历史记录。
func ToolHistoryGet(c *ginHelper.GinCtx) {
	toolID := c.GetQueryInt("toolID")

	h, err := dao.NewHistory(toolID)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	data, err := h.Get()
	if err != nil && !errors.Is(err, dao.ISNULL) {
		c.APIOutPutError(err, err.Error())
		return
	}

	rse := make([]any, 0)
	for i := len(data) - 1; i >= 0; i-- {
		rse = append(rse, data[i])
	}

	c.APIOutPut(rse, "成功")
	return
}

// ToolHistoryClear 清空工具历史记录。
func ToolHistoryClear(c *ginHelper.GinCtx) {
	toolID := c.GetQueryInt("toolID")

	h, err := dao.NewHistory(toolID)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	err = h.Clear()
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut("", "成功")
	return
}

// GetSSLCertificate 查询站点 SSL 证书信息。
func GetSSLCertificate(c *ginHelper.GinCtx) {
	caseUrl := c.GetQuery("url")
	if len(caseUrl) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	data, _ := dao.GetCertificateInfo(caseUrl)
	c.APIOutPut(data, "")
	return
}

// Whois 查询域名 whois 信息。
func Whois(c *ginHelper.GinCtx) {
	host := c.GetQuery("host")
	if len(host) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	data := dao.Whois(host)

	c.APIOutPut(data, "")
	return
}

// GetWebSiteTDKI 采集页面 TDK 信息。
func GetWebSiteTDKI(c *ginHelper.GinCtx) {
	url := c.GetQuery("url")
	if len(url) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	data := dao.NewWebsite().CollectTDK(url)

	c.APIOutPut(data, "")
	return
}

// CollectWebSite 采集站点综合信息。
func CollectWebSite(c *ginHelper.GinCtx) {
	host := c.GetQuery("host")
	if len(host) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	data := dao.NewWebsite().Collect(host)

	c.APIOutPut(data, "")
	return
}

// GetICP 从网站页面提取 ICP 备案号与联系方式（非官方核验）。
func GetICP(c *ginHelper.GinCtx) {
	host := c.GetQuery("host")
	if len(host) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	deep := c.GetQuery("deep") == "1" || strings.EqualFold(c.GetQuery("deep"), "true")
	data := dao.ExtractICP(host, deep)
	c.APIOutPut(data, "")
	return
}

// Ping 对目标执行 ICMP 探测。
func Ping(c *ginHelper.GinCtx) {
	ip := c.GetQuery("ip")
	if len(ip) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	data := dao.Ping(ip)

	c.APIOutPut(data, "")
	return
}
