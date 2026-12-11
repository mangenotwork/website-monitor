package macscan

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// entry 从系统邻居表读到的一条记录。
type entry struct {
	IP        string
	MAC       string
	Interface string
}

// arpPairRE 匹配同一行里的 IPv4 与 MAC（兼容 Windows 的 "-" 和类 Unix 的 ":"）。
var arpPairRE = regexp.MustCompile(`(?i)(\d{1,3}(?:\.\d{1,3}){3})[^\n]*?([0-9a-f]{1,2}(?:[-:][0-9a-f]{1,2}){5})`)

// readARPEntries 读取执行节点的 ARP/邻居表。
func readARPEntries() ([]entry, error) {
	switch runtime.GOOS {
	case "windows":
		return readARPWindows()
	case "linux":
		return readARPLinux()
	case "darwin":
		return readARPDarwin()
	default:
		return nil, fmt.Errorf("当前系统（%s）不支持读取 ARP 表", runtime.GOOS)
	}
}

// runCommand 执行系统命令并返回 stdout；带超时避免 arp/ip 命令卡住。
func runCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func readARPWindows() ([]entry, error) {
	out, err := runCommand("arp", "-a")
	if err != nil {
		return nil, err
	}
	return parsePairs(out, ""), nil
}

func readARPLinux() ([]entry, error) {
	// /proc/net/arp 不需要额外命令；即使当前为空也可以正常返回空列表
	if data, err := os.ReadFile("/proc/net/arp"); err == nil {
		return parseProcARP(string(data)), nil
	}
	out, err := runCommand("ip", "neigh", "show")
	if err != nil {
		return nil, fmt.Errorf("读取 /proc/net/arp 失败且 ip neigh 不可用: %w", err)
	}
	return parseIPNeigh(out), nil
}

func readARPDarwin() ([]entry, error) {
	out, err := runCommand("arp", "-an")
	if err != nil {
		return nil, err
	}
	return parsePairs(out, ""), nil
}

// parsePairs 从 arp -a / arp -an 这类文本里提取 IP/MAC。
func parsePairs(data, iface string) []entry {
	list := make([]entry, 0)
	seen := map[string]bool{}
	for _, line := range strings.Split(data, "\n") {
		if strings.Contains(strings.ToLower(line), "incomplete") {
			continue
		}
		m := arpPairRE.FindStringSubmatch(line)
		if len(m) != 3 {
			continue
		}
		ip := net.ParseIP(m[1])
		if ip == nil || ip.To4() == nil {
			continue
		}
		mac := m[2]
		key := m[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		list = append(list, entry{IP: m[1], MAC: mac, Interface: iface})
	}
	return list
}

// parseProcARP 解析 Linux /proc/net/arp：
// IP address  HW type  Flags  HW address  Mask  Device
func parseProcARP(data string) []entry {
	list := make([]entry, 0)
	lines := strings.Split(data, "\n")
	if len(lines) <= 1 {
		return list
	}
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		// flags 0x2 表示已完成解析
		if fields[2] != "0x2" {
			continue
		}
		if net.ParseIP(fields[0]) == nil {
			continue
		}
		list = append(list, entry{IP: fields[0], MAC: fields[3], Interface: fields[5]})
	}
	return list
}

// parseIPNeigh 解析 `ip neigh show`：IP dev eth0 lladdr aa:bb:... REACHABLE
func parseIPNeigh(data string) []entry {
	list := make([]entry, 0)
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || net.ParseIP(fields[0]) == nil {
			continue
		}
		var iface, mac string
		for i := 1; i < len(fields)-1; i++ {
			switch fields[i] {
			case "dev":
				iface = fields[i+1]
			case "lladdr":
				mac = fields[i+1]
			}
		}
		if mac == "" {
			continue
		}
		list = append(list, entry{IP: fields[0], MAC: mac, Interface: iface})
	}
	return list
}
