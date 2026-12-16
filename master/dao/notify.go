package dao

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	"website-monitor/master/entity"
)

// 通知投递的重试参数。
const (
	// NotifyMaxTry 默认最大尝试次数（首次 + 2 次自动重试）。
	NotifyMaxTry = 3
	// notifyRetryBase 首次重试延迟；之后按 2 倍指数退避。
	notifyRetryBase = 30 * time.Second
	// notifyRetryMax 单次重试延迟上限。
	notifyRetryMax = 30 * time.Minute
	// notifyWorkers 同时投递的 worker 数。
	notifyWorkers = 3
)

// notifyDelay 第 attempt 次失败后应等待多久再重试。
func notifyDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := notifyRetryBase
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= notifyRetryMax {
			return notifyRetryMax
		}
	}
	if d > notifyRetryMax {
		return notifyRetryMax
	}
	return d
}

// truncateNotify 截断过长的正文，避免单条记录把 Bolt 撑大；页面只看摘要。
func truncateNotify(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "...(已截断)"
}

// notifyCreate 生成并落库一条通知记录（状态 pending，随后由 worker 投递）。
func notifyCreate(rec *entity.NotifyRecord) error {
	if rec == nil {
		return errors.New("通知记录为空")
	}
	if rec.ID == "" {
		rec.ID = utils.IDStr()
	}
	if rec.MaxTry <= 0 {
		rec.MaxTry = NotifyMaxTry
	}
	rec.Status = entity.NotifyStatusPending
	rec.Body = truncateNotify(rec.Body, 8000)
	now := time.Now().Unix()
	rec.CreatedAt = now
	rec.UpdatedAt = now
	rec.NextRetry = now
	return DB.Set(NotifyRecordTable, rec.ID, rec)
}

// GetNotifyRecord 读取单条通知记录。
func GetNotifyRecord(id string) (*entity.NotifyRecord, error) {
	rec := &entity.NotifyRecord{}
	err := DB.Get(NotifyRecordTable, id, rec)
	if errors.Is(err, ISNULL) {
		return nil, errors.New("通知记录不存在")
	}
	return rec, err
}

// UpdateNotifyRecord 回写通知记录状态。
func UpdateNotifyRecord(rec *entity.NotifyRecord) error {
	if rec == nil || rec.ID == "" {
		return errors.New("通知记录为空")
	}
	rec.UpdatedAt = time.Now().Unix()
	return DB.Set(NotifyRecordTable, rec.ID, rec)
}

// NotifyFilter 通知记录筛选。
type NotifyFilter struct {
	Channel string // mail / webhook
	Status  string // pending / success / failed
	Kw      string // 站点、目标、错误、标题
	Page    int
	Size    int
}

// NotifyPageData 通知记录分页结果。
type NotifyPageData struct {
	List    []*entity.NotifyRecord      `json:"list"`
	Total   int                         `json:"total"`
	Summary *entity.NotifyRecordSummary `json:"summary"`
	HasMore bool                        `json:"hasMore"`
}

