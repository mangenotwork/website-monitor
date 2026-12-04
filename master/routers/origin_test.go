package routers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func originTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/x", OriginGuard(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	r.GET("/x", OriginGuard(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	return r
}

func TestOriginGuardAllowsSameOrigin(t *testing.T) {
	r := originTestRouter()

	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Host = "monitor.example.com"
	req.Header.Set("Origin", "http://monitor.example.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("同源 POST 应放行: %d", w.Code)
	}
}

func TestOriginGuardRejectsCrossOrigin(t *testing.T) {
	r := originTestRouter()

	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Host = "monitor.example.com"
	req.Header.Set("Origin", "http://evil.example.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("跨站 POST 应拒绝: %d", w.Code)
	}

	// Referer 作为兜底同样校验
	req = httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Host = "monitor.example.com"
	req.Header.Set("Referer", "http://evil.example.com/page")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("跨站 Referer 应拒绝: %d", w.Code)
	}
}

// 无 Origin/Referer 的非浏览器请求放行（由登录态把守）
func TestOriginGuardAllowsNoOrigin(t *testing.T) {
	r := originTestRouter()

	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Host = "monitor.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("无 Origin 的请求应放行: %d", w.Code)
	}
}

// GET 不做来源校验
func TestOriginGuardSkipsGET(t *testing.T) {
	r := originTestRouter()

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Host = "monitor.example.com"
	req.Header.Set("Origin", "http://evil.example.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET 不应被 OriginGuard 拦截: %d", w.Code)
	}
}
