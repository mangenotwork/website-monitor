package entity

import "website-monitor/monitor/stressmodel"

// 压力测试模型已下沉到 monitor/stressmodel，让 master 与探针共用同一份执行逻辑；
// 这里保留类型别名，dao / handler 等既有代码无需改动。
const (
	StressStatusRunning  = stressmodel.StressStatusRunning
	StressStatusFinished = stressmodel.StressStatusFinished
	StressStatusStopped  = stressmodel.StressStatusStopped
	StressStatusError    = stressmodel.StressStatusError
)

type (
	StressTestConfig     = stressmodel.Config
	StressTestLatency    = stressmodel.Latency
	StressTestWindow     = stressmodel.Window
	StressTestError      = stressmodel.ErrorSample
	StressTestMetrics    = stressmodel.Metrics
	StressTestProgress   = stressmodel.Progress
	StressTestRun        = stressmodel.Run
	StressTestRunSummary = stressmodel.RunSummary
)
