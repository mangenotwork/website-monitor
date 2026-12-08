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

// RequestToolEr 请求器历史、标签草稿与标签页的数据访问接口。
type RequestToolEr interface {
	Add(data *entity.RequestTool) error
	GetAtID(id string) (*entity.RequestTool, error)
	History(limit int) ([]*entity.RequestTool, error)
	HistoryDelete(id string) error
	HistoryClear() error

	SaveDraft(data *entity.RequestTool) error
	GetDraft(tabID string) (*entity.RequestTool, error)
	DeleteDraft(tabID string) error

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

// Add 保存一次请求记录，并在同一事务里更新来源标签页的标题/方法/URL。
func (r *requestToolDao) Add(data *entity.RequestTool) error {
	if data.ID == "" {
		return errors.New("请求记录 id 为空")
	}
	now := time.Now().UnixMilli()
	if data.Created == 0 {
		data.Created = now
	}
	data.Updated = now

	return DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, RequestTable, data.ID, data); err != nil {
			return err
		}

		tabID := data.TabID
		if tabID == "" {
			tabID = data.ID
		}
		b := tx.Bucket([]byte(RequestNowListTable))
		if b == nil {
			return nil
		}
		v := b.Get([]byte(tabID))
		if len(v) < 1 {
			return nil
		}
		tab := &entity.RequestNowList{}
		if err := json.Unmarshal(v, tab); err != nil {
			return err
		}
		tab.Name = data.Name
		tab.Method = data.Method
		tab.Url = data.Url
		tab.Monitor = data.Monitor
		tab.SavedID = data.SavedID
		tab.Time = time.Now().Unix()
		return setJSONInTx(tx, RequestNowListTable, tabID, tab)
	})
}

// GetAtID 按 ID 读取一条请求记录；不存在时返回 ISNULL。
func (r *requestToolDao) GetAtID(id string) (*entity.RequestTool, error) {
	if id == "" {
		return nil, ISNULL
	}
	data := &entity.RequestTool{}
	err := DB.Get(RequestTable, id, data)
	if errors.Is(err, ISNULL) {
		return nil, ISNULL
	}
	return data, err
}

// History 返回请求记录（按创建时间倒序），limit<=0 返回全部。
func (r *requestToolDao) History(limit int) ([]*entity.RequestTool, error) {
	list := make([]*entity.RequestTool, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(RequestTable))
		if b == nil {
			return nil
		}
		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			data := &entity.RequestTool{}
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

// HistoryDelete 删除一条请求记录。
func (r *requestToolDao) HistoryDelete(id string) error {
	return DB.Delete(RequestTable, id)
}

// HistoryClear 清空全部请求记录，但保留标签草稿与标签页。
func (r *requestToolDao) HistoryClear() error {
	return DB.Update(func(tx *bolt.Tx) error {
		return clearBucketInTx(tx, RequestTable)
	})
}

// SaveDraft 保存标签页草稿（只含请求配置）。
func (r *requestToolDao) SaveDraft(data *entity.RequestTool) error {
	if data == nil || data.TabID == "" {
		return errors.New("标签 id 为空")
	}
	data.ID = data.TabID
	data.Updated = time.Now().UnixMilli()
	return DB.Set(RequestDraftTable, data.TabID, data)
}

// GetDraft 读取标签页草稿；旧数据没有草稿时回退到历史记录，并清空响应字段。
func (r *requestToolDao) GetDraft(tabID string) (*entity.RequestTool, error) {
	if tabID == "" {
		return nil, ISNULL
	}
	data := &entity.RequestTool{}
	err := DB.Get(RequestDraftTable, tabID, data)
	if err == nil {
		return data, nil
	}
	if !errors.Is(err, ISNULL) {
		return data, err
	}

	// 兼容升级前只把请求写在 RequestTable 的标签页
	legacy, legacyErr := r.GetAtID(tabID)
	if legacyErr != nil {
		return legacy, legacyErr
	}
	legacy.TabID = tabID
	legacy.ResponseCode = 0
	legacy.ResponseTime = ""
	legacy.ResponseHeader = nil
	legacy.ResponseCookie = nil
	legacy.ResponseBody = ""
	legacy.ResponseBodyCut = false
	legacy.ResponseSize = 0
	legacy.RequestHeader = nil
	legacy.Error = ""
	return legacy, nil
}

// DeleteDraft 删除标签页草稿。
func (r *requestToolDao) DeleteDraft(tabID string) error {
	if tabID == "" {
		return nil
	}
	return DB.Delete(RequestDraftTable, tabID)
}

// SetRequestNowList 保存当前打开的标签页。
func (r *requestToolDao) SetRequestNowList(data *entity.RequestNowList) error {
	return DB.Set(RequestNowListTable, data.Id, data)
}

func (r *requestToolDao) initRequestNowList() (*entity.RequestNowList, error) {
	id := utils.IDStr()
	data := &entity.RequestNowList{
		Id:     id,
		Name:   "新建请求",
		Method: "GET",
	}
	if err := DB.Set(RequestNowListTable, id, data); err != nil {
		return data, err
	}
	// 初始标签也要有草稿，否则切换标签时默认值会丢失
	return data, r.SaveDraft(&entity.RequestTool{
		ID: id, TabID: id, Name: data.Name, Method: "GET", BodyType: "none",
		Created: time.Now().UnixMilli(),
	})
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
