package dao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

// AlertEr 报警数据访问接口。
type AlertEr interface {
	Get(alertId string) (*entity.AlertData, error)                   // 指定获取报警信息
	GetList() ([]*entity.AlertData, error)                           // 获取所有报警信息列表
	Page(page, size int, filter AlertFilter) (*AlertPageData, error) // 分页查询报警信息
	GetAtWebsite(hostId string) ([]*entity.AlertData, error)         // 获取指定网站的报警信息
	GetWebsiteAlertIDList(hostId string) ([]string, error)           // 获取指定网站报警信息的id
	GetAllWebsiteAlertCounts() (map[string]int, error)               // 一次读取所有站点的报警数量
	Read(id string) error                                            // 消息标记为已读
	ReadBatch(ids []string) (int, error)                             // 批量标记已读
	ReadAll() error                                                  // 全部标记为已读
	UnreadCount() (int, error)                                       // 未读报警总数
	Del(id string) error                                             // 删除报警信息
	DelBatch(ids []string) (int, error)                              // 批量删除
	Clear(hostId string) error                                       // 清空网站的报警信息
	ClearAll() error                                                 // 清空所有报警信息
}

// AlertFilter 报警列表筛选条件
type AlertFilter struct {
	Seg  string // all / unread / timeout / code
	Host string // hostId
	Kw   string // 站点、URI、报警内容
}

// AlertHost 报警涉及的站点
type AlertHost struct {
	ID   string `json:"id"`
	Host string `json:"host"`
}

// AlertPageData 一页报警数据 + 全局统计信息
type AlertPageData struct {
	List   []*entity.AlertData
	Total  int
	Unread int
	Counts map[string]int
	Hosts  []AlertHost
}

// NewAlert 返回报警 DAO 实例。
func NewAlert() AlertEr {
	return new(alertDao)
}

type alertDao struct {
}

func (a *alertDao) set(data *entity.AlertData) error {
	// 报警记录与站点索引必须同一事务写入，避免出现“有报警没索引”或反之
	return DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, AlertTable, data.AlertId, data); err != nil {
			return err
		}

		hostBucket := tx.Bucket([]byte(AlertWebsiteTable))
		if hostBucket == nil {
			var err error
			hostBucket, err = tx.CreateBucket([]byte(AlertWebsiteTable))
			if err != nil {
				return err
			}
		}

		ids := make([]string, 0)
		if raw := hostBucket.Get([]byte(data.HostId)); raw != nil {
			_ = json.Unmarshal(raw, &ids)
		}
		ids = append(ids, data.AlertId)

		value, err := utils.AnyToJsonB(ids)
		if err != nil {
			return err
		}
		return hostBucket.Put([]byte(data.HostId), value)
	})
}

func (a *alertDao) update(data *entity.AlertData) error {
	return DB.Set(AlertTable, data.AlertId, data)
}

func (a *alertDao) getAtHostID(hostId string) ([]string, error) {
	data := make([]string, 0)

	err := DB.Get(AlertWebsiteTable, hostId, &data)
	if err != nil {
		log.Error("getAtHostID err  = ", err)
	}

	return data, err
}

// Get 读取单条报警；老数据会按消息内容补齐 AlertType。
func (a *alertDao) Get(alertId string) (*entity.AlertData, error) {
	data := &entity.AlertData{}
	err := DB.Get(AlertTable, alertId, &data)
	if err == nil {
		data.AlertType = alertTypeOf(data)
	}
	return data, err
}

// GetList 读取全部报警，并补齐老数据的 AlertType。
func (a *alertDao) GetList() ([]*entity.AlertData, error) {
	list := make([]*entity.AlertData, 0)

	err := DB.View(func(tx *bolt.Tx) error {

		b := tx.Bucket([]byte(AlertTable))
		if b == nil {
			return ISNULL
		}

		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			data := &entity.AlertData{}
			err := json.Unmarshal(v, &data)

			if err != nil {
				return err
			}
			data.AlertType = alertTypeOf(data)
			list = append(list, data)

		}

		return nil
	})

	return list, err
}

