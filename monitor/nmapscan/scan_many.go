package nmapscan

import (
	"context"
	"fmt"
	"sync"
)

// ScanMany 把多个目标按 MaxConcurrency 分片并发扫描，再合并为一份结果。
// 单目标时等价于 Scan；每个分片独立超时，分片失败只影响该分片。
func ScanMany(ctx context.Context, cfg *Config) *Result {
	if cfg == nil {
		return Scan(ctx, cfg)
	}
	if err := Validate(cfg); err != nil {
		return &Result{Targets: append([]string(nil), cfg.Targets...), Error: err.Error()}
	}
	if cfg.CapabilityOnly || len(cfg.Targets) <= 1 {
		return Scan(ctx, cfg)
	}

	shards := MaxConcurrency
	if shards < 1 {
		shards = 1
	}
	if shards > len(cfg.Targets) {
		shards = len(cfg.Targets)
	}

	// 轮转切分，保证每个分片都有目标。
	buckets := make([][]string, shards)
	for i, t := range cfg.Targets {
		buckets[i%shards] = append(buckets[i%shards], t)
	}

	merged := &Result{Targets: append([]string(nil), cfg.Targets...), Hosts: []HostItem{}}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []string
		warn []string
	)
	sem := make(chan struct{}, shards)
	for _, bucket := range buckets {
		if len(bucket) == 0 {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(targets []string) {
			defer wg.Done()
			defer func() { <-sem }()

			sub := *cfg
			sub.Targets = append([]string(nil), targets...)
			res := Scan(ctx, &sub)
			mu.Lock()
			defer mu.Unlock()
			if res.Error != "" {
				errs = append(errs, res.Error)
			}
			merged.Hosts = append(merged.Hosts, res.Hosts...)
			warn = append(warn, res.Warnings...)
			if len(res.Args) > len(merged.Args) {
				merged.Args = res.Args
			}
			if res.Version != "" {
				merged.Version = res.Version
			}
			if res.DurationMs > merged.DurationMs {
				merged.DurationMs = res.DurationMs
			}
			if res.StartedAt < merged.StartedAt || merged.StartedAt == 0 {
				merged.StartedAt = res.StartedAt
			}
		}(bucket)
	}
	wg.Wait()

	merged.Warnings = append(merged.Warnings, warn...)
	if len(errs) > 0 {
		merged.Error = fmt.Sprintf("%d/%d 个分片失败: %s", len(errs), shards, errs[0])
	}
	return merged
}
