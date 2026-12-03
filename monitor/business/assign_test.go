package business

import "testing"

func TestWebsiteAssigned(t *testing.T) {
	cases := []struct {
		probes string
		probe  string
		want   bool
	}{
		{"", "内置探针", true},
		{"builtin,node2", "内置探针", true},
		{"builtin,node2", "node2", true},
		{"builtin", "node2", false},
		{"node2", "内置探针", false},
		{"  , node2 ", "node2", true},
	}
	for _, c := range cases {
		w := &Website{MonitorProbes: c.probes}
		if got := w.Assigned(c.probe); got != c.want {
			t.Fatalf("Assigned(%q, %q)=%v want %v", c.probes, c.probe, got, c.want)
		}
	}
}
