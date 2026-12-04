package dao

import (
	"encoding/json"
	"errors"
	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	"sort"
	"time"
	"website-monitor/master/entity"
)

// RequestToolEr 请求器历史与标签页的数据访问接口。
type RequestToolEr interface {
	Add(data *entity.RequestTool) error
	GetAtID(id string) (*entity.RequestTool, error)
	History() ([]*entity.RequestTool, error)
	HistoryDelete(id string) error
	SetGlobalHeader(list []*entity.RequesterGlobalHeader) error
	GetGlobalHeader() ([]*entity.RequesterGlobalHeader, error)
	DelGlobalHeader(key string) error
	SetRequestNowList(data *entity.RequestNowList) error
	GetRequestNowList() ([]*entity.RequestNowList, error)
	DelRequestNowList(id string) error
}

// NewRequestTool 返回请求器 DAO 实例。
func NewRequestTool() RequestToolEr {
	return new(requestToolDao)
}

type requestToolDao struct{}

// Add 保存一次请求结果。
func (r *requestToolDao) Add(data *entity.RequestTool) error {
	err := DB.Set(RequestTable, data.ID, data)
	if err != nil {
		return err
	}

	return r.SetRequestNowList(&entity.RequestNowList{
		Id:     data.ID,
		Method: data.Method,
		Url:    data.Url,
		Name:   data.Name,
		Time:   time.Now().Unix(),
	})
}

// GetAtID 按 ID 读取请求结果。
func (r *requestToolDao) GetAtID(id string) (*entity.RequestTool, error) {
	data := &entity.RequestTool{}

	err := DB.Get(RequestTable, id, &data)
	if errors.Is(err, ISNULL) {
		err = nil
		data.Method = "GET"
	}

	return data, err
}

// History 返回请求历史（按时间倒序）。
func (r *requestToolDao) History() ([]*entity.RequestTool, error) {
	list := make([]*entity.RequestTool, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(RequestTable))
		if b == nil {
			return ISNULL
		}

		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			data := &entity.RequestTool{}

			err := json.Unmarshal(v, &data)
			if err != nil {
				return err
			}

			list = append(list, data)
		}

		return nil
	})

	return list, err
}

// HistoryDelete 删除一条请求历史。
func (r *requestToolDao) HistoryDelete(id string) error {
	return DB.Delete(RequestTable, id)
}

// SetRequestNowList 保存当前打开的标签页。
func (r *requestToolDao) SetRequestNowList(data *entity.RequestNowList) error {
	return DB.Set(RequestNowListTable, data.Id, data)
}

func (r *requestToolDao) initRequestNowList() (*entity.RequestNowList, error) {
	data := &entity.RequestNowList{
		Id:     utils.IDStr(),
		Name:   "新建请求",
		Method: "GET",
	}

	err := DB.Set(RequestNowListTable, data.Id, data)
	return data, err
}

// GetRequestNowList 读取当前打开的标签页。
func (r *requestToolDao) GetRequestNowList() ([]*entity.RequestNowList, error) {
	list := make([]*entity.RequestNowList, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(RequestNowListTable))
		if b == nil {
			return ISNULL
		}

		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			data := &entity.RequestNowList{}

			err := json.Unmarshal(v, &data)
			if err != nil {
				return err
			}

			list = append(list, data)
		}

		return nil
	})

	if len(list) < 1 {
		data, _ := r.initRequestNowList()
		list = append(list, data)
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].Time > list[j].Time {
			return true
		}
		return false
	})

	list[0].IsNow = true

	return list, err
}

func (r *requestToolDao) DelRequestNowList(id string) error {
	log.Info("id = ", id)
	return DB.Delete(RequestNowListTable, id)
}

func (r *requestToolDao) SetGlobalHeader(list []*entity.RequesterGlobalHeader) error {
	var err error

	for _, v := range list {
		err = DB.Set(RequestGlobalHeaderTable, v.Key, v)
	}

	return err
}

func (r *requestToolDao) GetGlobalHeader() ([]*entity.RequesterGlobalHeader, error) {
	list := make([]*entity.RequesterGlobalHeader, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		// Assume bucket exists and has keys
		b := tx.Bucket([]byte(RequestGlobalHeaderTable))
		if b == nil {
			return ISNULL
		}

		c := b.Cursor()

		for k, v := c.First(); k != nil; k, v = c.Next() {

			data := &entity.RequesterGlobalHeader{}
			//log.Info("k = ", string(k))
			err := json.Unmarshal(v, &data)
			if err != nil {
				return err
			}

			list = append(list, data)
		}

		return nil
	})
	return list, err
}

func (r *requestToolDao) DelGlobalHeader(key string) error {
	return DB.Delete(RequestGlobalHeaderTable, key)
}
