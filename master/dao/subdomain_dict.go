package dao

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"sync/atomic"
	"time"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"
)

// SubdomainDictEr 子域名自定义字典的数据访问接口。
type SubdomainDictEr interface {
	Save(dict *entity.SubdomainDict) (*entity.SubdomainDict, error)
	List() ([]*entity.SubdomainDictSummary, error)
	Get(id string) (*entity.SubdomainDict, error)
	Delete(id string) error
}

// NewSubdomainDict 返回自定义字典 DAO。
func NewSubdomainDict() SubdomainDictEr { return new(subdomainDictDao) }

type subdomainDictDao struct{}

var subdomainDictSeq int64

func newSubdomainDictID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return "dict-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("dict-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&subdomainDictSeq, 1))
}

// Save 新增或更新字典；ID 为空时生成。
func (d *subdomainDictDao) Save(dict *entity.SubdomainDict) (*entity.SubdomainDict, error) {
	if dict == nil {
		return nil, fmt.Errorf("字典为空")
	}
	if dict.Name == "" {
		return nil, fmt.Errorf("字典名称不能为空")
	}
	if len(dict.Labels) == 0 {
		return nil, fmt.Errorf("字典内容不能为空")
	}

	now := time.Now().Unix()
	out := *dict
	out.Labels = append([]string(nil), dict.Labels...)
	out.Count = len(out.Labels)
	out.UpdatedAt = now
	if out.ID == "" {
		out.ID = newSubdomainDictID()
		out.CreatedAt = now
	} else {
		old := &entity.SubdomainDict{}
		if err := DB.Get(SubdomainDictTable, out.ID, old); err == nil && old.CreatedAt > 0 {
			out.CreatedAt = old.CreatedAt
		} else {
			out.CreatedAt = now
		}
	}

	if err := DB.Set(SubdomainDictTable, out.ID, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Get 读取完整字典。
func (d *subdomainDictDao) Get(id string) (*entity.SubdomainDict, error) {
	if id == "" {
		return nil, ISNULL
	}
	dict := &entity.SubdomainDict{}
	if err := DB.Get(SubdomainDictTable, id, dict); err != nil {
		return nil, err
	}
	return dict, nil
}

// List 返回字典摘要，按更新时间倒序。
func (d *subdomainDictDao) List() ([]*entity.SubdomainDictSummary, error) {
	list := make([]*entity.SubdomainDictSummary, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(SubdomainDictTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			dict := &entity.SubdomainDict{}
			if err := json.Unmarshal(v, dict); err != nil {
				return nil
			}
			list = append(list, &entity.SubdomainDictSummary{
				ID:        dict.ID,
				Name:      dict.Name,
				Count:     dict.Count,
				CreatedAt: dict.CreatedAt,
				UpdatedAt: dict.UpdatedAt,
			})
			return nil
		})
	})
	if err != nil {
		return list, err
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].UpdatedAt != list[j].UpdatedAt {
			return list[i].UpdatedAt > list[j].UpdatedAt
		}
		return list[i].ID > list[j].ID
	})
	return list, nil
}

// Delete 删除字典。
func (d *subdomainDictDao) Delete(id string) error {
	if id == "" {
		return fmt.Errorf("字典 id 为空")
	}
	return DB.Delete(SubdomainDictTable, id)
}
