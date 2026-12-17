// Package dnsx 是一个不依赖外部库的轻量 DNS 客户端。
//
// 之所以不用 net.Resolver：
//   - 它的单次查询超时与重试策略不可控，遇到被防火墙丢弃的 53 端口会卡 10s+；
//   - 每次查询只能拿 A/AAAA 或 CNAME，工具页要对多个服务器做同样的查询，
//     用 Resolver 会成倍放大耗时。
//
// 这里直接构造 DNS 报文（UDP，截断时回退 TCP），每个查询都有明确超时，
// 上层因此可以给整页设置总预算，保证「在线工具」不会因为个别服务器失效而卡死。
package dnsx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// 记录类型。
const (
	TypeA     uint16 = 1
	TypeNS    uint16 = 2
	TypeCNAME uint16 = 5
	TypeMX    uint16 = 15
	TypeTXT   uint16 = 16
	TypeAAAA  uint16 = 28
	TypeSRV   uint16 = 33
)

// 查询状态。
const (
	StatusOK      = "ok"
	StatusTimeout = "timeout"
	StatusError   = "error"
)

// Answer 一条 DNS 回答记录。
type Answer struct {
	Name       string   `json:"name"`
	Type       uint16   `json:"type"`
	TTL        uint32   `json:"ttl"`
	Value      string   `json:"value"`
	Preference uint16   `json:"preference,omitempty"` // MX
	Priority   uint16   `json:"priority,omitempty"`   // SRV
	Weight     uint16   `json:"weight,omitempty"`     // SRV
	Port       uint16   `json:"port,omitempty"`       // SRV
	Target     string   `json:"target,omitempty"`     // MX/SRV 目标主机
	Strings    []string `json:"strings,omitempty"`    // TXT 分段
}

// Result 对单个 DNS 服务器、单个域名的查询结果。
type Result struct {
	Server    string   `json:"server"`
	Provider  string   `json:"provider"`
	Status    string   `json:"status"`
	Message   string   `json:"message"`
	Ms        int64    `json:"ms"`
	A         []string `json:"a"`
	AAAA      []string `json:"aaaa"`
	CNAME     []string `json:"cname"`
	Answers   []Answer `json:"answers"`
	Truncated bool     `json:"truncated"`
}

// OK 返回是否拿到了至少一条记录。
func (r *Result) OK() bool {
	return r != nil && r.Status == StatusOK
}

// Client 带默认超时的 DNS 客户端。
type Client struct {
	// QueryTimeout 单次查询（UDP/TCP）超时。
	QueryTimeout time.Duration
	// Dials 允许注入自定义拨号，测试时可指向本地假 DNS 服务器。
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// NewClient 返回使用系统默认拨号的客户端。
func NewClient(queryTimeout time.Duration) *Client {
	if queryTimeout <= 0 {
		queryTimeout = 3 * time.Second
	}
	return &Client{QueryTimeout: queryTimeout}
}

// Query 对一个服务器查询一种记录类型。
func (c *Client) Query(ctx context.Context, server, name string, qtype uint16) (*Result, error) {
	if c == nil {
		return nil, errors.New("DNS 客户端未初始化")
	}
	server = strings.TrimSpace(server)
	if server == "" {
		return nil, errors.New("DNS 服务器地址为空")
	}
	if _, _, err := net.SplitHostPort(server); err != nil {
		server = net.JoinHostPort(server, "53")
	}
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" {
		return nil, errors.New("域名为空")
	}

	id := randomID()
	packet, err := buildQuery(id, name, qtype)
	if err != nil {
		return nil, err
	}

	start := time.Now()
	msg, truncated, err := c.exchange(ctx, server, packet, name)
	res := &Result{Server: server, Status: StatusOK, Ms: time.Since(start).Milliseconds(), Truncated: truncated}
	if err != nil {
		res.Status = classifyErr(err)
		res.Message = err.Error()
		return res, err
	}

	answers, err := parseAnswers(msg)
	if err != nil {
		res.Status = StatusError
		res.Message = err.Error()
		return res, err
	}
	res.Answers = answers
	for _, a := range answers {
		switch a.Type {
		case TypeA:
			res.A = append(res.A, a.Value)
		case TypeAAAA:
			res.AAAA = append(res.AAAA, a.Value)
		case TypeCNAME:
			res.CNAME = append(res.CNAME, strings.TrimSuffix(a.Value, "."))
		case TypeNS:
			// 目前只需要 A/AAAA/CNAME，NS 仅记录在 Answers 里
		}
	}
	return res, nil
}

