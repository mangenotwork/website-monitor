package routers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"website-monitor/master/auth"
	"website-monitor/master/constname"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/conf"
)

const (
	testJWTSecret = "test-secret-9f2c4a7b1d8e5630"
	testDataToken = "test-data-token"
)

func setupAuthTest(t *testing.T) *gin.Engine {
	t.Helper()

	if _, err := os.Stat("../conf/app.yaml"); err != nil {
		t.Skip("缺少 ../conf/app.yaml，跳过路由测试")
	}
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir("routers") })
	conf.InitConf("./conf/")

	// 固定密钥，保证同一个测试进程内签发/校验一致
	auth.Init(auth.Config{
		JWTSecret:        testJWTSecret,
		JWTExpireSeconds: 3600,
		DataToken:        testDataToken,
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()

	hit := func(flag *bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			*flag = true
			c.JSON(http.StatusOK, gin.H{"code": 0})
		}
	}
	var apiHit, pageHit, dataHit bool
	r.GET("/api/x", AuthAPI(), hit(&apiHit))
	r.GET("/page", AuthPG(), hit(&pageHit))
	r.GET("/data/x", DataAuth(), hit(&dataHit))
	r.GET("/_hit", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"api": apiHit, "page": pageHit, "data": dataHit})
	})
	return r
}

func validToken(t *testing.T) string {
	t.Helper()
	token, err := auth.Issue("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func expiredToken(t *testing.T) string {
	t.Helper()
	token, err := auth.IssueWithTTL("admin", "admin", -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// 无 cookie 访问 API 必须 403，且不能进入业务处理
func TestAuthAPIRejectsAnonymous(t *testing.T) {
	r := setupAuthTest(t)

	req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("匿名访问 status=%d want 403", w.Code)
	}
}

// 非法 / 过期 token 同样拒绝，避免伪造 cookie 绕过
func TestAuthAPIRejectsBadToken(t *testing.T) {
	r := setupAuthTest(t)

	cases := []string{"", "abc", "a.b.c", expiredToken(t)}
	for _, token := range cases {
		req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
		req.AddCookie(&http.Cookie{Name: constname.UserToken, Value: token})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("非法 token %.10q status=%d want 403", token, w.Code)
		}
	}
}

// 有效 token 放行
func TestAuthAPIAcceptsValidToken(t *testing.T) {
	r := setupAuthTest(t)

	req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	req.AddCookie(&http.Cookie{Name: constname.UserToken, Value: validToken(t)})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("有效 token status=%d want 200, body=%s", w.Code, w.Body.String())
	}
	if !contains(w.Body.String(), `"code":0`) {
		t.Fatalf("未进入业务 handler: %s", w.Body.String())
	}
}

// 页面鉴权失败应 302 跳登录页，而不是返回 JSON
func TestAuthPGRedirectsAnonymous(t *testing.T) {
	r := setupAuthTest(t)

	req := httptest.NewRequest(http.MethodGet, "/page", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("匿名访问页面 status=%d want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/" {
		t.Fatalf("跳转地址=%q want /", loc)
	}

	// 过期 token 同样跳登录
	req = httptest.NewRequest(http.MethodGet, "/page", nil)
	req.AddCookie(&http.Cookie{Name: constname.UserToken, Value: expiredToken(t)})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("过期 token 访问页面 status=%d want 302", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/page", nil)
	req.AddCookie(&http.Cookie{Name: constname.UserToken, Value: validToken(t)})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("有效 token 应放行页面: %d", w.Code)
	}
}

// /data 未带口令必须 403；错误口令、空口令都不行
func TestDataAuthRejectsAnonymous(t *testing.T) {
	r := setupAuthTest(t)

	cases := []struct {
		name   string
		header string
		query  string
	}{
		{"无口令", "", ""},
		{"错误 header", "wrong-token", ""},
		{"错误 query", "", "wrong-token"},
		{"空 header", "", ""},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, "/data/x?"+c.query, nil)
		if c.header != "" {
			req.Header.Set("X-Monitor-Token", c.header)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s status=%d want 403", c.name, w.Code)
		}
	}
}

// 正确口令走 header 放行；query 形式不再支持，避免口令进日志
func TestDataAuthAcceptsToken(t *testing.T) {
	r := setupAuthTest(t)

	req := httptest.NewRequest(http.MethodGet, "/data/x", nil)
	req.Header.Set("X-Monitor-Token", testDataToken)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("header 口令应放行: %d", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/data/x?token="+testDataToken, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("query 传口令不应放行: %d", w.Code)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
