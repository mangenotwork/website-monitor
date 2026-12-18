package nmapscan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// 常见安装路径：用户可能装了 nmap 但没在 PATH 里（Windows 安装包默认不在 PATH，
// macOS 通过 Homebrew 装在 /opt/homebrew/bin，Linux 一般在 /usr/bin）。
var commonPaths = map[string][]string{
	"linux": {
		"/usr/bin/nmap",
		"/usr/local/bin/nmap",
		"/snap/bin/nmap",
		"/opt/nmap/bin/nmap",
	},
	"darwin": {
		"/usr/local/bin/nmap",
		"/opt/homebrew/bin/nmap",
		"/opt/local/bin/nmap",
		"/Applications/nmap.app/Contents/MacOS/nmap",
	},
	"windows": {
		`C:\Program Files (x86)\Nmap\nmap.exe`,
		`C:\Program Files\Nmap\nmap.exe`,
		`C:\Program Files (x86)\Nmap\nmap.exe`,
		`C:\Nmap\nmap.exe`,
		`C:\nmap\nmap.exe`,
	},
}

// discoverMu 保护 resolved 缓存。
var (
	discoverMu sync.Mutex
	resolved   string
	resolvedOK bool
	lastTried  []string
)

// DiscoverResult 一次 nmap 定位结果。
type DiscoverResult struct {
	Binary     string   `json:"binary"`     // 实际使用的可执行路径/命令
	Configured string   `json:"configured"` // app.yaml 里配置的值
	Found      bool     `json:"found"`
	Tried      []string `json:"tried"` // 尝试过的路径，便于前端提示
}

// Discover 定位可用的 nmap：
//  1. 配置了绝对/相对路径且文件存在 → 直接使用；
//  2. 配置的是命令名（默认 "nmap"）→ 先找 PATH，再找各平台常见路径；
//  3. 结果缓存，ResetDiscovery 可清空（改配置或手动重新检测时调用）。
func Discover() DiscoverResult {
	discoverMu.Lock()
	defer discoverMu.Unlock()

	configured := strings.TrimSpace(Binary)
	if configured == "" {
		configured = "nmap"
	}

	if resolvedOK && resolved != "" && fileExists(resolved) {
		return DiscoverResult{Binary: resolved, Configured: configured, Found: true, Tried: append([]string(nil), lastTried...)}
	}
	resolvedOK = false
	resolved = ""

	tried := make([]string, 0, 8)
	addTried := func(p string) {
		if p == "" {
			return
		}
		for _, v := range tried {
			if v == p {
				return
			}
		}
		tried = append(tried, p)
	}

	// 1) 配置项本身是一个存在的文件（绝对路径或相对路径）。
	if looksLikePath(configured) {
		addTried(configured)
		if fileExists(configured) {
			return finishDiscover(configured, configured, tried, true)
		}
	}

	// 2) PATH 查找。
	addTried(configured)
	if lp, err := exec.LookPath(configured); err == nil && fileExists(lp) {
		return finishDiscover(lp, configured, tried, true)
	}

	// 3) 各平台常见安装路径。
	paths := commonPaths[runtime.GOOS]
	if runtime.GOOS == "windows" {
		// 环境变量里的安装目录（部分版本会设置）。
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
			if dir := os.Getenv(env); dir != "" {
				paths = append(paths, filepath.Join(dir, "Nmap", "nmap.exe"))
			}
		}
	}
	for _, p := range paths {
		addTried(p)
		if fileExists(p) {
			return finishDiscover(p, configured, tried, true)
		}
	}

	return finishDiscover("", configured, tried, false)
}

func finishDiscover(path, configured string, tried []string, found bool) DiscoverResult {
	resolved = path
	resolvedOK = found
	lastTried = append([]string(nil), tried...)
	if found {
		// 找到后固定使用实际路径，避免 PATH 变化导致后续失败。
		Binary = path
	}
	return DiscoverResult{Binary: path, Configured: configured, Found: found, Tried: tried}
}

// ResetDiscovery 清空定位缓存（配置变更、手动重新检测时调用）。
func ResetDiscovery() {
	discoverMu.Lock()
	resolved = ""
	resolvedOK = false
	lastTried = nil
	discoverMu.Unlock()
}

func looksLikePath(s string) bool {
	if strings.ContainsAny(s, `/\`) {
		return true
	}
	return strings.HasPrefix(s, ".")
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	if info.IsDir() {
		return false
	}
	// Windows 上不校验执行位；Unix 上要求可执行位，避免把同名的普通文件当命令。
	if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
		return false
	}
	return true
}

// InstallHint 返回当前平台的 nmap 安装说明（纯文本，供页面/接口直接展示）。
func InstallHint() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows 安装 nmap：\n" +
			"1) 下载安装包 https://nmap.org/download.html （Windows self-installer）并安装；\n" +
			"2) 安装时勾选 Npcap（抓包驱动），-O/-sS 需要它；\n" +
			"3) 默认安装目录为 C:\\Program Files (x86)\\Nmap\\nmap.exe，本系统会自动在该路径查找；\n" +
			"4) 若装在其它位置，在 master/conf/app.yaml 的 nmap.binary 填绝对路径，例如：\n" +
			`   binary: "D:/tools/nmap/nmap.exe"` + "\n" +
			"5) 也可用包管理器：winget install Insecure.Nmap 或 choco install nmap。"
	case "darwin":
		return "macOS 安装 nmap：\n" +
			"1) Homebrew：brew install nmap（Apple Silicon 在 /opt/homebrew/bin，Intel 在 /usr/local/bin，本系统会自动查找）；\n" +
			"2) 或从 https://nmap.org/download.html 下载 .dmg 安装；\n" +
			"3) 验证：nmap --version；\n" +
			"4) 若不在默认路径，在 master/conf/app.yaml 的 nmap.binary 填绝对路径。"
	default:
		return "Linux 安装 nmap：\n" +
			"1) Debian/Ubuntu：sudo apt update && sudo apt install -y nmap\n" +
			"2) CentOS/RHEL：sudo yum install -y nmap 或 sudo dnf install -y nmap\n" +
			"3) Alpine：apk add nmap nmap-scripts\n" +
			"4) Arch：sudo pacman -S nmap\n" +
			"5) 验证：nmap --version；-O/-sS 需要 root 或 CAP_NET_RAW\n" +
			"6) 若不在默认路径，在 master/conf/app.yaml 的 nmap.binary 填绝对路径。"
	}
}

// ProbeVersion 定位并读取版本；失败时返回定位结果与错误，便于前端显示安装说明。
func ProbeVersion(ctx context.Context) (DiscoverResult, string, error) {
	d := Discover()
	if !d.Found {
		return d, "", ErrNotAvailable
	}
	out, err := exec.CommandContext(ctx, d.Binary, "--version").CombinedOutput()
	if err != nil {
		if len(out) > 0 {
			return d, "", wrapNotAvailable(firstLine(string(out)))
		}
		return d, "", ErrNotAvailable
	}
	line := firstLine(string(out))
	if line == "" {
		line = "nmap 可用"
	}
	return d, line, nil
}

func wrapNotAvailable(detail string) error {
	if detail == "" {
		return ErrNotAvailable
	}
	return &notAvailableError{detail: detail}
}

type notAvailableError struct{ detail string }

func (e *notAvailableError) Error() string { return ErrNotAvailable.Error() + ": " + e.detail }
func (e *notAvailableError) Unwrap() error { return ErrNotAvailable }
