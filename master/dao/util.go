package dao

import "strings"

func urlStr(url string) string {
	if len(url) < 1 {
		panic("url is null")
	}
	// 判断前缀要忽略大小写，并覆盖 "http://a" 这种刚好 8 字节的输入，
	// 否则会拼成 https://http://a
	lower := strings.ToLower(url)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return url
	}
	return "https://" + url
}

// InspectCode 请求状态码出现 >=400, >=500 的状态码视为网站url有问题
func InspectCode(code int) bool {

	if code >= 400 {
		return false
	}

	return true
}
