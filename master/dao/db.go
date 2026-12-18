package dao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
)

// Table
const (
	MailTable                = "mail_table"
	WebSiteTable             = "website_table"
	WebSiteInfoTable         = "website_Info_table"
	WebsiteAlarmRuleTable    = "website_alarm_rule_table"
	WebsiteScanCheckUpTable  = "website_scan_checkup_table"
	WebSiteURITable          = "website_url_table"
	WebSiteUrlPointTable     = "website_url_point_table"
	WebSiteAlertTable        = "website_alert_table"
	IPTable                  = "ip_table"
	IPLocTable               = "ip_loc_table" // IP 属地解析结果缓存（JSON）
	MasterConfTable          = "master_conf_table"
	HistoryWebsiteTDKITable  = "History_WebsiteTDKI_table"
	HistoryIpTable           = "History_Ip_table"
	HistoryNsLookUpTable     = "History_NsLookUp_table"
	HistoryWhoisTable        = "History_Whois_table"
	HistoryICPTable          = "History_ICP_table"
	HistoryPingTable         = "History_Ping_table"
	HistorySSLTable          = "History_SSL_table"
	HistoryWebsiteInfoTable  = "History_WebsiteInfo_table"
	AlertTable               = "alert_table"
	AlertWebsiteTable        = "alert_website_table"
	WebsiteStatusTable       = "website_status_table"
	AlertCooldownTable       = "alert_cooldown_table"
	AlertConfirmTable        = "alert_confirm_table" // Random/Point/Probe 连续确认状态
	WebhookTable             = "webhook_table"
	RequestTable             = "Request_Table"             // Request
	RequestDirTable          = "RequestDir_Table"          // RequestDir
	RequestCookieTable       = "RequestCookie_Table"       // RequestCookie
	RequestGlobalHeaderTable = "RequestGlobalHeader_Table" // RequestGlobalHeader
	RequestNowListTable      = "RequestNowList_Table"      // RequestNowList 导航栏上的请求
	RequestDraftTable        = "RequestDraft_Table"        // 请求器标签页的编辑草稿
	RequestSavedTable        = "RequestSaved_Table"        // 保存的请求
	APITestCollectionTable   = "apitest_collection_table"  // 接口测试集合
	APITestCaseTable         = "apitest_case_table"        // 接口测试用例
	APITestRunTable          = "apitest_run_table"         // 接口测试运行报告
	StressTestRunTable       = "stress_test_run_table"     // 压力测试报告
	PenTestRunTable          = "pentest_run_table"         // 渗透测试报告
	NotifyRecordTable        = "notify_record_table"       // 邮件 / Webhook 投递记录（含重试状态）
	SubdomainTaskTable       = "subdomain_task_table"      // 子域名探索任务与结果
	SubdomainHistoryTable    = "subdomain_history_table"   // 子域名探索历史摘要
	SubdomainDictTable       = "subdomain_dict_table"      // 子域名探索自定义字典
	SubdomainIgnoreTable     = "subdomain_ignore_table"    // 子域名探索忽略名单
	CCPreflightRunTable      = "cc_preflight_run_table"    // CC 压测预演报告
	NmapRunTable             = "nmap_run_table"            // Nmap 深度扫描报告
)

// KeyName
const (
	MailConfKeyName           = "mail_conf"
	WebhookConfKeyName        = "webhook_conf"
	MonitorErrInfoKeyName     = "MonitorErrInfo"
	IncrementKeyName          = "Increment"
	MasterConfKeyName         = "master_conf"
	HistoryWebsiteTDKIKeyName = "History_WebsiteTDKI_KEY"
	HistoryIpKeyName          = "History_Ip_KEY"
	HistoryNsLookUpKeyName    = "History_NsLookUp_KEY"
	HistoryWhoisKeyName       = "History_Whois_KEY"
	HistoryICPKeyName         = "History_ICP_KEY"
	HistoryPingKeyName        = "History_Ping_KEY"
	HistorySSLKeyName         = "History_SSL_KEY"
	HistoryWebsiteInfoKeyName = "History_WebsiteInfo_KEY"
)

var (
	DBPath = "./data.db"
	Tables = []string{
		MailTable, WebSiteTable, WebSiteInfoTable, WebsiteAlarmRuleTable, WebsiteScanCheckUpTable,
		WebSiteURITable, WebSiteUrlPointTable, WebSiteAlertTable, IPTable, MasterConfTable,
		IPLocTable,
		HistoryWebsiteTDKITable, HistoryIpTable, HistoryNsLookUpTable, HistoryWhoisTable, HistoryICPTable,
		HistoryPingTable, HistorySSLTable, HistoryWebsiteInfoTable, AlertTable, AlertWebsiteTable,
		WebsiteStatusTable, AlertCooldownTable, AlertConfirmTable,
		WebhookTable,
		RequestTable, RequestDirTable, RequestCookieTable, RequestGlobalHeaderTable, RequestNowListTable,
		RequestDraftTable, RequestSavedTable,
		APITestCollectionTable, APITestCaseTable, APITestRunTable,
		StressTestRunTable,
		PenTestRunTable,
		NotifyRecordTable,
		SubdomainTaskTable, SubdomainHistoryTable, SubdomainDictTable, SubdomainIgnoreTable,
		CCPreflightRunTable,
		NmapRunTable,
	}
	DB           = NewLocalDB(DBPath, Tables)
	ISNULL       = fmt.Errorf("ISNULL")
	errDBNotInit = errors.New("数据库未初始化")
)

