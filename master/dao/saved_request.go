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

// SavedRequestEr 保存的请求的增删改查接口。
type SavedRequestEr interface {
	List(keyword, folder string, limit int) ([]*entity.SavedRequest, error)
	Get(id string) (*entity.SavedRequest, error)
	Save(data *entity.SavedRequest) error
	Delete(id string) error
	Folders() ([]string, error)
}

// NewSavedRequest 返回保存请求 DAO。
func NewSavedRequest() SavedRequestEr {
	return new(savedRequestDao)
}

type savedRequestDao struct{}

// Save 新增或更新保存的请求；更新时保留 Created。
func (d *savedRequestDao) Save(data *entity.SavedRequest) error {
	if data == nil || data.ID == "" {
		return fmt.Errorf("保存请求 id 为空")
	}
	now := time.Now().UnixMilli()
	if data.Created == 0 {
		data.Created = now
	}
	data.Updated = now

	return DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(RequestSavedTable))
		if b != nil {
			if v := b.Get([]byte(data.ID)); len(v) > 0 {
				old := &entity.SavedRequest{}
				if err := json.Unmarshal(v, old); err != nil {
					return err
				}
				data.Created = old.Created
			}
		}
		return setJSONInTx(tx, RequestSavedTable, data.ID, data)
	})
}

// Get 读取一条保存的请求。
func (d *savedRequestDao) Get(id string) (*entity.SavedRequest, error) {
	if id == "" {
		return nil, ISNULL
	}
	data := &entity.SavedRequest{}
	err := DB.Get(RequestSavedTable, id, data)
	return data, err
}

// List 返回保存的请求，按最近更新时间倒序；keyword 匹配名称/URL/备注/目录。
func (d *savedRequestDao) List(keyword, folder string, limit int) ([]*entity.SavedRequest, error) {
	list := make([]*entity.SavedRequest, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(RequestSavedTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			data := &entity.SavedRequest{}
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

	kw := strings.ToLower(strings.TrimSpace(keyword))
	folder = strings.TrimSpace(folder)
	out := make([]*entity.SavedRequest, 0, len(list))
	for _, item := range list {
		if folder != "" && item.Folder != folder {
			continue
		}
		if kw != "" {
			hay := strings.ToLower(item.Name + " " + item.URL + " " + item.Note + " " + item.Folder)
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		out = append(out, item)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Updated != out[j].Updated {
			return out[i].Updated > out[j].Updated
		}
		return out[i].Created > out[j].Created
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Delete 删除一条保存的请求。
func (d *savedRequestDao) Delete(id string) error {
	if id == "" {
		return fmt.Errorf("保存请求 id 为空")
	}
	return DB.Delete(RequestSavedTable, id)
}

// Folders 返回所有非空目录名。
func (d *savedRequestDao) Folders() ([]string, error) {
	list, err := d.List("", "", 0)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]string, 0)
	for _, item := range list {
		f := strings.TrimSpace(item.Folder)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	sort.Strings(out)
	return out, nil
}
