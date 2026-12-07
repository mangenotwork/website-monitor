package dao

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"
)

// maxAPITestRunsPerCollection 每个集合最多保留的运行记录数。
// 报告包含响应体，不限制会持续撑大 data.db；保留最近 20 次足够回溯。
const maxAPITestRunsPerCollection = 20

// APITestEr 接口测试集合、用例与运行报告的数据访问接口。
type APITestEr interface {
	CollectionList() ([]*entity.APITestCollection, error)
	CollectionGet(id string) (*entity.APITestCollection, error)
	CollectionSave(data *entity.APITestCollection) error
	CollectionDelete(id string) error

	CaseList(collectionID string) ([]*entity.APITestCase, error)
	CaseGet(collectionID, caseID string) (*entity.APITestCase, error)
	CaseSave(data *entity.APITestCase) error
	CaseDelete(collectionID, caseID string) error

	RunAdd(run *entity.APITestRun) error
	RunList(collectionID string, limit int) ([]*entity.APITestRunSummary, error)
	RunGet(collectionID, runID string) (*entity.APITestRun, error)
	RunDelete(collectionID, runID string) error
	RunClear(collectionID string) error
}

// NewAPITest 返回接口测试 DAO 实例。
func NewAPITest() APITestEr {
	return new(apitestDao)
}

type apitestDao struct{}

// collectionKey 集合直接以 ID 作为 key。
func collectionKey(id string) string { return id }

// caseKey 用例 key 为 collectionID|caseID，便于按集合前缀扫描。
func caseKey(collectionID, caseID string) string {
	return collectionID + "|" + caseID
}

// runKey 运行记录 key 为 collectionID|runID，便于按集合前缀扫描。
func runKey(collectionID, runID string) string {
	return collectionID + "|" + runID
}

// apitestKeyPrefix 返回集合维度的 key 前缀。
func apitestKeyPrefix(collectionID string) string { return collectionID + "|" }

// CollectionList 返回全部集合，按最近更新时间倒序。
func (d *apitestDao) CollectionList() ([]*entity.APITestCollection, error) {
	list := make([]*entity.APITestCollection, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(APITestCollectionTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			data := &entity.APITestCollection{}
			if err := json.Unmarshal(v, data); err != nil {
				return err
			}
			list = append(list, data)
			return nil
		})
	})
	if err != nil {
		return list, err
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].Updated != list[j].Updated {
			return list[i].Updated > list[j].Updated
		}
		return list[i].Created > list[j].Created
	})
	return list, nil
}

// CollectionGet 读取一个集合，不存在时返回 ISNULL。
func (d *apitestDao) CollectionGet(id string) (*entity.APITestCollection, error) {
	if id == "" {
		return nil, ISNULL
	}
	data := &entity.APITestCollection{}
	err := DB.Get(APITestCollectionTable, collectionKey(id), data)
	return data, err
}

// CollectionSave 写入集合。编辑已有集合时在同一事务里重新读取 CaseCount 与
// 最近执行摘要，避免并行 CaseSave/RunAdd 期间用旧快照覆盖统计字段。
func (d *apitestDao) CollectionSave(data *entity.APITestCollection) error {
	return DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(APITestCollectionTable))
		if b != nil {
			if v := b.Get([]byte(collectionKey(data.ID))); len(v) > 0 {
				old := &entity.APITestCollection{}
				if err := json.Unmarshal(v, old); err != nil {
					return err
				}
				data.CaseCount = old.CaseCount
				data.Created = old.Created
				data.LastRunID = old.LastRunID
				data.LastRunAt = old.LastRunAt
				data.LastRunStatus = old.LastRunStatus
				data.LastRunTrigger = old.LastRunTrigger
				data.LastRunTotal = old.LastRunTotal
				data.LastRunPassed = old.LastRunPassed
				data.LastRunFailed = old.LastRunFailed
			}
		}
		return setJSONInTx(tx, APITestCollectionTable, collectionKey(data.ID), data)
	})
}

// CollectionDelete 删除集合，并级联删除其用例与运行记录（单事务）。
func (d *apitestDao) CollectionDelete(id string) error {
	return DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(APITestCollectionTable))
		if b == nil || b.Get([]byte(collectionKey(id))) == nil {
			return fmt.Errorf("集合不存在")
		}

		if err := deletePrefixInTx(tx, APITestCaseTable, apitestKeyPrefix(id)); err != nil {
			return err
		}
		if err := deletePrefixInTx(tx, APITestRunTable, apitestKeyPrefix(id)); err != nil {
			return err
		}
		return b.Delete([]byte(collectionKey(id)))
	})
}

