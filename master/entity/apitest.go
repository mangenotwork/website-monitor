package entity

// 接口测试结果状态。
const (
	APITestPass  = "pass"  // 断言全部通过
	APITestFail  = "fail"  // 请求成功但断言失败
	APITestError = "error" // 请求或变量提取失败
)

// 接口测试触发方式。
const (
	APITestTriggerCollection = "collection" // 整个集合批量执行
	APITestTriggerCase       = "case"       // 单个用例执行
)

// APITestCollection 接口测试集合。
// 一个集合通常对应一个被测服务：BaseURL、公共 Header 与变量在这一层配置，
// 集合内的用例按 Sort 顺序执行，前一个用例提取的变量可以给后一个用例使用。
type APITestCollection struct {
	ID        string             `json:"id"`        // 集合 ID（主键）
	Name      string             `json:"name"`      // 集合名称
	Note      string             `json:"note"`      // 描述
	BaseURL   string             `json:"baseURL"`   // 被测服务根地址，可被用例的绝对 URL 覆盖
	Header    map[string]string  `json:"header"`    // 集合级公共请求头，用例的同名 Header 优先
	Variables []*APITestVariable `json:"variables"` // 集合级变量，运行时可被临时变量覆盖

	CaseCount int   `json:"caseCount"` // 用例数，随用例增删维护
	Created   int64 `json:"created"`
	Updated   int64 `json:"updated"`

	// 最近一次执行摘要，随 RunAdd 更新，用于集合列表展示，避免每次列集合都扫运行记录。
	LastRunID      string `json:"lastRunId"`
	LastRunAt      int64  `json:"lastRunAt"`
	LastRunStatus  string `json:"lastRunStatus"`
	LastRunTrigger string `json:"lastRunTrigger"` // collection / case，便于区分整批与单用例
	LastRunTotal   int    `json:"lastRunTotal"`
	LastRunPassed  int    `json:"lastRunPassed"`
	LastRunFailed  int    `json:"lastRunFailed"`
}

// APITestVariable 集合级变量，可在 URL / Header / Query / Body 中用 {{name}} 引用。
type APITestVariable struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Enable bool   `json:"enable"`
	Note   string `json:"note"`
}

// APITestCase 接口测试用例：一次 HTTP 请求 + 一组断言 + 一组变量提取。
type APITestCase struct {
	ID           string            `json:"id"`
	CollectionID string            `json:"collectionId"`
	Name         string            `json:"name"`
	Note         string            `json:"note"`
	Method       string            `json:"method"`
	URL          string            `json:"url"` // 绝对地址，或以 / 开头的相对路径（拼到集合 BaseURL）
	Header       map[string]string `json:"header"`
	Query        map[string]string `json:"query"`

	BodyType     string            `json:"bodyType"` // none/json/text/xml/x-www-form-urlencoded/form-data
	BodyJSON     string            `json:"bodyJson"`
	BodyText     string            `json:"bodyText"`
	BodyFormData map[string]string `json:"bodyFormData"`
	BodyXWWWForm map[string]string `json:"bodyXWWWForm"`

	TimeoutMs  int64               `json:"timeoutMs"` // 0 表示使用默认 15s
	Assertions []*APITestAssertion `json:"assertions"`
	Extractors []*APITestExtractor `json:"extractors"`
	Sort       int                 `json:"sort"` // 批跑顺序，小的先执行
	Created    int64               `json:"created"`
	Updated    int64               `json:"updated"`
}

// 断言类型。
const (
	APITestAssertStatus          = "status"            // 响应状态码
	APITestAssertRespTime        = "resp_time"         // 响应耗时（ms）
	APITestAssertBodyContains    = "body_contains"     // 响应体包含文本
	APITestAssertBodyNotContains = "body_not_contains" // 响应体不包含文本
	APITestAssertBodyRegex       = "body_regex"        // 响应体匹配正则
	APITestAssertJSON            = "json"              // 按 JSONPath 取值后比较
	APITestAssertHeader          = "header"            // 响应头比较
)

