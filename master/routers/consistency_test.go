package routers

import (
	"html/template"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestRoutesRegister 覆盖所有路由注册：新增接口若与已有静态/参数路由冲突会直接 panic。
func TestRoutesRegister(t *testing.T) {
	old := Router
	gin.SetMode(gin.TestMode)
	Router = gin.New()
	Router.Delims("{[", "]}")
	t.Cleanup(func() { Router = old })

	Login()
	Page()
	API()
	Data()
	Test()
}

// TestViewsParse 从 master 目录加载全部模板，防止 UI 改动引入模板语法错误。
func TestViewsParse(t *testing.T) {
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir("routers") })

	old := Router
	gin.SetMode(gin.TestMode)
	Router = gin.New()
	Router.Delims("{[", "]}")
	Router.SetFuncMap(template.FuncMap{"SVG": SvgHtml})
	t.Cleanup(func() { Router = old })

	Router.LoadHTMLGlob("views/**/*")
}