// CaseList 返回集合下的全部用例，按 Sort、Created 升序。
func (d *apitestDao) CaseList(collectionID string) ([]*entity.APITestCase, error) {
	list := make([]*entity.APITestCase, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(APITestCaseTable))
		if b == nil {
			return nil
		}
		c := b.Cursor()
		prefix := []byte(apitestKeyPrefix(collectionID))
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			data := &entity.APITestCase{}
			if err := json.Unmarshal(v, data); err != nil {
				return err
			}
			list = append(list, data)
		}
		return nil
	})
	if err != nil {
		return list, err
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].Sort != list[j].Sort {
			return list[i].Sort < list[j].Sort
		}
		return list[i].Created < list[j].Created
	})
	return list, nil
}

// CaseGet 读取集合下的一个用例，不存在时返回 ISNULL。
func (d *apitestDao) CaseGet(collectionID, caseID string) (*entity.APITestCase, error) {
	if collectionID == "" || caseID == "" {
		return nil, ISNULL
	}
	data := &entity.APITestCase{}
	err := DB.Get(APITestCaseTable, caseKey(collectionID, caseID), data)
	return data, err
}

// CaseSave 新增或更新用例，并在同一事务里维护集合的 CaseCount 与 Updated。
func (d *apitestDao) CaseSave(data *entity.APITestCase) error {
	if data.CollectionID == "" || data.ID == "" {
		return fmt.Errorf("集合或用例 id 为空")
	}

	return DB.Update(func(tx *bolt.Tx) error {
		col, err := collectionInTx(tx, data.CollectionID)
		if err != nil {
			return err
		}

		b := tx.Bucket([]byte(APITestCaseTable))
		if b == nil {
			b, err = tx.CreateBucket([]byte(APITestCaseTable))
			if err != nil {
				return fmt.Errorf("创建用例表失败: %w", err)
			}
		}

		key := caseKey(data.CollectionID, data.ID)
		isNew := b.Get([]byte(key)) == nil
		if err := setJSONInTx(tx, APITestCaseTable, key, data); err != nil {
			return err
		}

		if isNew {
			col.CaseCount++
		}
		col.Updated = time.Now().Unix()
		return setJSONInTx(tx, APITestCollectionTable, collectionKey(col.ID), col)
	})
}

// CaseDelete 删除用例并扣减集合用例数。
func (d *apitestDao) CaseDelete(collectionID, caseID string) error {
	return DB.Update(func(tx *bolt.Tx) error {
		col, err := collectionInTx(tx, collectionID)
		if err != nil {
			return err
		}

		b := tx.Bucket([]byte(APITestCaseTable))
		if b == nil || b.Get([]byte(caseKey(collectionID, caseID))) == nil {
			return fmt.Errorf("用例不存在")
		}

		if err := b.Delete([]byte(caseKey(collectionID, caseID))); err != nil {
			return err
		}
		if col.CaseCount > 0 {
			col.CaseCount--
		}
		col.Updated = time.Now().Unix()
		return setJSONInTx(tx, APITestCollectionTable, collectionKey(col.ID), col)
	})
}

// collectionInTx 在写事务里读取集合并校验存在。
func collectionInTx(tx *bolt.Tx, id string) (*entity.APITestCollection, error) {
	b := tx.Bucket([]byte(APITestCollectionTable))
	if b == nil {
		return nil, fmt.Errorf("集合不存在")
	}
	v := b.Get([]byte(collectionKey(id)))
	if len(v) < 1 {
		return nil, fmt.Errorf("集合不存在")
	}
	col := &entity.APITestCollection{}
	if err := json.Unmarshal(v, col); err != nil {
		return nil, err
	}
	return col, nil
}

// RunAdd 保存一次运行报告：同一事务里写报告、裁剪旧报告、更新集合的最近执行摘要。
func (d *apitestDao) RunAdd(run *entity.APITestRun) error {
	if run.CollectionID == "" || run.ID == "" {
		return fmt.Errorf("集合或运行记录 id 为空")
	}

	return DB.Update(func(tx *bolt.Tx) error {
		col, err := collectionInTx(tx, run.CollectionID)
		if err != nil {
			return err
		}

		if err := setJSONInTx(tx, APITestRunTable, runKey(run.CollectionID, run.ID), run); err != nil {
			return err
		}
		if err := pruneRunsInTx(tx, run.CollectionID, maxAPITestRunsPerCollection); err != nil {
			return err
		}

		// 并发执行时后开始的运行可能先完成；只有开始时间不早于当前摘要才覆盖，
		// 否则会出现“最近一次”倒退到更早的报告。
		if col.LastRunAt != 0 && run.StartAt < col.LastRunAt {
			return nil
		}

		col.LastRunID = run.ID
		col.LastRunAt = run.StartAt
		col.LastRunStatus = run.Status
		col.LastRunTrigger = run.Trigger
		col.LastRunTotal = run.Total
		col.LastRunPassed = run.Passed
		col.LastRunFailed = run.Failed + run.Errored
		return setJSONInTx(tx, APITestCollectionTable, collectionKey(col.ID), col)
	})
}