// GetAtWebsite 按站点返回报警详情，依赖 AlertWebsiteTable 索引。
func (a *alertDao) GetAtWebsite(hostId string) ([]*entity.AlertData, error) {
	ids, err := a.getAtHostID(hostId)
	if err != nil && !errors.Is(err, ISNULL) {
		return nil, err
	}
	if len(ids) == 0 {
		return make([]*entity.AlertData, 0), nil
	}

	// 按 ID 直接取记录（bolt 的 Get 是 B+Tree 查找），不再全表读 + 双层遍历
	out := make([]*entity.AlertData, 0, len(ids))
	err = DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(AlertTable))
		if b == nil {
			return nil
		}
		for _, id := range ids {
			raw := b.Get([]byte(id))
			if raw == nil {
				continue
			}
			item := &entity.AlertData{}
			if err := json.Unmarshal(raw, item); err != nil {
				continue
			}
			item.AlertType = alertTypeOf(item)
			out = append(out, item)
		}
		return nil
	})
	return out, err
}

func (a *alertDao) GetWebsiteAlertIDList(hostId string) ([]string, error) {
	return a.getAtHostID(hostId)
}

// GetAllWebsiteAlertCounts 一次读取 alert_website_table，避免站点列表 N+1 次 DB 读
func (a *alertDao) GetAllWebsiteAlertCounts() (map[string]int, error) {
	counts := make(map[string]int)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(AlertWebsiteTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			ids := make([]string, 0)
			if err := json.Unmarshal(v, &ids); err != nil {
				return nil // 跳过脏数据，不影响其他站点
			}
			counts[string(k)] = len(ids)
			return nil
		})
	})

	return counts, err
}

// alertTypeOf 兼容老数据：AlertType 字段是后加的，老记录为空，按消息内容推断。
func alertTypeOf(v *entity.AlertData) string {
	if v.AlertType != "" {
		return v.AlertType
	}
	switch {
	case strings.Contains(v.Msg, "超时"):
		return constname.AlertTypeTimeout
	case strings.Contains(v.Msg, "响应时间超过"):
		// 慢响应在探针侧也归为 timeout 类型
		return constname.AlertTypeTimeout
	case strings.Contains(v.Msg, "正文命中敏感词"):
		return constname.AlertTypeKeyword
	case strings.Contains(v.Msg, "状态码"):
		return constname.AlertTypeCode
	case strings.Contains(v.Msg, "请求失败"):
		return constname.AlertTypeErr
	case strings.Contains(v.Msg, "证书"):
		return "ssl"
	}
	return ""
}

