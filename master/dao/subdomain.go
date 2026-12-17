package dao

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"
)

// maxSubdomainTasks 全局保留的子域名探索任务数。
const maxSubdomainTasks = 50

// SubdomainEr 子域名探索任务的数据访问接口。
type SubdomainEr interface {
	Save(task *entity.SubdomainTask) error
	Get(id string) (*entity.SubdomainTask, error)
	History(root string, limit int) ([]*entity.SubdomainHistoryItem, error)
	Delete(id string) error
	Clear() error
}

// NewSubdomain 返回子域名任务 DAO。
func NewSubdomain() SubdomainEr { return new(subdomainDao) }

type subdomainDao struct{}

func subdomainHistoryOf(task *entity.SubdomainTask) *entity.SubdomainHistoryItem {
	if task == nil {
		return &entity.SubdomainHistoryItem{}
	}
	return &entity.SubdomainHistoryItem{
		ID:         task.ID,
		Root:       task.Root,
		Mode:       task.Mode,
		Sources:    task.Sources,
		Status:     task.Status,
		Error:      task.Error,
		CreatedAt:  task.CreatedAt,
		FinishedAt: task.FinishedAt,
		DurationMs: task.DurationMs,
		Counts:     task.Counts,
	}
}

// Save 保存完整任务与摘要，并裁剪旧任务。
func (d *subdomainDao) Save(task *entity.SubdomainTask) error {
	if task == nil || task.ID == "" {
		return fmt.Errorf("任务 id 为空")
	}

	return DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, SubdomainTaskTable, task.ID, task); err != nil {
			return err
		}
		if err := setJSONInTx(tx, SubdomainHistoryTable, task.ID, subdomainHistoryOf(task)); err != nil {
			return err
		}
		return pruneSubdomainTasksInTx(tx, maxSubdomainTasks)
	})
}

// Get 读取完整任务（含结果）。
func (d *subdomainDao) Get(id string) (*entity.SubdomainTask, error) {
	if id == "" {
		return nil, ISNULL
	}
	task := &entity.SubdomainTask{}
	if err := DB.Get(SubdomainTaskTable, id, task); err != nil {
		return nil, err
	}
	return task, nil
}

// History 返回历史摘要；root 为空时返回全部。
func (d *subdomainDao) History(root string, limit int) ([]*entity.SubdomainHistoryItem, error) {
	list := make([]*entity.SubdomainHistoryItem, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(SubdomainHistoryTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			item := &entity.SubdomainHistoryItem{}
			if err := json.Unmarshal(v, item); err != nil {
				return nil
			}
			if root != "" && item.Root != root {
				return nil
			}
			list = append(list, item)
			return nil
		})
	})
	if err != nil {
		return list, err
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt != list[j].CreatedAt {
			return list[i].CreatedAt > list[j].CreatedAt
		}
		return list[i].ID > list[j].ID
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

// Delete 删除任务与摘要。
func (d *subdomainDao) Delete(id string) error {
	if id == "" {
		return fmt.Errorf("任务 id 为空")
	}
	return DB.Update(func(tx *bolt.Tx) error {
		for _, table := range []string{SubdomainTaskTable, SubdomainHistoryTable} {
			b := tx.Bucket([]byte(table))
			if b != nil {
				if err := b.Delete([]byte(id)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Clear 清空全部任务与摘要。
func (d *subdomainDao) Clear() error {
	return DB.Update(func(tx *bolt.Tx) error {
		if err := clearBucketInTx(tx, SubdomainTaskTable); err != nil {
			return err
		}
		return clearBucketInTx(tx, SubdomainHistoryTable)
	})
}

// pruneSubdomainTasksInTx 只保留最近 max 个任务。
func pruneSubdomainTasksInTx(tx *bolt.Tx, max int) error {
	b := tx.Bucket([]byte(SubdomainHistoryTable))
	if b == nil {
		return nil
	}

	items := make([]*entity.SubdomainHistoryItem, 0)
	_ = b.ForEach(func(_, v []byte) error {
		item := &entity.SubdomainHistoryItem{}
		if err := json.Unmarshal(v, item); err != nil {
			return nil
		}
		items = append(items, item)
		return nil
	})
	if len(items) <= max {
		return nil
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt != items[j].CreatedAt {
			return items[i].CreatedAt < items[j].CreatedAt
		}
		return items[i].ID < items[j].ID
	})

	for _, item := range items[:len(items)-max] {
		for _, table := range []string{SubdomainTaskTable, SubdomainHistoryTable} {
			if bucket := tx.Bucket([]byte(table)); bucket != nil {
				if err := bucket.Delete([]byte(item.ID)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