// runBrief 裁剪旧运行记录时只需要时间和 ID，避免反序列化整份大报告。
type runBrief struct {
	ID      string `json:"id"`
	StartAt int64  `json:"startAt"`
}

// pruneRunsInTx 保留每个集合最近 max 条运行记录，按 StartAt 从旧到新删除。
func pruneRunsInTx(tx *bolt.Tx, collectionID string, max int) error {
	b := tx.Bucket([]byte(APITestRunTable))
	if b == nil {
		return nil
	}

	prefix := []byte(apitestKeyPrefix(collectionID))
	keys := make([]string, 0)
	briefs := make(map[string]runBrief)
	c := b.Cursor()
	for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
		brief := runBrief{}
		if err := json.Unmarshal(v, &brief); err != nil {
			continue
		}
		keys = append(keys, string(k))
		briefs[string(k)] = brief
	}

	if len(keys) <= max {
		return nil
	}

	sort.Slice(keys, func(i, j int) bool {
		return briefs[keys[i]].StartAt < briefs[keys[j]].StartAt
	})

	for _, k := range keys[:len(keys)-max] {
		if err := b.Delete([]byte(k)); err != nil {
			return err
		}
	}
	return nil
}

// RunList 返回集合最近的运行记录摘要，按时间倒序。
func (d *apitestDao) RunList(collectionID string, limit int) ([]*entity.APITestRunSummary, error) {
	list := make([]*entity.APITestRunSummary, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(APITestRunTable))
		if b == nil {
			return nil
		}
		prefix := []byte(apitestKeyPrefix(collectionID))
		c := b.Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			data := &entity.APITestRunSummary{}
			if err := json.Unmarshal(v, data); err != nil {
				return err
			}
			list = append(list, data)
		}
		return nil
	})
	if err != nil {
		return list, err
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].StartAt > list[j].StartAt
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

// RunGet 读取一份完整运行报告。
func (d *apitestDao) RunGet(collectionID, runID string) (*entity.APITestRun, error) {
	if collectionID == "" || runID == "" {
		return nil, ISNULL
	}
	data := &entity.APITestRun{}
	err := DB.Get(APITestRunTable, runKey(collectionID, runID), data)
	return data, err
}

// RunDelete 删除一份运行报告；如果删的是最近一次，重算集合的最近执行摘要。
func (d *apitestDao) RunDelete(collectionID, runID string) error {
	return DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(APITestRunTable))
		if b == nil || b.Get([]byte(runKey(collectionID, runID))) == nil {
			return fmt.Errorf("运行记录不存在")
		}
		if err := b.Delete([]byte(runKey(collectionID, runID))); err != nil {
			return err
		}
		return refreshLastRunInTx(tx, collectionID)
	})
}

// RunClear 清空集合的运行记录并重置最近执行摘要。
func (d *apitestDao) RunClear(collectionID string) error {
	return DB.Update(func(tx *bolt.Tx) error {
		if _, err := collectionInTx(tx, collectionID); err != nil {
			return err
		}
		if err := deletePrefixInTx(tx, APITestRunTable, apitestKeyPrefix(collectionID)); err != nil {
			return err
		}
		return refreshLastRunInTx(tx, collectionID)
	})
}

// refreshLastRunInTx 重新计算集合的最近运行摘要。
// 没有剩余记录时清空摘要，避免集合列表显示一条已删除的运行。
func refreshLastRunInTx(tx *bolt.Tx, collectionID string) error {
	col, err := collectionInTx(tx, collectionID)
	if err != nil {
		return err
	}

	var latest *entity.APITestRunSummary
	b := tx.Bucket([]byte(APITestRunTable))
	if b != nil {
		prefix := []byte(apitestKeyPrefix(collectionID))
		c := b.Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			summary := &entity.APITestRunSummary{}
			if err := json.Unmarshal(v, summary); err != nil {
				continue
			}
			if latest == nil || summary.StartAt > latest.StartAt {
				latest = summary
			}
		}
	}

	if latest == nil {
		col.LastRunID, col.LastRunAt, col.LastRunStatus, col.LastRunTrigger = "", 0, "", ""
		col.LastRunTotal, col.LastRunPassed, col.LastRunFailed = 0, 0, 0
	} else {
		col.LastRunID = latest.ID
		col.LastRunAt = latest.StartAt
		col.LastRunStatus = latest.Status
		col.LastRunTrigger = latest.Trigger
		col.LastRunTotal = latest.Total
		col.LastRunPassed = latest.Passed
		col.LastRunFailed = latest.Failed + latest.Errored
	}
	return setJSONInTx(tx, APITestCollectionTable, collectionKey(collectionID), col)
}