// LocalDB 单进程内只保留一个 *bolt.DB 连接。
// Bolt 的读事务（View）可并发，写事务（Update）串行；
// 每次操作重新 bolt.Open 会拿独占文件锁，导致所有读写排队，必须避免。
type LocalDB struct {
	Path   string
	Tables []string
	Conn   *bolt.DB
}

// NewLocalDB 创建数据库句柄，Init 前不会真正打开文件。
func NewLocalDB(path string, tables []string) *LocalDB {
	return &LocalDB{
		Path:   path,
		Tables: tables,
	}
}

// Init 打开数据库并创建缺失的桶，进程退出前不再关闭。
func (ldb *LocalDB) Init() {
	if ldb.Conn != nil {
		return
	}

	db, err := bolt.Open(ldb.Path, 0600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		log.Panic(err)
	}
	ldb.Conn = db

	err = db.Update(func(tx *bolt.Tx) error {
		for _, table := range ldb.Tables {
			if tx.Bucket([]byte(table)) != nil {
				continue
			}
			log.Info("创建数据表 : ", table)
			if _, err := tx.CreateBucket([]byte(table)); err != nil {
				return fmt.Errorf("创建数据表 %s 失败: %w", table, err)
			}
		}
		return nil
	})
	if err != nil {
		log.Panic(err)
	}

	log.Info("数据库已打开: ", ldb.Path)
}

// Close 仅在进程退出时调用
func (ldb *LocalDB) Close() {
	if ldb.Conn == nil {
		return
	}
	if err := ldb.Conn.Close(); err != nil {
		log.Error("关闭数据库失败: ", err)
	}
	ldb.Conn = nil
}

func (ldb *LocalDB) conn() (*bolt.DB, error) {
	if ldb.Conn == nil {
		return nil, errDBNotInit
	}
	return ldb.Conn, nil
}

// View 只读事务，可并发调用
func (ldb *LocalDB) View(fn func(tx *bolt.Tx) error) error {
	db, err := ldb.conn()
	if err != nil {
		return err
	}
	return db.View(fn)
}

// Update 读写事务，进程内串行
func (ldb *LocalDB) Update(fn func(tx *bolt.Tx) error) error {
	db, err := ldb.conn()
	if err != nil {
		return err
	}
	return db.Update(fn)
}

// Get 读取一个 key 并反序列化到 data；不存在时返回 ISNULL。
// setJSONInTx 在已有事务里写入一条 JSON 记录，表不存在时自动创建。
// 多表关联写入（站点+报警规则+扫描配置）必须共用一个事务，避免部分成功。
func setJSONInTx(tx *bolt.Tx, table, key string, data interface{}) error {
	value, err := utils.AnyToJsonB(data)
	if err != nil {
		return err
	}

	b := tx.Bucket([]byte(table))
	if b == nil {
		b, err = tx.CreateBucket([]byte(table))
		if err != nil {
			return fmt.Errorf("创建数据表 %s 失败: %w", table, err)
		}
	}
	return b.Put([]byte(key), value)
}

// deletePrefixInTx 删除指定前缀的 key，用于 hostID|probe 这类组合键。
func deletePrefixInTx(tx *bolt.Tx, table, prefix string) error {
	b := tx.Bucket([]byte(table))
	if b == nil {
		return nil
	}

	keys := make([][]byte, 0)
	_ = b.ForEach(func(k, _ []byte) error {
		if bytes.HasPrefix(k, []byte(prefix)) {
			keys = append(keys, append([]byte(nil), k...))
		}
		return nil
	})
	for _, k := range keys {
		if err := b.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

// clearBucketInTx 清空表内所有 key 但保留 bucket，避免清空后读接口报“表不存在”。
func clearBucketInTx(tx *bolt.Tx, table string) error {
	b := tx.Bucket([]byte(table))
	if b == nil {
		return nil
	}

	keys := make([][]byte, 0)
	_ = b.ForEach(func(k, _ []byte) error {
		keys = append(keys, append([]byte(nil), k...))
		return nil
	})
	for _, k := range keys {
		if err := b.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

func (ldb *LocalDB) Get(table, key string, data interface{}) error {
	return ldb.View(func(tx *bolt.Tx) error {

		b := tx.Bucket([]byte(table))
		if b == nil {
			return fmt.Errorf("%s 表不存在", table)
		}

		bt := b.Get([]byte(key))
		if len(bt) < 1 {
			return ISNULL
		}

		return json.Unmarshal(bt, data)
	})
}

// Set 序列化并写入一个 key，必要时自动建表。
func (ldb *LocalDB) Set(table, key string, data interface{}) error {
	value, err := utils.AnyToJsonB(data)
	if err != nil {
		return err
	}

	return ldb.Update(func(tx *bolt.Tx) error {

		b := tx.Bucket([]byte(table))
		if b == nil {
			var createErr error
			b, createErr = tx.CreateBucket([]byte(table))
			if createErr != nil {
				return fmt.Errorf("创建数据表 %s 失败: %w", table, createErr)
			}
		}

		return b.Put([]byte(key), value)
	})
}

// Delete 删除一个 key，表不存在时报错。
func (ldb *LocalDB) Delete(table, key string) error {
	return ldb.Update(func(tx *bolt.Tx) error {

		b := tx.Bucket([]byte(table))
		if b == nil {
			return fmt.Errorf("%s 表不存在", table)
		}

		return b.Delete([]byte(key))
	})
}

// ClearTable 删除整张表，下次 Set 会自动重建。
func (ldb *LocalDB) ClearTable(table string) error {
	return ldb.Update(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte(table)) == nil {
			return nil
		}
		return tx.DeleteBucket([]byte(table))
	})
}
