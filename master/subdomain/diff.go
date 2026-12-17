package subdomain

import (
	"sort"
	"strconv"

	"website-monitor/master/entity"
)

// BuildDiff 对比两次同根域任务：新增、消失、状态/HTTP 变化。
func BuildDiff(current, base *entity.SubdomainTask) *entity.SubdomainDiff {
	out := &entity.SubdomainDiff{
		Added:   make([]*entity.SubdomainHostBrief, 0),
		Removed: make([]*entity.SubdomainHostBrief, 0),
		Changed: make([]*entity.SubdomainHostChange, 0),
	}
	if current != nil {
		out.TaskID = current.ID
		out.Root = current.Root
	}
	if base != nil {
		out.BaseTaskID = base.ID
		out.BaseCreatedAt = base.CreatedAt
	}

	cur := hostBriefMap(current)
	old := hostBriefMap(base)

	for host, after := range cur {
		before, ok := old[host]
		if !ok {
			out.Added = append(out.Added, after)
			continue
		}
		fields := make([]string, 0, 4)
		if before.State != after.State {
			fields = append(fields, "state")
		}
		if before.HTTPCode != after.HTTPCode {
			fields = append(fields, "httpCode")
		}
		if before.Title != after.Title {
			fields = append(fields, "title")
		}
		if before.Wildcard != after.Wildcard {
			fields = append(fields, "wildcard")
		}
		// 置信度变化超过 10 才当作变化，避免小波动刷屏。
		if diffAbs(before.Confidence, after.Confidence) >= 10 {
			fields = append(fields, "confidence")
		}
		if len(fields) > 0 {
			out.Changed = append(out.Changed, &entity.SubdomainHostChange{
				Host: host, Before: before, After: after, Fields: fields,
			})
		}
	}
	for host, before := range old {
		if _, ok := cur[host]; !ok {
			out.Removed = append(out.Removed, before)
		}
	}

	sortBriefs(out.Added)
	sortBriefs(out.Removed)
	sort.Slice(out.Changed, func(i, j int) bool { return out.Changed[i].Host < out.Changed[j].Host })
	out.Counts = entity.SubdomainDiffCounts{
		Added:   len(out.Added),
		Removed: len(out.Removed),
		Changed: len(out.Changed),
	}
	return out
}

func hostBriefMap(task *entity.SubdomainTask) map[string]*entity.SubdomainHostBrief {
	out := make(map[string]*entity.SubdomainHostBrief)
	if task == nil {
		return out
	}
	for _, h := range task.Hosts {
		if h == nil || h.Host == "" {
			continue
		}
		out[h.Host] = hostBrief(h)
	}
	return out
}

func hostBrief(h *entity.SubdomainHost) *entity.SubdomainHostBrief {
	b := &entity.SubdomainHostBrief{
		Host:        h.Host,
		State:       h.State,
		Sources:     append([]string(nil), h.Sources...),
		Confidence:  h.Confidence,
		Wildcard:    h.Wildcard,
		Attribution: h.Attribution,
	}
	if h.Takeover != nil {
		b.Takeover = h.Takeover.Provider
	}
	if h.HTTP != nil {
		b.HTTPCode = h.HTTP.Code
		b.Title = h.HTTP.Title
	}
	return b
}

func sortBriefs(list []*entity.SubdomainHostBrief) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Confidence != list[j].Confidence {
			return list[i].Confidence > list[j].Confidence
		}
		return list[i].Host < list[j].Host
	})
}

func diffAbs(a, b int) int {
	v := a - b
	if v < 0 {
		v = -v
	}
	return v
}

// DiffText 供导出/日志使用的简短描述。
func DiffText(d *entity.SubdomainDiff) string {
	if d == nil {
		return ""
	}
	return "新增 " + strconv.Itoa(d.Counts.Added) +
		"，消失 " + strconv.Itoa(d.Counts.Removed) +
		"，变化 " + strconv.Itoa(d.Counts.Changed)
}