// Page 分页查询报警。
// 单次遍历 bucket 完成统计与过滤，避免先 GetList 全量解码、再二次遍历。
// 报警量级较小（千级），仍在内存中排序分页。
func (a *alertDao) Page(page, size int, filter AlertFilter) (*AlertPageData, error) {
	out := &AlertPageData{
		List:   make([]*entity.AlertData, 0),
		Counts: map[string]int{"all": 0, "unread": 0, "timeout": 0, "code": 0, "keyword": 0},
		Hosts:  make([]AlertHost, 0),
	}

	kw := strings.ToLower(strings.TrimSpace(filter.Kw))
	hostMap := make(map[string]string)
	list := make([]*entity.AlertData, 0, 64)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(AlertTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, raw []byte) error {
			v := &entity.AlertData{}
			if json.Unmarshal(raw, v) != nil {
				return nil // 跳过脏数据，不影响整体列表
			}
			v.AlertType = alertTypeOf(v)

			out.Counts["all"]++
			if v.Read == 0 {
				out.Unread++
				out.Counts["unread"]++
			}
			switch v.AlertType {
			case constname.AlertTypeTimeout:
				out.Counts["timeout"]++
			case constname.AlertTypeCode:
				out.Counts["code"]++
			case constname.AlertTypeKeyword:
				out.Counts["keyword"]++
			}
			hostMap[v.HostId] = v.Host

			if matchAlert(v, filter, kw) {
				list = append(list, v)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	for id, host := range hostMap {
		out.Hosts = append(out.Hosts, AlertHost{ID: id, Host: host})
	}
	sort.Slice(out.Hosts, func(i, j int) bool { return out.Hosts[i].Host < out.Hosts[j].Host })

	sort.Slice(list, func(i, j int) bool { return alertNewer(list[i], list[j]) })
	out.Total = len(list)
	out.List = paginateAlerts(list, page, size)
	return out, nil
}

// alertNewer 按规范化时间戳排序；老数据没有 TimeUnix 时把 Date 解析成 Unix 再比，
// 避免「新报警有 timeUnix、老报警没有」时排序退化成字符串比较。
func alertNewer(a, b *entity.AlertData) bool {
	if a == nil {
		return false
	}
	if b == nil {
		return true
	}
	ua, ub := alertUnixTime(a), alertUnixTime(b)
	if ua > 0 && ub > 0 && ua != ub {
		return ua > ub
	}
	return a.Date > b.Date
}

// alertUnixTime 返回报警的排序用 Unix 秒；优先 TimeUnix，老数据回退 Date。
func alertUnixTime(a *entity.AlertData) int64 {
	if a == nil {
		return 0
	}
	if a.TimeUnix > 0 {
		return a.TimeUnix
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(a.Date), time.Local); err == nil {
		return t.Unix()
	}
	return 0
}

// matchAlert 判断单条报警是否命中筛选条件；关键字同时匹配站点、URI 与内容。
func matchAlert(v *entity.AlertData, filter AlertFilter, kw string) bool {
	switch filter.Seg {
	case "unread":
		if v.Read != 0 {
			return false
		}
	case "timeout":
		if v.AlertType != constname.AlertTypeTimeout {
			return false
		}
	case "code":
		if v.AlertType != constname.AlertTypeCode {
			return false
		}
	}
	if filter.Host != "" && v.HostId != filter.Host {
		return false
	}
	if kw != "" {
		text := strings.ToLower(v.Host + " " + v.Uri + " " + v.Msg)
		if !strings.Contains(text, kw) {
			return false
		}
	}
	return true
}

func matchAlertSeg(v *entity.AlertData, seg string) bool {
	// 老数据 alertType 可能为空，先按消息内容兜底识别
	if v.AlertType == "" {
		v.AlertType = alertTypeOf(v)
	}
	switch seg {
	case "unread":
		return v.Read == 0
	case "timeout":
		return v.AlertType == constname.AlertTypeTimeout
	case "code":
		return v.AlertType == constname.AlertTypeCode
	case "keyword":
		return v.AlertType == constname.AlertTypeKeyword
	}
	return true
}

// paginateAlerts 截取一页数据；size<=0 返回全部（兼容旧调用），越界返回空列表。
func paginateAlerts(list []*entity.AlertData, page, size int) []*entity.AlertData {
	if size <= 0 {
		return list
	}
	if page < 1 {
		page = 1
	}

	start := (page - 1) * size
	if start >= len(list) {
		return []*entity.AlertData{}
	}

	end := start + size
	if end > len(list) {
		end = len(list)
	}
	return list[start:end]
}

// Read 标记单条报警为已读。
func (a *alertDao) Read(id string) error {
	alert, err := a.Get(id)
	if err != nil {
		return err
	}

	alert.Read = 1 // 0:未读  1:已读

	return a.update(alert)
}

// ReadBatch 批量标记已读，单个写事务，避免 N 次 fsync
func (a *alertDao) ReadBatch(ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}

	changed := 0
	err := DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(AlertTable))
		if b == nil {
			return fmt.Errorf("%s 表不存在", AlertTable)
		}

		for _, id := range ids {
			raw := b.Get([]byte(id))
			if raw == nil {
				continue
			}

			alert := &entity.AlertData{}
			if err := json.Unmarshal(raw, alert); err != nil {
				continue
			}
			if alert.Read == 1 {
				continue
			}

			alert.Read = 1
			value, err := utils.AnyToJsonB(alert)
			if err != nil {
				return err
			}
			if err := b.Put([]byte(id), value); err != nil {
				return err
			}
			changed++
		}
		return nil
	})

	return changed, err
}

