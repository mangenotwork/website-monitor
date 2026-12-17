package dao

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"
)

// SubdomainIgnoreEr 子域探索忽略名单。
type SubdomainIgnoreEr interface {
	List(root string) ([]*entity.SubdomainIgnore, error)
	Add(root, host, note string) error
	Delete(root, host string) error
	IsIgnored(root, host string) bool
}

// NewSubdomainIgnore 返回忽略名单 DAO。
func NewSubdomainIgnore() SubdomainIgnoreEr { return new(subdomainIgnoreDao) }

type subdomainIgnoreDao struct{}

func subdomainIgnoreKey(root, host string) string {
	return root + "|" + host
}

// List 返回指定根域的忽略项；root 为空返回全部。
func (d *subdomainIgnoreDao) List(root string) ([]*entity.SubdomainIgnore, error) {
	out := make([]*entity.SubdomainIgnore, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(SubdomainIgnoreTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			item := &entity.SubdomainIgnore{}
			if err := json.Unmarshal(v, item); err != nil {
				return nil
			}
			if root != "" && item.Root != root {
				return nil
			}
			out = append(out, item)
			return nil
		})
	})
	if err != nil {
		return out, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].Host < out[j].Host
	})
	return out, nil
}

// Add 写入忽略项；重复添加保留原创建时间。
func (d *subdomainIgnoreDao) Add(root, host, note string) error {
	root = strings.TrimSpace(root)
	host = strings.TrimSpace(host)
	if root == "" || host == "" {
		return fmt.Errorf("根域或 host 为空")
	}
	key := subdomainIgnoreKey(root, host)
	item := &entity.SubdomainIgnore{Root: root, Host: host, Note: strings.TrimSpace(note), CreatedAt: time.Now().Unix()}
	old := &entity.SubdomainIgnore{}
	if err := DB.Get(SubdomainIgnoreTable, key, old); err == nil && old.CreatedAt > 0 {
		item.CreatedAt = old.CreatedAt
	}
	return DB.Set(SubdomainIgnoreTable, key, item)
}

// Delete 删除忽略项。
func (d *subdomainIgnoreDao) Delete(root, host string) error {
	root = strings.TrimSpace(root)
	host = strings.TrimSpace(host)
	if root == "" || host == "" {
		return fmt.Errorf("根域或 host 为空")
	}
	return DB.Delete(SubdomainIgnoreTable, subdomainIgnoreKey(root, host))
}

// IsIgnored 判断是否在忽略名单；读失败按未忽略处理。
func (d *subdomainIgnoreDao) IsIgnored(root, host string) bool {
	item := &entity.SubdomainIgnore{}
	return DB.Get(SubdomainIgnoreTable, subdomainIgnoreKey(root, host), item) == nil
}
