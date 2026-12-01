package main

import (
	"net/http"
	"time"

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
	conf.InitConf("./conf/")
	dao.DB.Init()
	defer dao.DB.Close()
	// 清理旧版本扫描器拼接错误的历史 URL
	go dao.CleanAllWebsiteUrls()
	// 启动 udp servers
	go udpServer.RunUDPServer()
	// 启动采集
	go business.Collect()
	// 启动 master 内置监测器（默认开启，无外部探针时也能监测）
	go builtin.Start()
	// 启动 https servers
	gin.SetMode(gin.DebugMode)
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