// 断言比较操作符。
const (
	APITestOpEq          = "eq"
	APITestOpNe          = "ne"
	APITestOpContains    = "contains"
	APITestOpNotContains = "not_contains"
	APITestOpRegex       = "regex"
	APITestOpExists      = "exists"
	APITestOpNotExists   = "not_exists"
	APITestOpGt          = "gt"
	APITestOpGte         = "gte"
	APITestOpLt          = "lt"
	APITestOpLte         = "lte"
)

// APITestAssertion 一条断言。
type APITestAssertion struct {
	ID       string `json:"id"`
	Enable   bool   `json:"enable"`
	Type     string `json:"type"`
	Target   string `json:"target"` // json 断言是 JSONPath，header 断言是响应头名
	Op       string `json:"op"`
	Expected string `json:"expected"`
}

// 变量提取类型。
const (
	APITestExtractJSON   = "json"   // JSONPath
	APITestExtractHeader = "header" // 响应头
	APITestExtractRegex  = "regex"  // 正则，优先取第一个捕获组
	APITestExtractCookie = "cookie" // 响应 Cookie 值
)

// APITestExtractor 从响应中提取变量，供后续用例使用。
type APITestExtractor struct {
	ID         string `json:"id"`
	Enable     bool   `json:"enable"`
	Type       string `json:"type"`
	Name       string `json:"name"`       // 变量名，不允许重名
	Expression string `json:"expression"` // JSONPath / 响应头名 / 正则 / Cookie 名
}

// APITestRun 一次批量或单用例执行报告。
// 报告整份落库，按集合最多保留固定条数，避免 BoltDB 无限增长。
type APITestRun struct {
	ID             string               `json:"id"`
	CollectionID   string               `json:"collectionId"`
	CollectionName string               `json:"collectionName"`
	Trigger        string               `json:"trigger"` // collection / case
	StartAt        int64                `json:"startAt"`
	EndAt          int64                `json:"endAt"`
	DurationMs     int64                `json:"durationMs"`
	Status         string               `json:"status"` // pass / fail / error
	Total          int                  `json:"total"`
	Passed         int                  `json:"passed"`
	Failed         int                  `json:"failed"`
	Errored        int                  `json:"errored"`
	Variables      map[string]string    `json:"variables"` // 执行结束时的变量快照
	Cases          []*APITestCaseResult `json:"cases"`
}

// APITestCaseResult 单个用例的执行结果。
// 响应体只保留截断后的文本，避免一次执行把大响应整份写进 BoltDB。
type APITestCaseResult struct {
	CaseID     string                 `json:"caseId"`
	Name       string                 `json:"name"`
	Method     string                 `json:"method"`
	URL        string                 `json:"url"`
	Status     string                 `json:"status"`
	RespCode   int                    `json:"respCode"`
	RespTimeMs int64                  `json:"respTimeMs"`
	RespSize   int                    `json:"respSize"`
	RespHeader map[string][]string    `json:"respHeader"`
	RespBody   string                 `json:"respBody"`
	Error      string                 `json:"error"`
	Assertions []*APITestAssertResult `json:"assertions"`
	Extracted  map[string]string      `json:"extracted"`
	StartedAt  int64                  `json:"startedAt"`
}

// APITestAssertResult 单条断言的判定结果。
type APITestAssertResult struct {
	AssertionID string `json:"assertionId"`
	Type        string `json:"type"`
	Target      string `json:"target"`
	Op          string `json:"op"`
	Expected    string `json:"expected"`
	Actual      string `json:"actual"`
	Pass        bool   `json:"pass"`
	Msg         string `json:"msg"`
}

// APITestRunSummary 运行记录摘要，列表接口只返回摘要。
type APITestRunSummary struct {
	ID             string `json:"id"`
	CollectionID   string `json:"collectionId"`
	CollectionName string `json:"collectionName"`
	Trigger        string `json:"trigger"`
	StartAt        int64  `json:"startAt"`
	DurationMs     int64  `json:"durationMs"`
	Status         string `json:"status"`
	Total          int    `json:"total"`
	Passed         int    `json:"passed"`
	Failed         int    `json:"failed"`
	Errored        int    `json:"errored"`
}
