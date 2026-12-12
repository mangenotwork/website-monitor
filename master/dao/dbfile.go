package dao

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/log"
)

// ResolveDBPath 决定数据库文件的绝对路径。
//
// 优先级：
//  1. 环境变量 WM_DB_PATH（部署/测试用它把数据放到固定盘位，避免受启动目录影响）
//  2. 传入的 path（通常来自 app.yaml 的 dbPath，或默认 ./data.db）
//
// 返回值一定是绝对路径：数据库位置只与配置有关，**不再随启动目录漂移**。
// 相对路径按当前工作目录解析一次，之后所有日志/备份都使用这个绝对路径。
func ResolveDBPath(path string) string {
	if env := strings.TrimSpace(os.Getenv("WM_DB_PATH")); env != "" {
		path = env
	}
	path = strings.TrimSpace(path)
	if path == "" {
		path = DBPath
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// BackupDBFile 在打开数据库前把现有文件复制一份，保留最近 keep 份。
//
// 目的：误删、写坏、磁盘异常时还有一份可回滚的快照；数据文件很小（几十 KB~MB），
// 每次启动复制一份的成本可以忽略。
func BackupDBFile(path string, keep int) {
	if keep <= 0 {
		keep = 5
	}
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return // 首次启动或空文件，没有可备份的内容
	}

	bak := fmt.Sprintf("%s.bak%d", path, 1)
	// 轮转保留 1..keep：先丢掉最旧的一份（bak_keep），再把 bak_(keep-1) → bak_keep … bak1 → bak2，
	// 最后把当前文件复制成新的 bak1。
	if _, err := os.Stat(fmt.Sprintf("%s.bak%d", path, keep)); err == nil {
		_ = os.Remove(fmt.Sprintf("%s.bak%d", path, keep))
	}
	for i := keep - 1; i >= 1; i-- {
		from := fmt.Sprintf("%s.bak%d", path, i)
		to := fmt.Sprintf("%s.bak%d", path, i+1)
		if _, err := os.Stat(from); err == nil {
			_ = os.Remove(to)
			_ = os.Rename(from, to)
		}
	}
	if _, err := os.Stat(bak); err == nil {
		_ = os.Remove(bak)
	}
	if err := copyFile(path, bak); err != nil {
		log.Warn("备份数据库失败（不影响启动）: ", err)
		return
	}
	log.Info("已备份数据库: ", bak)
}

// DBFileInfo 返回数据库文件大小与最近一次备份，便于启动日志一眼看出用错了库。
func DBFileInfo(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return "数据库不存在（首次启动会新建）"
	}
	backups := make([]string, 0, 8)
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			// 只认 data.db.bak1 这类同源备份，避免把测试库算进来
			prefix := base + ".bak"
			if len(e.Name()) > len(prefix) && e.Name()[:len(prefix)] == prefix {
				backups = append(backups, fmt.Sprintf("%s(%d字节)", e.Name(), fileSize(filepath.Join(dir, e.Name()))))
			}
		}
	}
	sort.Strings(backups)
	if len(backups) == 0 {
		return fmt.Sprintf("%d 字节，暂无备份", st.Size())
	}
	return fmt.Sprintf("%d 字节，备份: %s", st.Size(), strings.Join(backups, " "))
}

// CountRecords 统计指定表的记录数（启动日志用）。
func CountRecords(table string) int {
	if DB.Conn == nil {
		return 0
	}
	n := 0
	_ = DB.View(func(tx *bolt.Tx) error {
		if b := tx.Bucket([]byte(table)); b != nil {
			n = b.Stats().KeyN
		}
		return nil
	})
	return n
}

func fileSize(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.Size()
	}
	return 0
}

// copyFile 复制文件（用于数据库备份）。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// 先写临时文件再改名，避免备份到一半进程被杀留下半个文件
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
