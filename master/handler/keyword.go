package handler

import (
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// KeywordConfOut 全局关键词配置的读取结果：配置 + 内置词库目录（前端渲染分组勾选）。
type KeywordConfOut struct {
	Conf   *entity.KeywordConf   `json:"conf"`
	Groups []entity.KeywordGroup `json:"groups"`
}

// KeywordConfGet 返回全局关键词配置与内置词库目录。
func KeywordConfGet(c *ginHelper.GinCtx) {
	c.APIOutPut(&KeywordConfOut{
		Conf:   dao.KeywordConf(),
		Groups: entity.KeywordGroups(),
	}, "")
}

// KeywordConfSave 保存全局关键词配置。
func KeywordConfSave(c *ginHelper.GinCtx) {
	cfg := &entity.KeywordConf{}
	if err := c.GetPostArgs(cfg); err != nil {
		c.APIOutPutError(nil, "解析参数失败: "+err.Error())
		return
	}

	saved, err := dao.SaveKeywordConf(cfg)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(saved, "已保存")
}
