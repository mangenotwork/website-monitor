package dao

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
	"website-monitor/master/entity"
)

// CleanOldLogs 删除超过 days 天的监测日志文件，返回删除的文件数。
// 只扫描 logPath 下的普通文件，不递归遍历。
func CleanOldLogs(days int) (int, error) {
	if days <= 0 {
		return 0, nil
	}

	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}

	entries, err := os.ReadDir(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}

	cutoff := time.Now().AddDate(0, 0, -days)
	removed := 0

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".log") {
			continue
		}

		// 文件名格式：<hostID>_<YYYYMMDD>.log
		idx := strings.LastIndex(name, "_")
		if idx < 0 {
			continue
		}
		day := strings.TrimSuffix(name[idx+1:], ".log")
		fileDay, parseErr := time.ParseInLocation("20060102", day, time.Local)
		if parseErr != nil {
			continue // 不是按天命名的文件，跳过
		}
		if !fileDay.Before(cutoff) {
			continue
		}

		if err := os.Remove(filepath.Join(logPath, name)); err != nil {
			log.Error("删除过期日志失败: ", name, " err=", err)
			continue
		}
		removed++
	}

	return removed, nil
}

// PurgeOldAlerts 删除超过 days 天的报警记录并维护站点索引，返回删除条数。
func PurgeOldAlerts(days int) (int, error) {
	if days <= 0 {
		return 0, nil
	}

	cutoff := time.Now().AddDate(0, 0, -days)
	cutoffUnix := cutoff.Unix()
	removed := 0

	err := DB.Update(func(tx *bolt.Tx) error {
		alertBucket := tx.Bucket([]byte(AlertTable))
		if alertBucket == nil {
			return nil
		}

		removedByHost := make(map[string]map[string]struct{})
		expired := make([]string, 0)

		_ = alertBucket.ForEach(func(k, v []byte) error {
			item := &entity.AlertData{}
			if json.Unmarshal(v, item) != nil {
				return nil
			}
			// 有规范化时间戳时按秒比较；老数据回退到 Date 字符串
			if item.TimeUnix > 0 {
				if item.TimeUnix >= cutoffUnix {
					return nil
				}
			} else {
				cutoffStr := cutoff.Format("2006-01-02 15:04:05")
				if item.Date == "" || item.Date >= cutoffStr {
					return nil
				}
			}

			expired = append(expired, string(k))
			if item.HostId != "" {
				if removedByHost[item.HostId] == nil {
					removedByHost[item.HostId] = make(map[string]struct{})
				}
				removedByHost[item.HostId][string(k)] = struct{}{}
			}
			return nil
		})

		for _, id := range expired {
			if err := alertBucket.Delete([]byte(id)); err != nil {
				return err
			}
			removed++
		}

		hostBucket := tx.Bucket([]byte(AlertWebsiteTable))
		if hostBucket == nil {
			return nil
		}
		return pruneHostIndex(hostBucket, removedByHost)
	})

	return removed, err
}
