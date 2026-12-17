package dao

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"
)

const maxCCPreflightRuns = 50

// CCPreflightEr CC 预演报告的数据访问接口。
type CCPreflightEr interface {
	Save(run *entity.CCPreflightRun) error
	List(limit int) ([]*entity.CCPreflightSummary, error)
	Get(id string) (*entity.CCPreflightRun, error)
	Delete(id string) error
	Clear() error
}

// NewCCPreflight 返回 CC 预演报告 DAO。
func NewCCPreflight() CCPreflightEr { return new(ccPreflightDao) }

type ccPreflightDao struct{}

func (d *ccPreflightDao) Save(run *entity.CCPreflightRun) error {
	if run == nil || run.ID == "" {
		return fmt.Errorf("报告 id 为空")
	}
	return DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, CCPreflightRunTable, run.ID, run); err != nil {
			return err
		}
		return pruneCCPreflightRuns(tx, maxCCPreflightRuns)
	})
}

type ccRunBrief struct {
	ID      string `json:"id"`
	StartAt int64  `json:"startAt"`
}

func pruneCCPreflightRuns(tx *bolt.Tx, max int) error {
	b := tx.Bucket([]byte(CCPreflightRunTable))
	if b == nil {
		return nil
	}
	keys := make([]string, 0)
	briefs := make(map[string]ccRunBrief)
	_ = b.ForEach(func(k, v []byte) error {
		brief := ccRunBrief{}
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

func (d *ccPreflightDao) List(limit int) ([]*entity.CCPreflightSummary, error) {
	list := make([]*entity.CCPreflightSummary, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(CCPreflightRunTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			run := &entity.CCPreflightRun{}
			if err := json.Unmarshal(v, run); err != nil {
				return nil
			}
			list = append(list, ccSummary(run))
			return nil
		})
	})
	if err != nil {
		return list, err
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].StartAt != list[j].StartAt {
			return list[i].StartAt > list[j].StartAt
		}
		return list[i].ID > list[j].ID
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (d *ccPreflightDao) Get(id string) (*entity.CCPreflightRun, error) {
	if id == "" {
		return nil, ISNULL
	}
	run := &entity.CCPreflightRun{}
	if err := DB.Get(CCPreflightRunTable, id, run); err != nil {
		return nil, err
	}
	return run, nil
}

func (d *ccPreflightDao) Delete(id string) error {
	if id == "" {
		return fmt.Errorf("报告 id 为空")
	}
	return DB.Delete(CCPreflightRunTable, id)
}

func (d *ccPreflightDao) Clear() error {
	return DB.Update(func(tx *bolt.Tx) error {
		return clearBucketInTx(tx, CCPreflightRunTable)
	})
}

func ccSummary(run *entity.CCPreflightRun) *entity.CCPreflightSummary {
	s := &entity.CCPreflightSummary{ID: run.ID, Status: run.Status, StartAt: run.StartAt, DurationMs: run.DurationMs}
	if run.Config != nil {
		s.URL = run.Config.URL
		s.Method = run.Config.Method
		s.Concurrency = run.Config.Concurrency
		s.QPS = run.Config.QPS
	}
	if run.Metrics != nil {
		s.Total = run.Metrics.Total
		s.Success = run.Metrics.Success
		s.Blocked = run.Metrics.Blocked
		s.Errors = run.Metrics.Errors
		s.RPS = run.Metrics.RPS
		s.P95Ms = run.Metrics.Latency.P95Ms
		s.FirstBlockSecond = run.Metrics.FirstBlockSecond
		s.Verdict = run.Metrics.Verdict
	}
	return s
}
