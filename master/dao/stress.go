package dao

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"
)

// maxStressTestRuns 全局保留的压力测试报告数。
// 报告不含响应体，体积主要来自时间轴与分布表；保留 50 份足够回溯。
const maxStressTestRuns = 50

// StressTestEr 压力测试报告的数据访问接口。
type StressTestEr interface {
	RunAdd(run *entity.StressTestRun) error
	RunList(limit int) ([]*entity.StressTestRunSummary, error)
	RunGet(id string) (*entity.StressTestRun, error)
	RunDelete(id string) error
	RunClear() error
}

// NewStressTest 返回压力测试 DAO 实例。
func NewStressTest() StressTestEr {
	return new(stressTestDao)
}

type stressTestDao struct{}

// RunAdd 保存一份报告，并裁剪掉最旧的记录。
func (d *stressTestDao) RunAdd(run *entity.StressTestRun) error {
	if run == nil || run.ID == "" {
		return fmt.Errorf("报告 id 为空")
	}
	return DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, StressTestRunTable, run.ID, run); err != nil {
			return err
		}
		return pruneStressRunsInTx(tx, maxStressTestRuns)
	})
}

// stressRunBrief 裁剪时只需要开始时间与 ID，避免反序列化整份报告。
type stressRunBrief struct {
	ID      string `json:"id"`
	StartAt int64  `json:"startAt"`
}

// pruneStressRunsInTx 保留最近 max 份报告。
func pruneStressRunsInTx(tx *bolt.Tx, max int) error {
	b := tx.Bucket([]byte(StressTestRunTable))
	if b == nil {
		return nil
	}

	keys := make([]string, 0)
	briefs := make(map[string]stressRunBrief)
	_ = b.ForEach(func(k, v []byte) error {
		brief := stressRunBrief{}
		if err := json.Unmarshal(v, &brief); err != nil {
			return nil
		}
		keys = append(keys, string(k))
		briefs[string(k)] = brief
		return nil
	})

	if len(keys) <= max {
		return nil
	}

	sort.Slice(keys, func(i, j int) bool {
		if briefs[keys[i]].StartAt != briefs[keys[j]].StartAt {
			return briefs[keys[i]].StartAt < briefs[keys[j]].StartAt
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys[:len(keys)-max] {
		if err := b.Delete([]byte(k)); err != nil {
			return err
		}
	}
	return nil
}

// RunList 返回最近的压力测试摘要，按开始时间倒序。
func (d *stressTestDao) RunList(limit int) ([]*entity.StressTestRunSummary, error) {
	list := make([]*entity.StressTestRunSummary, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(StressTestRunTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			run := &entity.StressTestRun{}
			if err := json.Unmarshal(v, run); err != nil {
				return err
			}
			list = append(list, summaryFromStressRun(run))
			return nil
		})
	})
	if err != nil {
		return list, err
	}

	sort.Slice(list, func(i, j int) bool { return list[i].StartAt > list[j].StartAt })
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

// summaryFromStressRun 从完整报告里提取列表需要的字段。
// 报告是嵌套结构（config/metrics），不能直接把报告 JSON 反序列化成扁平摘要。
func summaryFromStressRun(run *entity.StressTestRun) *entity.StressTestRunSummary {
	if run == nil {
		return &entity.StressTestRunSummary{}
	}
	s := &entity.StressTestRunSummary{
		ID:         run.ID,
		Status:     run.Status,
		StartAt:    run.StartAt,
		DurationMs: run.DurationMs,
	}
	if run.Config != nil {
		s.URL = run.Config.URL
		s.Method = run.Config.Method
		s.Concurrency = run.Config.Concurrency
	}
	if run.Metrics != nil {
		s.Total = run.Metrics.Total
		s.Success = run.Metrics.Success
		s.Failed = run.Metrics.Failed
		s.Errors = run.Metrics.Errors
		s.RPS = run.Metrics.RPS
		s.P95Ms = run.Metrics.Latency.P95Ms
	}
	return s
}

// RunGet 读取一份完整报告。
func (d *stressTestDao) RunGet(id string) (*entity.StressTestRun, error) {
	if id == "" {
		return nil, ISNULL
	}
	data := &entity.StressTestRun{}
	err := DB.Get(StressTestRunTable, id, data)
	return data, err
}

// RunDelete 删除一份报告。
func (d *stressTestDao) RunDelete(id string) error {
	if id == "" {
		return fmt.Errorf("报告 id 为空")
	}
	return DB.Delete(StressTestRunTable, id)
}

// RunClear 清空全部压力测试报告。
func (d *stressTestDao) RunClear() error {
	return DB.Update(func(tx *bolt.Tx) error {
		return clearBucketInTx(tx, StressTestRunTable)
	})
}