// UnreadCount 未读报警总数，只扫一遍表，不构造分页/站点统计
func (a *alertDao) UnreadCount() (int, error) {
	count := 0
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(AlertTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			alert := &entity.AlertData{}
			if err := json.Unmarshal(v, alert); err != nil {
				return nil // 跳过脏数据
			}
			if alert.Read == 0 {
				count++
			}
			return nil
		})
	})
	return count, err
}

// ReadAll 一次性把所有未读报警标记为已读。
// 放在单个写事务里，避免逐条 DB.Set 触发 N 次 fsync。
func (a *alertDao) ReadAll() error {
	return DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(AlertTable))
		if b == nil {
			return fmt.Errorf("%s 表不存在", AlertTable)
		}

		keys := make([][]byte, 0)
		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			alert := &entity.AlertData{}
			if err := json.Unmarshal(v, alert); err != nil {
				return err
			}
			if alert.Read == 0 {
				keys = append(keys, append([]byte(nil), k...))
			}
		}

		for _, k := range keys {
			raw := b.Get(k)
			if raw == nil {
				continue
			}
			alert := &entity.AlertData{}
			if err := json.Unmarshal(raw, alert); err != nil {
				return err
			}
			alert.Read = 1
			value, err := utils.AnyToJsonB(alert)
			if err != nil {
				return err
			}
			if err := b.Put(k, value); err != nil {
				return err
			}
		}
		return nil
	})
}

// Del 删除单条报警，并同步维护站点报警索引。
func (a *alertDao) Del(id string) error {
	alert, err := a.Get(id)
	if err != nil {
		return err
	}

	websiteAlert, err := a.getAtHostID(alert.HostId)
	if err != nil {
		log.Error("GetAtWebsite err = ", err)
		return err
	}

	for n, v := range websiteAlert {
		if id == v {
			websiteAlert = append(websiteAlert[:n], websiteAlert[n+1:]...)
			break
		}
	}

	err = DB.Set(AlertWebsiteTable, alert.HostId, websiteAlert)
	if err != nil {
		return err
	}

	return DB.Delete(AlertTable, id)
}

// DelBatch 批量删除报警，并在同一事务里维护站点的报警 ID 索引。
// 不存在的 ID 会跳过，返回值是实际删除条数。
func (a *alertDao) DelBatch(ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}

	deleted := 0
	err := DB.Update(func(tx *bolt.Tx) error {
		alertBucket := tx.Bucket([]byte(AlertTable))
		if alertBucket == nil {
			return fmt.Errorf("%s 表不存在", AlertTable)
		}

		// 先删报警，同时记录每个站点被删掉的 ID，供后面维护索引
		removedByHost := make(map[string]map[string]struct{})
		n, delErr := deleteAlertsInTx(alertBucket, ids, removedByHost)
		deleted = n
		if delErr != nil {
			return delErr
		}

		hostBucket := tx.Bucket([]byte(AlertWebsiteTable))
		if hostBucket == nil {
			return nil
		}
		return pruneHostIndex(hostBucket, removedByHost)
	})

	return deleted, err
}

// deleteAlertsInTx 删除报警并收集 hostID -> 被删 ID 集合；脏数据直接跳过不阻断。
func deleteAlertsInTx(alertBucket *bolt.Bucket, ids []string, removedByHost map[string]map[string]struct{}) (int, error) {
	deleted := 0
	for _, id := range ids {
		raw := alertBucket.Get([]byte(id))
		if raw == nil {
			continue
		}

		alert := &entity.AlertData{}
		if err := json.Unmarshal(raw, alert); err != nil {
			continue
		}
		if err := alertBucket.Delete([]byte(id)); err != nil {
			return deleted, err
		}
		deleted++

		if alert.HostId == "" {
			continue
		}
		if removedByHost[alert.HostId] == nil {
			removedByHost[alert.HostId] = make(map[string]struct{})
		}
		removedByHost[alert.HostId][id] = struct{}{}
	}
	return deleted, nil
}

