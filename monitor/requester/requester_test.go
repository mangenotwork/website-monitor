package requester

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func echoServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redir" {
			http.Redirect(w, r, "/ok", http.StatusFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Method", r.Method)
		w.Header().Set("Set-Cookie", "sid=abc; Path=/")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"method":      r.Method,
			"query":       r.URL.RawQuery,
			"header":      r.Header.Get("X-Token"),
			"ua":          r.Header.Get("User-Agent"),
			"contentType": r.Header.Get("Content-Type"),
			"body":        string(body),
		})
	}))
}

func TestExecuteGET(t *testing.T) {
	srv := echoServer(t)
	defer srv.Close()

	result := Execute(&Request{
		Method:    "GET",
		URL:       srv.URL + "/echo?existing=1",
		Query:     map[string]string{"q": "a b"},
		Header:    map[string]string{"X-Token": "t1"},
		UserAgent: "test-agent",
		TimeoutMs: 2000,
	}, nil)
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	if result.Code != 200 || !strings.Contains(result.Body, `"query":"existing=1`) ||
		!strings.Contains(result.Body, "q=a+b") {
		t.Fatalf("query 未合并: %s", result.Body)
	}
	if !strings.Contains(result.Body, `"header":"t1"`) || !strings.Contains(result.Body, `"ua":"test-agent"`) {
		t.Fatalf("header/UA 未生效: %s", result.Body)
	}
	if len(result.Header["X-Method"]) != 1 || result.Header["X-Method"][0] != "GET" {
		t.Fatalf("响应头异常: %+v", result.Header)
	}
}

func TestExecutePOSTJSON(t *testing.T) {
	srv := echoServer(t)
	defer srv.Close()

	result := Execute(&Request{
		Method:    "POST",
		URL:       srv.URL + "/echo",
		BodyType:  "json",
		BodyJSON:  `{"a":1}`,
		TimeoutMs: 2000,
	}, nil)
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	if !strings.Contains(result.Body, `"method":"POST"`) || !strings.Contains(result.Body, `"body":"{\"a\":1}"`) {
		t.Fatalf("POST body 异常: %s", result.Body)
	}
	if !strings.Contains(result.Body, `"contentType":"application/json"`) {
		t.Fatalf("Content-Type 异常: %s", result.Body)
	}
}

func TestExecuteForm(t *testing.T) {
	srv := echoServer(t)
	defer srv.Close()

	result := Execute(&Request{
		Method:       "POST",
		URL:          srv.URL + "/echo",
		BodyType:     "x-www-form-urlencoded",
		BodyXWWWForm: map[string]string{"a": "1", "b": "two"},
		TimeoutMs:    2000,
	}, nil)
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	if !strings.Contains(result.Body, `"body":"a=1`) || !strings.Contains(result.Body, "b=two") {
		t.Fatalf("表单 body 异常: %s", result.Body)
	}
}

func TestExecuteRedirectAndValidate(t *testing.T) {
	srv := echoServer(t)
	defer srv.Close()

	calls := 0
	result := Execute(&Request{Method: "GET", URL: srv.URL + "/redir", TimeoutMs: 2000},
		func(raw string) error {
			calls++
			if strings.HasSuffix(raw, "/ok") {
				return fmt.Errorf("拦截跳转")
			}
			return nil
		})
	if result.Error == "" || !strings.Contains(result.Error, "拦截跳转") {
		t.Fatalf("跳转校验未生效: %+v", result)
	}
	if calls < 1 {
		t.Fatalf("validate 未被调用")
	}
}

func TestExecuteBadURL(t *testing.T) {
	result := Execute(&Request{Method: "GET", URL: "ftp://example.com/x"}, nil)
	if result.Error == "" {
		t.Fatal("非法协议应报错")
	}
}

func TestExecuteBodyTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", MaxBodyBytes+10)))
	}))
	defer srv.Close()

	result := Execute(&Request{Method: "GET", URL: srv.URL, TimeoutMs: 3000}, nil)
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	if !result.BodyTruncated || len(result.Body) != MaxBodyBytes {
		t.Fatalf("截断异常: truncated=%v len=%d", result.BodyTruncated, len(result.Body))
	}
}
