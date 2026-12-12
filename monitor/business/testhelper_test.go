package business

import (
	"fmt"
	"sync/atomic"
	"time"
)

// testSeq 测试内唯一的任务 ID 序列，避免 -count 重复运行时命中进程内的「已执行」去重表。
var testSeq int64

// uniqueTaskID 生成测试用任务 ID；仅测试使用，生产任务 ID 由 master 下发。
func uniqueTaskID(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), atomic.AddInt64(&testSeq, 1))
}
