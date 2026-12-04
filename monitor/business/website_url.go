package business

import (
	"sync"

	"github.com/mangenotwork/common/log"
)

// WebsiteUrlDataMap 监测网站扫描到的url
var WebsiteUrlDataMap sync.Map

// SetWebsiteUrlData 从 master 拉取并缓存站点的随机监测 URL 池。
func SetWebsiteUrlData(hostId string) {
	ctx, err := masterGet(MasterHTTP + GetWebsiteAllUrlAPI(hostId))
	if err != nil {
		log.Error(err)
		return
	}

	allUrl := make([]string, 0)
	err = AnalysisData(ctx.Json, &allUrl)
	if err != nil {
		log.Error(err)
		return
	}

	log.Info("allUrl = ", allUrl)
	WebsiteUrlDataMap.Store(hostId, allUrl)
}

// GetWebsiteUrlDataMap 返回站点的 URL 池，未加载时返回空切片。
func GetWebsiteUrlDataMap(hostId string) []string {
	v, ok := WebsiteUrlDataMap.Load(hostId)
	if !ok {
		return make([]string, 0)
	}

	return v.([]string)
}
