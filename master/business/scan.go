package business

import (
	"hash/fnv"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/entity"

	"github.com/mangenotwork/common/log"
)

const (
	// scanCheckInterval 扫描计划的检查间隔；到不到期由每个站点自己的 LastScan 决定。
	scanCheckInterval = 5 * time.Minute
	// scanJitterSeconds 首次/重启后的抖动上限，避免所有站点同时开扫。
	scanJitterSeconds = int64(300)
	// scanWorkers 同时进行的扫描数量上限。
	scanWorkers = 3
)

// scanSlots 限制同时进行的扫描数量，避免大量站点同时抓取。
var scanSlots = make(chan struct{}, scanWorkers)

// Collect 按站点自己的上次扫描时间调度扫描任务。
//
// 旧实现用 “(now-created)/3600 % ScanRate == 0” 判断，依赖启动时刻的相位，
// 重启或修改频率都会让计划整体漂移；现在改为 LastScan + ScanRate 的绝对时间。
func Collect() {
	scanDueSites()

	ticker := time.NewTicker(scanCheckInterval)
	defer ticker.Stop()
	for range ticker.C {
		scanDueSites()
	}
}

func scanDueSites() {
	list, _, err := dao.NewWebsite().SelectList()
	if err != nil {
		log.Error("读取扫描计划失败: ", err)
		return
	}

	now := time.Now().Unix()
	for _, site := range list {
		scan, sErr := dao.NewWebsite().GetScanCheckUp(site.HostID)
		if sErr != nil || scan == nil || scan.ScanRate <= 0 {
			continue
		}
		if !scanDue(site, scan, now) {
			continue
		}

		select {
		case scanSlots <- struct{}{}:
			// 先占位再记时间，避免并发检查重复触发
			if markErr := dao.NewWebsite().MarkScan(site.HostID, now); markErr != nil {
				<-scanSlots
				log.Error("记录扫描时间失败: ", site.Host, " err=", markErr)
				continue
			}
			go runScan(site, scan)
		default:
			log.Warn("扫描并发已满，稍后重试: ", site.Host)
		}
	}
}

// scanDue 判断站点是否到达下一次扫描时间。
func scanDue(site *entity.Website, scan *entity.WebsiteScanCheckUp, now int64) bool {
	period := scan.ScanRate * 3600

	base := scan.LastScan
	if base <= 0 {
		base = site.Created
	}
	if base <= 0 {
		// 老数据既没有 LastScan 也没有 Created：推迟一个抖动窗口后开扫
		base = now - period
	}

	next := base + period + scanJitter(site.HostID)
	return now >= next
}

// scanJitter 用 hostID 做稳定抖动，避免同一时刻集中扫描。
func scanJitter(hostID string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(hostID))
	return int64(h.Sum32() % uint32(scanJitterSeconds))
}

func runScan(site *entity.Website, scan *entity.WebsiteScanCheckUp) {
	defer func() {
		<-scanSlots
		if r := recover(); r != nil {
			log.Error("扫描站点异常: ", site.Host, " err=", r)
		}
	}()

	dao.Scan(site.Host, site.HostID, scan.ScanDepth)
}
