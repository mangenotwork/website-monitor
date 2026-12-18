package dao

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"
)

const maxNmapRuns = 50

// NmapEr Nmap 深度扫描报告 DAO。
type NmapEr interface {
	Save(run *entity.NmapRun) error
	List(limit int) ([]*entity.NmapRunSummary, error)
	Get(id string) (*entity.NmapRun, error)
	Delete(id string) error
	Clear() error
}

// NewNmap 返回 Nmap 报告 DAO。
func NewNmap() NmapEr { return new(nmapDao) }

type nmapDao struct{}

func (d *nmapDao) Save(run *entity.NmapRun) error {
	if run == nil || run.ID == "" {
		return fmt.Errorf("报告 id 为空")
	}
	return DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, NmapRunTable, run.ID, run); err != nil {
			return err
		}
		return pruneNmapRuns(tx, maxNmapRuns)
	})
}

type nmapRunBrief struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
}

func pruneNmapRuns(tx *bolt.Tx, max int) error {
	b := tx.Bucket([]byte(NmapRunTable))
	if b == nil {
		return nil
	}
	keys := make([]string, 0)
	briefs := make(map[string]nmapRunBrief)
	_ = b.ForEach(func(k, v []byte) error {
		brief := nmapRunBrief{}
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
		if briefs[keys[i]].Created != briefs[keys[j]].Created {
			return briefs[keys[i]].Created < briefs[keys[j]].Created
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

func (d *nmapDao) List(limit int) ([]*entity.NmapRunSummary, error) {
	list := make([]*entity.NmapRunSummary, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(NmapRunTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			run := &entity.NmapRun{}
			if err := json.Unmarshal(v, run); err != nil {
				return nil
			}
			list = append(list, nmapSummary(run))
			return nil
		})
	})
	if err != nil {
		return list, err
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Created != list[j].Created {
			return list[i].Created > list[j].Created
		}
		return list[i].ID > list[j].ID
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (d *nmapDao) Get(id string) (*entity.NmapRun, error) {
	if id == "" {
		return nil, ISNULL
	}
	run := &entity.NmapRun{}
	if err := DB.Get(NmapRunTable, id, run); err != nil {
		return nil, err
	}
	return run, nil
}

func (d *nmapDao) Delete(id string) error {
	if id == "" {
		return fmt.Errorf("报告 id 为空")
	}
	return DB.Delete(NmapRunTable, id)
}

func (d *nmapDao) Clear() error {
	return DB.Update(func(tx *bolt.Tx) error {
		return clearBucketInTx(tx, NmapRunTable)
	})
}

func nmapSummary(run *entity.NmapRun) *entity.NmapRunSummary {
	s := &entity.NmapRunSummary{
		ID: run.ID, Status: run.Status, Targets: run.Targets,
		Monitor: run.Monitor, Created: run.Created, Duration: run.DurationMs, Error: run.Error,
	}
	if run.Config != nil {
		s.Profile = run.Config.Profile
	}
	if run.Result != nil {
		s.Hosts = len(run.Result.Hosts)
		for _, h := range run.Result.Hosts {
			s.Ports += len(h.Ports)
			for _, p := range h.Ports {
				if p.State == "open" {
					s.Open++
				}
			}
		}
	}
	return s
}
