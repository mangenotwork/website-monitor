package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"website-monitor/master/auth"
	"website-monitor/master/builtin"
	"website-monitor/master/business"
	"website-monitor/master/dao"
	"website-monitor/master/routers"
	"website-monitor/master/udpServer"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
)

func main() {
	// -genpass 只生成口令哈希，方便写进 app.yaml，不启动服务
	genpass := flag.String("genpass", "", "生成口令哈希后退出，例如: ./master -genpass 'your-password'")
	workDir := flag.String("dir", "", "工作目录（含 conf/ views/ static/ log/），默认为当前目录")
	flag.Parse()
	if *genpass != "" {
		hash, err := auth.HashPassword(*genpass)
		if err != nil {
			fmt.Fprintln(os.Stderr, "生成失败:", err)
			os.Exit(1)
		}
		fmt.Println(hash)
		return
	}

	resolveWorkDir(*workDir)
	conf.InitConf("./conf/")

	// 数据库位置：app.yaml 的 dbPath 或环境变量 WM_DB_PATH，统一解析成绝对路径。
	// 关键：数据库只由配置决定，不随「从哪个目录启动」而漂移——否则换个目录启动
	// 就会新建一个空库，看起来像「数据丢了」。
	dao.DB.Path = dao.ResolveDBPath(yamlString("dbPath"))
	// 打开前先备份现有文件（保留最近 5 份），误删/写坏时还有回滚点
	dao.BackupDBFile(dao.DB.Path, 5)

	dao.DB.Init()
	defer dao.DB.Close()

	// 启动就把真实路径与站点数打进日志：用错库、库被清空都能第一眼发现
	log.Info("数据库文件: ", dao.DB.Path)
	log.InfoF("数据库状态: %s；站点 %d 个，报警 %d 条",
		dao.DBFileInfo(dao.DB.Path), dao.CountRecords(dao.WebSiteTable), dao.CountRecords(dao.AlertTable))

	// 默认禁止 master 主动访问内网地址（SSRF）；内网监测场景可在 app.yaml 打开
	dao.SetAllowPrivateTargets(yamlBool("allowPrivateTargets"))

	initSecurity()
	// 敏感配置（SMTP 授权码）落库加密，密钥与会话密钥一致
	dao.SetConfigSecret(auth.SigningKey())
	// IP 属地：注入 SSRF 校验并加载已保存的来源配置（默认内置离线库）
	if err := dao.InitIPLoc(); err != nil {
		log.Warn("IP 属地初始化失败，已退回内置离线库: ", err)
	}

	if isDevMode() {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	// 恢复探针最近上报时间，避免重启后内置探针误接管
	dao.LoadHealthReportsFromDB()
	// 清理旧版本扫描器拼接错误的历史 URL
	go dao.CleanAllWebsiteUrls()
	// 日志与报警保留策略：启动清理一次，之后每天一次
	go retentionLoop(yamlInt("logSaveDay", 30), yamlInt("alertSaveDay", 30))
	// 启动 udp servers
	go udpServer.RunUDPServer()
	// 启动采集
	go business.Collect()
	// 探针配置对账兜底：每分钟检查探针上报，漂移/过期时补发全量配置通知
	go business.StartProbeReconcileLoop()
	// 恢复未完成的通知投递（邮件/Webhook 失败重试队列）
	dao.ResumeNotifyRetries()
	// 启动 master 内置监测器（默认开启，无外部探针时也能监测）
	go builtin.Start()
	// 启动 https servers
	server := &http.Server{
		Addr:           ":" + conf.Conf.Default.HttpServer.Prod,
		Handler:        routers.Routers(),
		ReadTimeout:    30 * time.Second,
		WriteTimeout:   30 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
	err := server.ListenAndServe()
	if err != nil {
		log.Panic(err)
	}
}

// initSecurity 初始化会话密钥与探针数据面口令，并对弱配置给出告警。
func initSecurity() {
	secret := conf.Conf.Default.Jwt.Secret
	if auth.IsWeakSecret(secret) {
		secret = loadOrCreateJWTSecret()
	}

	generated := auth.Init(auth.Config{
		JWTSecret:        secret,
		JWTExpireSeconds: conf.Conf.Default.Jwt.Expire,
		DataToken:        yamlString("dataToken"),
		ConnSecret:       yamlString("connSecret"),
	})

	if generated {
		log.Warn("jwt.secret 不可用，已使用随机密钥；请在 conf/app.yaml 设置随机长字符串")
	}

	for _, u := range conf.Conf.Default.User {
		switch {
		case auth.IsHashedPassword(u.Password):
			// 已是哈希，无需提示
		case auth.IsWeakPassword(u.Password):
			log.WarnF("用户 %s 使用默认/弱口令，prod 环境会被拒绝登录；"+
				"请执行 ./master -genpass '新密码' 生成哈希后写入 conf/app.yaml", u.Name)
		default:
			log.WarnF("用户 %s 的口令仍是明文，建议改为 ./master -genpass 生成的哈希", u.Name)
		}
	}
}

// jwtSecretKey 自动生成密钥在数据表里的存放键。
const jwtSecretKey = "auth_jwt_secret"

// loadOrCreateJWTSecret 读取持久化的随机密钥，没有则生成一次并写入数据表。
// 这样既不用在仓库里写死密钥，重启后也不会把所有人踢下线。
func loadOrCreateJWTSecret() string {
	var stored string
	if err := dao.DB.Get(dao.MasterConfTable, jwtSecretKey, &stored); err == nil && stored != "" {
		return stored
	}

	secret := auth.GenerateSecret()
	if err := dao.DB.Set(dao.MasterConfTable, jwtSecretKey, secret); err != nil {
		log.Error("保存自动生成的 jwt 密钥失败: ", err)
		return secret
	}
	log.Warn("jwt.secret 未配置或为弱值，已生成随机密钥并写入数据表；" +
		"如需固定密钥，可在 conf/app.yaml 设置随机长字符串")
	return secret
}

// retentionLoop 按天清理过期日志与报警，0 表示不清理。
func retentionLoop(logDays, alertDays int) {
	clean := func() {
		if n, err := dao.CleanOldLogs(logDays); err != nil {
			log.Error("清理过期日志失败: ", err)
		} else if n > 0 {
			log.Info("已清理过期日志文件: ", n)
		}

		if n, err := dao.PurgeOldAlerts(alertDays); err != nil {
			log.Error("清理过期报警失败: ", err)
		} else if n > 0 {
			log.Info("已清理过期报警: ", n)
		}

		// 通知记录跟随报警保留策略清理，pending 重试记录不删
		if n, err := dao.PurgeOldNotifyRecords(alertDays); err != nil {
			log.Error("清理过期通知记录失败: ", err)
		} else if n > 0 {
			log.Info("已清理过期通知记录: ", n)
		}
	}

	clean()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		clean()
	}
}

// isDevMode 判断是否开发环境（app.runType=dev）。
func isDevMode() bool {
	if conf.Conf.Default.App == nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(conf.Conf.Default.App.RunType), "dev")
}

// resolveWorkDir 处理“二进制被放在别的目录启动”的情况：
// 优先使用 -dir；否则当前目录没有 conf/app.yaml 时，切到可执行文件所在目录。
func resolveWorkDir(dir string) {
	if dir != "" {
		if err := os.Chdir(dir); err != nil {
			log.Panic("切换工作目录失败: ", err)
		}
		return
	}
	if _, err := os.Stat("./conf/app.yaml"); err == nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if err := os.Chdir(filepath.Dir(exe)); err != nil {
		log.Error("切换到可执行文件目录失败: ", err)
	}
}

func yamlInt(key string, def int) int {
	v := strings.TrimSpace(yamlString(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return def
	}
	return n
}

func yamlBool(key string) bool {
	v := strings.ToLower(strings.TrimSpace(yamlString(key)))
	return v == "true" || v == "1" || v == "yes"
}

func yamlString(key string) string {
	v, err := conf.YamlGetString(key)
	if err != nil {
		return ""
	}
	return v
}
