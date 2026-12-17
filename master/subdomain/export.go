package subdomain

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"website-monitor/master/entity"
)

// exportHeader 导出列顺序。
var exportHeader = []string{
	"子域名", "状态", "置信度", "来源", "A", "AAAA", "CNAME", "MX", "TXT", "SRV",
	"HTTP状态", "标题", "Server", "CDN", "证书主题", "颁发者", "证书到期", "泛解析", "首次发现",
}

// ExportCSV 生成带 BOM 的 CSV。
func ExportCSV(task *entity.SubdomainTask) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	w := csv.NewWriter(&buf)
	if err := w.Write(exportHeader); err != nil {
		return nil, err
	}
	for _, h := range task.Hosts {
		if err := w.Write(exportRow(h)); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportXLSX 生成单 sheet 的 xlsx。
func ExportXLSX(task *entity.SubdomainTask) ([]byte, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	const sheet = "子域名"
	idx, err := f.NewSheet(sheet)
	if err != nil {
		return nil, err
	}
	f.SetActiveSheet(idx)
	_ = f.DeleteSheet("Sheet1")

	for i, h := range exportHeader {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue(sheet, cell, h)
	}
	for r, host := range task.Hosts {
		for i, v := range exportRow(host) {
			cell, _ := excelize.CoordinatesToCellName(i+1, r+2)
			_ = f.SetCellValue(sheet, cell, v)
		}
	}

	widths := map[string]float64{
		"A": 34, "B": 12, "C": 10, "D": 22, "E": 18, "F": 18, "G": 28, "H": 24,
		"I": 32, "J": 24, "K": 10, "L": 36, "M": 18, "N": 14, "O": 30, "P": 30,
		"Q": 20, "R": 10, "S": 20,
	}
	for col, w := range widths {
		_ = f.SetColWidth(sheet, col, col, w)
	}
	_ = f.SetRowHeight(sheet, 1, 22)

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func exportRow(h *entity.SubdomainHost) []string {
	if h == nil {
		return nil
	}
	httpCode := ""
	if h.HTTP != nil && h.HTTP.Code > 0 {
		httpCode = strconv.Itoa(h.HTTP.Code)
	}
	title, server, cdn, subject, issuer, notAfter := "", "", "", "", "", ""
	if h.HTTP != nil {
		title = h.HTTP.Title
		server = h.HTTP.Server
		cdn = h.HTTP.CDN
	}
	if h.Cert != nil {
		subject = h.Cert.Subject
		issuer = h.Cert.Issuer
		if h.Cert.NotAfter > 0 {
			notAfter = time.Unix(h.Cert.NotAfter, 0).Format("2006-01-02")
		}
	}
	firstSeen := ""
	if h.FirstSeen > 0 {
		firstSeen = time.Unix(h.FirstSeen, 0).Format("2006-01-02 15:04:05")
	}
	return []string{
		h.Host,
		stateText(h.State),
		strconv.Itoa(h.Confidence),
		strings.Join(h.Sources, ","),
		strings.Join(h.DNS.A, ";"),
		strings.Join(h.DNS.AAAA, ";"),
		strings.Join(h.DNS.CNAME, ";"),
		strings.Join(h.DNS.MX, ";"),
		strings.Join(h.DNS.TXT, ";"),
		strings.Join(h.DNS.SRV, ";"),
		httpCode,
		title,
		server,
		cdn,
		subject,
		issuer,
		notAfter,
		boolText(h.Wildcard),
		firstSeen,
	}
}

func stateText(state string) string {
	switch state {
	case entity.SubdomainStateAlive:
		return "存活"
	case entity.SubdomainStateDNSOnly:
		return "仅DNS"
	default:
		return "不可解析"
	}
}

func boolText(v bool) string {
	if v {
		return "是"
	}
	return "否"
}

// ExportFilename 生成安全的下载文件名（只保留 ASCII 字符）。
func ExportFilename(task *entity.SubdomainTask, format string) string {
	root := "subdomain"
	id := "task"
	if task != nil {
		if task.Root != "" {
			root = task.Root
		}
		if task.ID != "" {
			id = task.ID
		}
	}
	root = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		case r == '.':
			return r
		default:
			return '_'
		}
	}, root)
	ts := time.Now().Format("20060102-150405")
	return fmt.Sprintf("%s_%s_%s.%s", root, id, ts, format)
}