// pruneHostIndex 从站点报警索引里剔除已删除的 ID；索引为空时直接删掉该站点 key。
func pruneHostIndex(hostBucket *bolt.Bucket, removedByHost map[string]map[string]struct{}) error {
	for hostID, removed := range removedByHost {
		raw := hostBucket.Get([]byte(hostID))
		if raw == nil {
			continue
		}

		alertIDs := make([]string, 0)
		if err := json.Unmarshal(raw, &alertIDs); err != nil {
			continue
		}

		next := make([]string, 0, len(alertIDs))
		for _, id := range alertIDs {
			if _, drop := removed[id]; drop {
				continue
			}
			next = append(next, id)
		}

		if len(next) == 0 {
			if err := hostBucket.Delete([]byte(hostID)); err != nil {
				return err
			}
			continue
		}

		value, err := utils.AnyToJsonB(next)
		if err != nil {
			return err
		}
		if err := hostBucket.Put([]byte(hostID), value); err != nil {
			return err
		}
	}
	return nil
}

// deleteHostAlertsInTx 删除某站点的全部报警记录与索引，调用方负责事务。
func deleteHostAlertsInTx(tx *bolt.Tx, hostID string) error {
	hostBucket := tx.Bucket([]byte(AlertWebsiteTable))
	if hostBucket == nil {
		return nil
	}

	raw := hostBucket.Get([]byte(hostID))
	if raw == nil {
		return hostBucket.Delete([]byte(hostID))
	}

	ackBucket := tx.Bucket([]byte(AlertTable))
	if ackBucket != nil {
		ids := make([]string, 0)
		if err := json.Unmarshal(raw, &ids); err == nil {
			for _, id := range ids {
				if err := ackBucket.Delete([]byte(id)); err != nil {
					return err
				}
			}
		}
	}
	return hostBucket.Delete([]byte(hostID))
}

// resetHostAlertStateInTx 清空某站点报警后重置报警开启状态，
// 否则站点仍在故障时，后续失败因为 AlertOpen=true 不会再产生新报警。
func resetHostAlertStateInTx(tx *bolt.Tx, hostID string) error {
	b := tx.Bucket([]byte(WebsiteStatusTable))
	if b == nil {
		return nil
	}

	prefix := []byte(hostID + "|")
	type pair struct{ k, v []byte }
	items := make([]pair, 0)

	_ = b.ForEach(func(k, v []byte) error {
		if bytes.HasPrefix(k, prefix) {
			items = append(items, pair{append([]byte(nil), k...), append([]byte(nil), v...)})
		}
		return nil
	})

	for _, it := range items {
		st := &MonitorStatus{}
		if err := json.Unmarshal(it.v, st); err != nil {
			continue
		}
		st.AlertOpen = false
		st.Consecutive = 0
		st.FirstAlert = 0
		value, err := utils.AnyToJsonB(st)
		if err != nil {
			return err
		}
		if err := b.Put(it.k, value); err != nil {
			return err
		}
	}
	return nil
}

// resetAllAlertStateInTx 清空全部报警后重置所有站点的报警开启状态。
func resetAllAlertStateInTx(tx *bolt.Tx) error {
	b := tx.Bucket([]byte(WebsiteStatusTable))
	if b == nil {
		return nil
	}

	type pair struct{ k, v []byte }
	items := make([]pair, 0)
	_ = b.ForEach(func(k, v []byte) error {
		items = append(items, pair{append([]byte(nil), k...), append([]byte(nil), v...)})
		return nil
	})

	for _, it := range items {
		st := &MonitorStatus{}
		if err := json.Unmarshal(it.v, st); err != nil {
			continue
		}
		st.AlertOpen = false
		st.Consecutive = 0
		st.FirstAlert = 0
		value, err := utils.AnyToJsonB(st)
		if err != nil {
			return err
		}
		if err := b.Put(it.k, value); err != nil {
			return err
		}
	}
	return nil
}

// Clear 清空指定站点的报警，并重置该站点的报警开启状态与冷却键。
func (a *alertDao) Clear(hostId string) error {
	return DB.Update(func(tx *bolt.Tx) error {
		if err := deleteHostAlertsInTx(tx, hostId); err != nil {
			return err
		}
		if err := deletePrefixInTx(tx, AlertCooldownTable, hostId+"|"); err != nil {
			return err
		}
		if err := deletePrefixInTx(tx, AlertConfirmTable, hostId+"|"); err != nil {
			return err
		}
		return resetHostAlertStateInTx(tx, hostId)
	})
}