// ListNotifyRecords 分页查询通知记录（按创建时间倒序），同时返回全量统计。
func ListNotifyRecords(filter NotifyFilter) (*NotifyPageData, error) {
	list := make([]*entity.NotifyRecord, 0)
	summary := &entity.NotifyRecordSummary{}

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(NotifyRecordTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			rec := &entity.NotifyRecord{}
			if err := jsonUnmarshalNotify(v, rec); err != nil {
				return nil
			}
			summary.Total++
			switch rec.Status {
			case entity.NotifyStatusSuccess:
				summary.Success++
			case entity.NotifyStatusFailed:
				summary.Failed++
			case entity.NotifyStatusPending:
				summary.Pending++
			}
			if rec.Channel == entity.NotifyChannelWebhook {
				summary.Webhook++
			} else {
				summary.Mail++
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	kw := strings.ToLower(strings.TrimSpace(filter.Kw))
	err = DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(NotifyRecordTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			rec := &entity.NotifyRecord{}
			if err := jsonUnmarshalNotify(v, rec); err != nil {
				return nil
			}
			if filter.Channel != "" && rec.Channel != filter.Channel {
				return nil
			}
			if filter.Status != "" && rec.Status != filter.Status {
				return nil
			}
			if kw != "" {
				text := strings.ToLower(rec.Host + " " + rec.Target + " " + rec.Title + " " + rec.LastError + " " + rec.Event)
				if !strings.Contains(text, kw) {
					return nil
				}
			}
			list = append(list, rec)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt != list[j].CreatedAt {
			return list[i].CreatedAt > list[j].CreatedAt
		}
		return list[i].ID > list[j].ID
	})

	page, size := filter.Page, filter.Size
	if page < 1 {
		page = 1
	}
	if size <= 0 {
		size = 20
	}
	start := (page - 1) * size
	if start > len(list) {
		start = len(list)
	}
	end := start + size
	if end > len(list) {
		end = len(list)
	}

	return &NotifyPageData{
		List:    list[start:end],
		Total:   len(list),
		Summary: summary,
		HasMore: end < len(list),
	}, nil
}

// NotifyStats 返回通知记录统计（供页面 KPI 使用）。
func NotifyStats() (*entity.NotifyRecordSummary, error) {
	page, err := ListNotifyRecords(NotifyFilter{Page: 1, Size: 1})
	if err != nil {
		return nil, err
	}
	return page.Summary, nil
}

// ClearFinishedNotifyRecords 清空已完成（成功/失败）的记录；pending 保留。
func ClearFinishedNotifyRecords() (int, error) {
	removed := 0
	err := DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(NotifyRecordTable))
		if b == nil {
			return nil
		}
		ids := make([]string, 0)
		_ = b.ForEach(func(k, v []byte) error {
			rec := &entity.NotifyRecord{}
			if err := jsonUnmarshalNotify(v, rec); err != nil {
				return nil
			}
			if rec.Status != entity.NotifyStatusPending {
				ids = append(ids, string(k))
			}
			return nil
		})
		for _, id := range ids {
			if err := b.Delete([]byte(id)); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	return removed, err
}

// PurgeOldNotifyRecords 删除超过 days 天的已结束通知记录；pending 不删。
func PurgeOldNotifyRecords(days int) (int, error) {
	if days <= 0 {
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -days).Unix()

	removed := 0
	err := DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(NotifyRecordTable))
		if b == nil {
			return nil
		}
		ids := make([]string, 0)
		_ = b.ForEach(func(k, v []byte) error {
			rec := &entity.NotifyRecord{}
			if err := jsonUnmarshalNotify(v, rec); err != nil {
				return nil
			}
			if rec.Status != entity.NotifyStatusPending && rec.CreatedAt < cutoff {
				ids = append(ids, string(k))
			}
			return nil
		})
		for _, id := range ids {
			if err := b.Delete([]byte(id)); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	return removed, err
}

// ListPendingNotifyRecords 返回仍在重试中的记录（按下次重试时间升序）。
func ListPendingNotifyRecords() ([]*entity.NotifyRecord, error) {
	out := make([]*entity.NotifyRecord, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(NotifyRecordTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			rec := &entity.NotifyRecord{}
			if err := jsonUnmarshalNotify(v, rec); err != nil {
				return nil
			}
			if rec.Status == entity.NotifyStatusPending {
				out = append(out, rec)
			}
			return nil
		})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].NextRetry < out[j].NextRetry })
	return out, err
}

// 投递队列：worker 从 channel 取记录 ID，按记录快照发送。
var (
	notifyQueue     = make(chan string, 256)
	notifyStartOnce sync.Once
	notifyPendingMu sync.Mutex
	notifyPending   = make(map[string]bool) // 已在队列/定时器中的记录，避免重复调度
)

func startNotifyWorkers() {
	notifyStartOnce.Do(func() {
		for i := 0; i < notifyWorkers; i++ {
			go func() {
				for id := range notifyQueue {
					deliverNotifyRecord(id)
					notifyPendingMu.Lock()
					delete(notifyPending, id)
					notifyPendingMu.Unlock()
				}
			}()
		}
	})
}

// EnqueueNotifyDelivery 把记录放入投递队列，等待 worker 发送。
func EnqueueNotifyDelivery(id string) {
	enqueueNotifyDelivery(id, false)
}

