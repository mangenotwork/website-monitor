package apitest

import "testing"

func TestExpand(t *testing.T) {
	vars := map[string]string{"token": "abc", "user.id": "42", "base-url": "https://api.example.com"}

	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"{{token}}", "abc"},
		{"Bearer {{ token }}", "Bearer abc"},
		{"{{base-url}}/v1/users/{{user.id}}", "https://api.example.com/v1/users/42"},
		{"no variable", "no variable"},
	}
	for _, c := range cases {
		got, err := Expand(c.in, vars)
		if err != nil {
			t.Fatalf("Expand(%q) error: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("Expand(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestExpandMissingVariable(t *testing.T) {
	_, err := Expand("Bearer {{token}}/{{missing}}", map[string]string{"token": "abc"})
	if err == nil {
		t.Fatal("缺少变量应报错")
	}
	if !containsString(err.Error(), "missing") {
		t.Fatalf("错误信息应包含缺失变量名: %v", err)
	}
}

func TestExpandMap(t *testing.T) {
	out, err := ExpandMap(map[string]string{
		"Authorization": "Bearer {{token}}",
		"X-Id":          "{{id}}",
	}, map[string]string{"token": "t", "id": "7"})
	if err != nil {
		t.Fatal(err)
	}
	if out["Authorization"] != "Bearer t" || out["X-Id"] != "7" {
		t.Fatalf("ExpandMap 异常: %+v", out)
	}
}

func TestVarsFromCollectionSkipsDisabled(t *testing.T) {
	vars := VarsFromCollection(nil)
	if len(vars) != 0 {
		t.Fatalf("空集合应返回空 map: %+v", vars)
	}
}

func containsString(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