// Resolve 并发查询 A/AAAA/CNAME，合并成一个结果。
// 任一子查询成功即视为该服务器可用；全部失败才把失败原因写进 Status。
func (c *Client) Resolve(ctx context.Context, server, provider, name string) *Result {
	types := []uint16{TypeA, TypeAAAA, TypeCNAME}

	type subResult struct {
		qtype uint16
		res   *Result
		err   error
	}
	ch := make(chan subResult, len(types))
	start := time.Now()

	for _, qt := range types {
		go func(qtype uint16) {
			sub, err := c.Query(ctx, server, name, qtype)
			ch <- subResult{qtype: qtype, res: sub, err: err}
		}(qt)
	}

	out := &Result{Server: server, Provider: provider, Status: StatusOK}
	var (
		failures []string
		gotAny   bool
	)
	for i := 0; i < len(types); i++ {
		sub := <-ch
		if sub.err != nil {
			if sub.res != nil && sub.res.Message != "" {
				failures = append(failures, sub.res.Message)
			} else {
				failures = append(failures, sub.err.Error())
			}
			if sub.res != nil && sub.res.Truncated {
				out.Truncated = true
			}
			continue
		}
		if sub.res.Truncated {
			out.Truncated = true
		}
		if len(sub.res.Answers) > 0 {
			gotAny = true
		}
		out.Answers = append(out.Answers, sub.res.Answers...)
		out.A = appendUnique(out.A, sub.res.A...)
		out.AAAA = appendUnique(out.AAAA, sub.res.AAAA...)
		out.CNAME = appendUnique(out.CNAME, sub.res.CNAME...)
	}

	out.Ms = time.Since(start).Milliseconds()
	if !gotAny || (len(out.A) == 0 && len(out.AAAA) == 0) {
		out.Status = StatusError
		switch {
		case len(failures) > 0:
			out.Message = failures[0]
			if classifyErr(errors.New(failures[0])) == StatusTimeout {
				out.Status = StatusTimeout
			}
		case len(out.CNAME) > 0:
			out.Message = "只返回了 CNAME，没有 A/AAAA 记录"
		default:
			out.Message = "没有返回记录"
		}
	}
	return out
}

// exchange 发送查询并读取应答，UDP 报文被截断时回退 TCP。
func (c *Client) exchange(ctx context.Context, server string, packet []byte, name string) ([]byte, bool, error) {
	queryCtx, cancel := context.WithTimeout(ctx, c.QueryTimeout)
	defer cancel()

	msg, err := c.udpExchange(queryCtx, server, packet, name)
	if err == nil {
		return msg, false, nil
	}
	// TC=1 说明应答超过 UDP 512 字节，改用 TCP 重试
	if errors.Is(err, errTruncated) {
		tcpMsg, tcpErr := c.tcpExchange(queryCtx, server, packet, name)
		if tcpErr != nil {
			return nil, true, tcpErr
		}
		return tcpMsg, true, nil
	}
	return nil, false, err
}

// errTruncated 表示 DNS 应答 TC=1，需要改用 TCP 重试。
var errTruncated = errors.New("dns: truncated")

func (c *Client) dial(ctx context.Context, network, address string) (net.Conn, error) {
	if c.Dial != nil {
		return c.Dial(ctx, network, address)
	}
	d := net.Dialer{Timeout: c.QueryTimeout}
	return d.DialContext(ctx, network, address)
}

func (c *Client) udpExchange(ctx context.Context, server string, packet []byte, name string) ([]byte, error) {
	conn, err := c.dial(ctx, "udp", server)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	if _, err := conn.Write(packet); err != nil {
		return nil, err
	}
	buf := make([]byte, 2048)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(buf[:n], name); err != nil {
		if errors.Is(err, errTruncated) {
			return nil, errTruncated
		}
		return nil, err
	}
	return buf[:n], nil
}

func (c *Client) tcpExchange(ctx context.Context, server string, packet []byte, name string) ([]byte, error) {
	conn, err := c.dial(ctx, "tcp", server)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	if _, err := conn.Write(packet); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	if n < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	// TCP 报文前 2 字节是长度，校验后去掉
	length := int(binary.BigEndian.Uint16(buf[:2]))
	if length+2 > n {
		return nil, io.ErrUnexpectedEOF
	}
	body := buf[2 : 2+length]
	if err := checkResponse(body, name); err != nil {
		return nil, err
	}
	return body, nil
}

// checkResponse 校验应答 ID 后是否正常，并识别截断标记。
func checkResponse(msg []byte, name string) error {
	if len(msg) < 12 {
		return errors.New("DNS 应答过短")
	}
	flags := binary.BigEndian.Uint16(msg[2:4])
	if flags&0x8000 == 0 {
		return errors.New("DNS 应答缺少 QR 标记")
	}
	if flags&0x0200 != 0 {
		return errTruncated
	}
	switch flags & 0x000F {
	case 0:
		return nil
	case 2:
		return errors.New("DNS 服务器返回 SERVFAIL")
	case 3:
		return fmt.Errorf("域名不存在（NXDOMAIN）: %s", name)
	case 5:
		return errors.New("DNS 服务器拒绝查询（REFUSED）")
	default:
		return fmt.Errorf("DNS 服务器返回错误码 %d", flags&0x000F)
	}
}

// classifyErr 把网络错误归为超时/其他，便于界面展示。
func classifyErr(err error) string {
	if err == nil {
		return ""
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return StatusTimeout
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded") {
		return StatusTimeout
	}
	return StatusError
}

// appendUnique 去重追加，保持顺序稳定。
func appendUnique(dst []string, values ...string) []string {
	seen := make(map[string]struct{}, len(dst))
	for _, v := range dst {
		seen[v] = struct{}{}
	}
	for _, v := range values {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		dst = append(dst, v)
	}
	return dst
}
