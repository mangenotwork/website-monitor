package apitest

import "testing"

const sampleJSON = `{
  "code": 0,
  "data": {
    "token": "tk-123",
    "user": {"id": "u1", "name": "Alice"},
    "roles": ["admin", "user"],
    "0": "zero-key"
  }
}`

func TestJSONPathGet(t *testing.T) {
	cases := []struct {
		path  string
		want  string
		found bool
	}{
		{"$", `{"code":0,"data":{"0":"zero-key","roles":["admin","user"],"token":"tk-123","user":{"id":"u1","name":"Alice"}}}`, true},
		{"$.code", "0", true},
		{"data.token", "tk-123", true},
		{"$.data.user.name", "Alice", true},
		{"$.data.roles[0]", "admin", true},
		{"$.data.roles[-1]", "user", true},
		{"$['data']['user']['id']", "u1", true},
		{"$.data['0']", "zero-key", true},
		{"$.data[0]", "zero-key", true},
		{"$.data.0", "zero-key", true},
		{"$.data.roles[5]", "", false},
		{"$.data.missing", "", false},
		{"$.data.token.deeper", "", false},
	}
	for _, c := range cases {
		val, found, err := JSONPathGet([]byte(sampleJSON), c.path)
		if err != nil {
			t.Fatalf("JSONPathGet(%q) error: %v", c.path, err)
		}
		if found != c.found {
			t.Fatalf("JSONPathGet(%q) found=%v want %v", c.path, found, c.found)
		}
		if found && JSONString(val) != c.want {
			t.Fatalf("JSONPathGet(%q)=%q want %q", c.path, JSONString(val), c.want)
		}
	}
}

func TestJSONPathGetErrors(t *testing.T) {
	if _, _, err := JSONPathGet([]byte("not json"), "$.a"); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
	if _, _, err := JSONPathGet([]byte(`{"a":1}`), "$.a["); err == nil {
		t.Fatal("非法 JSONPath 应报错")
	}
	// 尾随内容不能当成合法 JSON，否则提取/断言会拿到误导性的结果
	if _, _, err := JSONPathGet([]byte(`{"a":1} trailing`), "$.a"); err == nil {
		t.Fatal("JSON 后存在多余内容应报错")
	}
}

func TestJSONStringNumbers(t *testing.T) {
	val, _, err := JSONPathGet([]byte(`{"n": 123456789012345678, "f": 1.50}`), "$.n")
	if err != nil {
		t.Fatal(err)
	}
	if JSONString(val) != "123456789012345678" {
		t.Fatalf("大整数被截断: %s", JSONString(val))
	}
}