// enqueueNotifyDelivery 入队；force=true 时清掉「已在队列/定时器中」的去重标记，
// 用于手动重试——此时记录可能正处在退避等待窗口里。
func enqueueNotifyDelivery(id string, force bool) {
	if id == "" {
		return
	}
	startNotifyWorkers()
	notifyPendingMu.Lock()
	if force {
		delete(notifyPending, id)
	}
	if notifyPending[id] {
		notifyPendingMu.Unlock()
		return
	}
	notifyPending[id] = true
	notifyPendingMu.Unlock()

	select {
	case notifyQueue <- id:
	default:
		notifyPendingMu.Lock()
		delete(notifyPending, id)
		notifyPendingMu.Unlock()
		log.Error("通知投递队列已满，本次通知转入待重试: ", id)
		if rec, err := GetNotifyRecord(id); err == nil && rec != nil {
			rec.LastError = "通知队列已满，等待重试"
			rec.NextRetry = time.Now().Add(notifyRetryBase).Unix()
			rec.Attempt++
			_ = UpdateNotifyRecord(rec)
			scheduleNotifyRetry(id, notifyRetryBase)
		}
	}
}

// scheduleNotifyRetry 延迟把记录重新放入投递队列。
func scheduleNotifyRetry(id string, delay time.Duration) {
	if delay < 0 {
		delay = 0
	}
	notifyPendingMu.Lock()
	if notifyPending[id] {
		notifyPendingMu.Unlock()
		return
	}
	notifyPending[id] = true
	notifyPendingMu.Unlock()

	time.AfterFunc(delay, func() {
		startNotifyWorkers()
		select {
		case notifyQueue <- id:
		default:
			notifyPendingMu.Lock()
			delete(notifyPending, id)
			notifyPendingMu.Unlock()
			log.Error("通知重试队列已满，等待下一轮恢复: ", id)
		}
	})
}

// ResumeNotifyRetries 启动时恢复所有 pending 记录的重试调度。
func ResumeNotifyRetries() {
	records, err := ListPendingNotifyRecords()
	if err != nil {
		log.Error("恢复通知重试失败: ", err)
		return
	}
	if len(records) == 0 {
		return
	}
	now := time.Now().Unix()
	for _, rec := range records {
		delay := time.Duration(rec.NextRetry-now) * time.Second
		if delay < 0 {
			delay = 0
		}
		scheduleNotifyRetry(rec.ID, delay)
	}
	log.Info("已恢复通知重试任务: ", len(records))
}

// ManualRetryNotify 手动触发一次通知重试（不受自动重试次数限制）。
func ManualRetryNotify(id string) error {
	rec, err := GetNotifyRecord(id)
	if err != nil {
		return err
	}
	if rec.Status == entity.NotifyStatusSuccess {
		return errors.New("该通知已发送成功，无需重试")
	}
	rec.Status = entity.NotifyStatusPending
	rec.NextRetry = time.Now().Unix()
	rec.FinishedAt = 0
	if err := UpdateNotifyRecord(rec); err != nil {
		return err
	}
	enqueueNotifyDelivery(rec.ID, true)
	return nil
}

// deliverNotifyRecord 执行一次真实投递并回写状态。
func deliverNotifyRecord(id string) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("通知投递异常: ", r)
		}
	}()

	rec, err := GetNotifyRecord(id)
	if err != nil {
		log.Error("读取通知记录失败: ", id, " ", err)
		return
	}
	if rec.Status == entity.NotifyStatusSuccess {
		return
	}

	now := time.Now().Unix()
	rec.Attempt++
	rec.UpdatedAt = now

	sendErr := deliverNotify(rec)
	if sendErr == nil {
		rec.Status = entity.NotifyStatusSuccess
		rec.LastError = ""
		rec.FinishedAt = now
		rec.NextRetry = 0
		if err := UpdateNotifyRecord(rec); err != nil {
			log.Error("保存通知成功状态失败: ", err)
		}
		return
	}

	rec.LastError = sendErr.Error()
	if rec.Attempt >= rec.MaxTry {
		rec.Status = entity.NotifyStatusFailed
		rec.FinishedAt = now
		rec.NextRetry = 0
		if err := UpdateNotifyRecord(rec); err != nil {
			log.Error("保存通知失败状态失败: ", err)
		}
		log.WarnF("通知重试耗尽（%d 次）放弃投递: %s %s 原因: %s", rec.Attempt, rec.Channel, rec.Target, rec.LastError)
		return
	}

	delay := notifyDelay(rec.Attempt)
	rec.Status = entity.NotifyStatusPending
	rec.NextRetry = now + int64(delay.Seconds())
	if err := UpdateNotifyRecord(rec); err != nil {
		log.Error("保存通知重试状态失败: ", err)
	}
	scheduleNotifyRetry(id, delay)
}