// ClearAll 清空全部报警、索引、冷却键，并重置所有站点的报警开启状态。
func (a *alertDao) ClearAll() error {
	return DB.Update(func(tx *bolt.Tx) error {
		// 用逐 key 删除而不是 DeleteBucket：bucket 保留，读接口不会报“表不存在”
		for _, table := range []string{AlertTable, AlertWebsiteTable, AlertCooldownTable, AlertConfirmTable} {
			if err := clearBucketInTx(tx, table); err != nil {
				return err
			}
		}
		return resetAllAlertStateInTx(tx)
	})
}

// AddAlert 记录报警并发送通知。
func AddAlert(mLog *entity.MonitorLog) {
	addAlert(mLog, true)
}

// AddAlertQuiet 记录报警但**不发通知**：用于抖动窗口内的重复异常，
// 页面上仍能看到这条记录，只是不再重复推邮件/Webhook。
func AddAlertQuiet(mLog *entity.MonitorLog) {
	addAlert(mLog, false)
}

func addAlert(mLog *entity.MonitorLog, notify bool) {
	if mLog == nil {
		return
	}

	alert := &entity.AlertData{
		AlertId:         utils.IDStr(),
		HostId:          mLog.HostId,
		Host:            mLog.Host,
		AlertType:       mLog.AlertType,
		Date:            mLog.Time,
		TimeUnix:        mLog.TimeUnix,
		Uri:             mLog.Uri,
		UriCode:         mLog.UriCode,
		UriMs:           mLog.UriMs,
		UriType:         mLog.UriType,
		ContrastUri:     mLog.ContrastUri,
		ContrastUriCode: mLog.ContrastUriCode,
		ContrastUriMs:   mLog.ContrastUriMs,
		Ping:            mLog.Ping,
		PingMs:          mLog.PingMs,
		Msg:             mLog.Msg,
		MonitorName:     mLog.MonitorName,
		MonitorIP:       mLog.MonitorIP,
		MonitorAddr:     mLog.MonitorAddr,
		ClientIP:        mLog.ClientIP,
		Read:            0,
		ConfirmCount:    mLog.ConfirmCount,
		RepeatCount:     mLog.RepeatCount,
		Keyword:         mLog.Keyword,
		KeywordSnippet:  mLog.KeywordSnippet,
	}

	if err := new(alertDao).set(alert); err != nil {
		log.Error("保存报警失败: ", err)
		return
	}

	if !notify {
		log.InfoF("抖动窗口内重复异常，已记录但不通知: %s %s", mLog.Host, mLog.Msg)
		return
	}

	// 报警 Webhook + 邮件统一走「落库记录 + 异步投递 + 失败重试」：
	// 以前失败只写一条日志就丢掉，现在通知记录页能看到送达状态并手动重试。
	switch mLog.AlertType {
	case constname.AlertTypeErr, constname.AlertTypeCode, constname.AlertTypeTimeout,
		constname.AlertTypeSSL, constname.AlertTypeKeyword:
		log.Info("发送报警通知...")
		NotifyAlertDelivery(alert, "alert", "监测报警通知!", NewAlertBody(mLog))
	default:
		// 其他类型（如 probe）只推 Webhook：邮件正文用空串表示不发邮件
		NotifyAlertDelivery(alert, "alert", "监测报警通知!", "")
	}
}

// AddRecoveryAlert 记录恢复事件，并发送恢复通知。
func AddRecoveryAlert(mLog *entity.MonitorLog) {
	if mLog == nil {
		return
	}

	alert := &entity.AlertData{
		AlertId:         utils.IDStr(),
		HostId:          mLog.HostId,
		Host:            mLog.Host,
		AlertType:       constname.AlertTypeRecovery,
		Date:            mLog.Time,
		TimeUnix:        mLog.TimeUnix,
		Uri:             mLog.Uri,
		UriCode:         mLog.UriCode,
		UriMs:           mLog.UriMs,
		UriType:         constname.URIHealth,
		ContrastUri:     mLog.ContrastUri,
		ContrastUriCode: mLog.ContrastUriCode,
		ContrastUriMs:   mLog.ContrastUriMs,
		Ping:            mLog.Ping,
		PingMs:          mLog.PingMs,
		Msg:             "站点已恢复，最近一次健康检查正常",
		MonitorName:     mLog.MonitorName,
		MonitorIP:       mLog.MonitorIP,
		MonitorAddr:     mLog.MonitorAddr,
		ClientIP:        mLog.ClientIP,
		Read:            0,
	}

	if err := new(alertDao).set(alert); err != nil {
		log.Error("保存恢复记录失败: ", err)
		return
	}
	NotifyAlertDelivery(alert, "recovery", "监测恢复通知!",
		fmt.Sprintf("站点 %s 已恢复，最近一次健康检查正常。", mLog.Host))
}

