package dao

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"website-monitor/master/entity"

	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
)

// certDialer 采集证书专用的拨号器，带超时避免卡住采集流程。
var certDialer = &net.Dialer{Timeout: 10 * time.Second}

// GetCertificateInfo 获取站点 SSL 证书信息。
//
// 用 tls.Dial 直接读证书，而不是 http.Client + VerifyPeerCertificate：
// 后者在证书过期/自签/域名不匹配时链校验先失败，回调根本不会执行，
// 结果恰好拿不到“有问题的证书”，证书监测形同虚设。
//
// InsecureSkipVerify 在这里只用于“允许完成握手并读取证书”，
// 返回结果仅用于展示与到期提醒，不代表我们认可该证书可信。
func GetCertificateInfo(caseUrl string) (*entity.SSLCertificateInfo, bool) {
	caseUrl = urlStr(caseUrl)
	info := &entity.SSLCertificateInfo{
		Url: caseUrl,
	}

	u, err := url.Parse(caseUrl)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return info, false // HTTP 站点没有证书
	}

	port := u.Port()
	if port == "" {
		port = "443"
	}
	addr := net.JoinHostPort(u.Hostname(), port)

	conn, err := tls.DialWithDialer(certDialer, "tcp", addr, &tls.Config{
		InsecureSkipVerify: true,
		ServerName:         u.Hostname(),
		MinVersion:         tls.VersionTLS10,
	})
	if err != nil {
		log.Error("采集证书失败: ", caseUrl, " err=", err)
		return info, false
	}
	defer func() {
		_ = conn.Close()
	}()

	state := conn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return info, false
	}
	cert := state.PeerCertificates[0]

	info.NotBefore = cert.NotBefore.Unix()
	info.NotAfter = cert.NotAfter.Unix()
	info.EffectiveTime = fmt.Sprintf("%s 到 %s", utils.Timestamp2Date(info.NotBefore), utils.Timestamp2Date(info.NotAfter))
	info.DNSName = strings.Join(cert.DNSNames, ";")
	info.OCSPServer = strings.Join(cert.OCSPServer, ";")
	info.CRLDistributionPoints = strings.Join(cert.CRLDistributionPoints, ";")
	info.Issuer = cert.Issuer.String()
	info.IssuingCertificateURL = strings.Join(cert.IssuingCertificateURL, ";")
	info.PublicKeyAlgorithm = cert.PublicKeyAlgorithm.String()
	info.Subject = cert.Subject.String()
	info.Version = strconv.Itoa(cert.Version)
	info.SignatureAlgorithm = cert.SignatureAlgorithm.String()

	return info, true
}