// deliverNotify 按记录快照投递一次。
//
// 邮件：读当前 SMTP 配置发送（配置变更后重试也按最新配置）；
// Webhook：使用记录里保存的 URL/Method/Header/已渲染 Body，配置改动不会影响已排队消息。
func deliverNotify(rec *entity.NotifyRecord) error {
	if rec.Channel == entity.NotifyChannelWebhook {
		return deliverWebhookRecord(rec)
	}
	return deliverMailRecord(rec)
}

// notifyTargetSummaryMail 生成脱敏后的收件人摘要，避免整串收件人落库。
func notifyTargetSummaryMail(toList string) string {
	items := strings.Split(toList, ";")
	out := make([]string, 0, len(items))
	for _, item := range items {
		v := strings.TrimSpace(item)
		if v == "" {
			continue
		}
		if at := strings.Index(v, "@"); at > 0 {
			out = append(out, v[:1]+"***"+v[at:])
		} else {
			out = append(out, v)
		}
	}
	return strings.Join(out, ";")
}

// notifyTargetSummaryWebhook 截断 Webhook 地址，保留 host 便于识别。
func notifyTargetSummaryWebhook(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if len(u) > 96 {
		u = u[:96] + "..."
	}
	return u
}

// NotifyAlertDelivery 报警/恢复的邮件与 Webhook 统一走「先落库记录、再异步投递 + 失败重试」。
//
// mailBody 为空或邮件未配置时跳过邮件；Webhook 未配置时跳过 Webhook。
// 返回创建的记录 ID（便于测试与页面跳转）。
func NotifyAlertDelivery(alert *entity.AlertData, event, mailTitle, mailBody string) []string {
	if alert == nil {
		return nil
	}

	ids := make([]string, 0, 2)

	// 邮件：只有配置完整且开启时才创建记录
	if strings.TrimSpace(mailBody) != "" && NewMail().IsMail() {
		mailCfg, _ := NewMail().GetMail()
		rec := &entity.NotifyRecord{
			Channel: entity.NotifyChannelMail,
			Event:   event,
			HostID:  alert.HostId,
			Host:    alert.Host,
			Target:  notifyTargetSummaryMail(mailCfg.ToList),
			Title:   mailTitle,
			Body:    mailBody,
		}
		if err := notifyCreate(rec); err != nil {
			log.Error("创建邮件通知记录失败: ", err)
		} else {
			ids = append(ids, rec.ID)
			EnqueueNotifyDelivery(rec.ID)
		}
	}

	// Webhook：记录当时渲染好的请求快照，重试不依赖后续配置修改
	rawURL, scope := resolveWebhookURL(alert.HostId)
	if rawURL != "" {
		cfg, err := NewWebhook().Get()
		if err != nil || cfg == nil {
			cfg = &entity.Webhook{}
		}
		payload := buildWebhookPayload(alert, event, scope)
		if payload != nil {
			cfgCopy := *cfg
			cfgCopy.URL = rawURL
			req, bodyText, reqErr := buildWebhookRequest(rawURL, &cfgCopy, payload)

			rec := &entity.NotifyRecord{
				Channel: entity.NotifyChannelWebhook,
				Event:   event,
				HostID:  alert.HostId,
				Host:    alert.Host,
				Target:  notifyTargetSummaryWebhook(rawURL),
				URL:     rawURL,
				Title:   webhookTitle(payload),
				Body:    bodyText,
			}
			if reqErr != nil {
				rec.LastError = reqErr.Error()
			} else if req != nil {
				rec.Method = req.Method
				rec.ContentType = req.Header.Get("Content-Type")
				rec.Header = make(map[string]string, len(cfgCopy.Header))
				for k, v := range cfgCopy.Header {
					rec.Header[k] = v
				}
			}
			if err := notifyCreate(rec); err != nil {
				log.Error("创建 Webhook 通知记录失败: ", err)
			} else {
				ids = append(ids, rec.ID)
				EnqueueNotifyDelivery(rec.ID)
			}
		}
	}
	return ids
}