// AlertBody 报警通知
type AlertBody struct {
	Synopsis string
	Tr       []*AlertTd
}

// AlertTd 邮件表格中的一行。
type AlertTd struct {
	Date       string
	Host       string
	Uri        string
	Code       int
	Ms         int64
	NetworkEnv string
	Msg        string
	Monitor    string
}

func (a *AlertBody) Html() string {
	// 站点、URI、报警信息都来自探针上报，属于不可信输入，
	// 必须转义后再拼进 HTML，否则消息里的标签会破坏邮件结构。
	body := ""
	synopsis := fmt.Sprintf("<h3>%s</h3>", html.EscapeString(a.Synopsis))
	tr := ""
	for _, v := range a.Tr {
		tr += fmt.Sprintf("<tr><td>%s</td><td>%s</td><td>%s</td><td>%d</td><td>%dms</td><td>%s</td><td>%s</td><td>%s</td></tr>",
			html.EscapeString(v.Date), html.EscapeString(v.Host), html.EscapeString(v.Uri),
			v.Code, v.Ms, html.EscapeString(v.NetworkEnv), html.EscapeString(v.Msg), html.EscapeString(v.Monitor))
	}

	thead := `<thead><tr>
		<th width="auto">监测时间</th>
		<th width="auto">站点</th>
		<th width="auto">链接</th>
		<th width="auto">请求状态码</th>
		<th width="auto">响应时间</th>
		<th width="auto">网络环境</th>
		<th width="auto">报警信息</th>
		<th width="auto">监测器</th>
	</tr></thead>`

	table := fmt.Sprintf(`<table border="1" cellspacing="0">%s<tbody>%s</tbody></table>`, thead, tr)
	body = synopsis + table
	return body
}

func createAlertBody(mLog *entity.MonitorLog) *AlertTd {
	td := &AlertTd{
		Date: mLog.Time,
		Host: mLog.Host,
		Uri:  mLog.Uri,
		Code: mLog.UriCode,
		Ms:   mLog.UriMs,
		Msg:  mLog.Msg,
	}

	td.NetworkEnv = fmt.Sprintf("对照组=> %s ms:%d | Ping=> %s ms:%d ",
		mLog.ContrastUri, mLog.ContrastUriMs, mLog.Ping, mLog.PingMs)
	td.Monitor = fmt.Sprintf("%s| %s| %s", mLog.MonitorName, mLog.MonitorIP, mLog.MonitorAddr)
	return td
}

// NewAlertBody 生成单条报警的邮件 HTML。
func NewAlertBody(mLog *entity.MonitorLog) string {
	alert := &AlertBody{
		Synopsis: "监测到" + mLog.Host + "网站出现问题，请快速前往检查并处理!",
		Tr:       make([]*AlertTd, 0),
	}

	alert.Tr = append(alert.Tr, createAlertBody(mLog))

	return alert.Html()
}

// NewAlertBodyAtList 生成多条报警的邮件 HTML。
func NewAlertBodyAtList(mLogs []*entity.MonitorLog) (string, error) {
	if len(mLogs) < 1 {
		return "", fmt.Errorf("报警日志为空")
	}
	alert := &AlertBody{
		Synopsis: "监测到" + mLogs[0].Host + "等网站出现问题，请快速前往检查并处理!",
		Tr:       make([]*AlertTd, 0),
	}

	for _, v := range mLogs {
		alert.Tr = append(alert.Tr, createAlertBody(v))
	}

	return alert.Html(), nil
}
