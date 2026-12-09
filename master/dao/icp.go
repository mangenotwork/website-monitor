package dao

import (
	"strings"
	"time"

	"website-monitor/master/entity"
	"website-monitor/master/icp"
)

// icpExtractBudget 工具页深度抓取的默认预算。
const icpExtractBudget = 12 * time.Second

// ExtractICP 抓取站点公开页面并提取 ICP 备案号、联系方式与公司信息。
// deep=true 时会额外抓取 about/contact 等常见栏目页（并发 2）。
// 说明：只做网页公示信息提取，不做官方核验。
func ExtractICP(host string, deep bool) *entity.ICPInfo {
	host = strings.TrimSpace(host)
	if host == "" {
		return &entity.ICPInfo{Host: host, Note: "域名为空"}
	}

	opt := icp.Options{
		Deep:        deep,
		ValidateURL: CheckURLAllowed,
	}
	if deep {
		opt.Budget = icpExtractBudget
	}
	return icp.Extract(host, opt)
}

// GetICP 只有首页抓取的浅层提取（站点信息采集用，避免拖慢采集流程）。
func GetICP(host string) *entity.ICPInfo {
	return ExtractICP(host, false)
}
