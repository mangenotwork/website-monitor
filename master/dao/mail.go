package dao

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"website-monitor/master/entity"

	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/mail"
	"github.com/mangenotwork/common/utils"
)

// MailEr 邮件配置与发送接口。
type MailEr interface {
	// SetMail 设置邮件
	SetMail(data *entity.Mail) error

	// GetMail 获取邮件
	GetMail() (*entity.Mail, error)

	// IsMail 是否配置邮件
	IsMail() bool

	// Send 异步发送邮件（报警用），不阻塞调用方
	Send(title, body string)

	// SendSync 同步发送邮件并返回错误（测试接口用）
	SendSync(title, body string) error

	// Check 检查实例数据
	Check(data *entity.Mail) error
}

// NewMail 返回邮件 DAO 实例。
func NewMail() MailEr {
	return new(mailDao)
}

type mailDao struct{}

// 异步邮件队列：SMTP 发送可能耗时数秒，不能阻塞 UDP 上报处理。
const (
	mailQueueSize = 128
	mailWorkers   = 2
)

type mailJob struct {
	title string
	body  string
}

var (
	mailQueue     = make(chan mailJob, mailQueueSize)
	mailStartOnce sync.Once
)

// startMailWorkers 启动固定数量的邮件 worker（只会启动一次）。
func startMailWorkers() {
	mailStartOnce.Do(func() {
		for i := 0; i < mailWorkers; i++ {
			go func() {
				for job := range mailQueue {
					if err := new(mailDao).SendSync(job.title, job.body); err != nil {
						log.Error("异步发送邮件失败: ", err)
					}
				}
			}()
		}
	})
}

// MaskedSecret 是接口回显授权码时使用的占位符；
// 前端原样回传时表示“不修改授权码”。
const MaskedSecret = "********"

// SetMail 保存邮件配置；授权码落库前用 AES-GCM 加密。
func (m *mailDao) SetMail(data *entity.Mail) error {
	if data == nil {
		return errors.New("邮件配置为空")
	}
	if data.AuthCode != "" {
		enc, err := EncryptSecret(data.AuthCode)
		if err != nil {
			return fmt.Errorf("保存授权码失败: %w", err)
		}
		data.AuthCode = enc
	}
	return DB.Set(MailTable, MailConfKeyName, data)
}

// GetMail 读取邮件配置，授权码自动解密（历史明文原样返回）。
func (m *mailDao) GetMail() (*entity.Mail, error) {
	data := &entity.Mail{}
	if err := DB.Get(MailTable, MailConfKeyName, data); err != nil {
		return data, err
	}

	if data.AuthCode != "" {
		if plain, err := DecryptSecret(data.AuthCode); err == nil {
			data.AuthCode = plain
		} else {
			log.Error("解密邮件授权码失败: ", err)
		}
	}
	return data, nil
}

// IsMail 判断邮件通知是否已配置完整。
func (m *mailDao) IsMail() bool {
	data, err := m.GetMail()
	if err != nil {
		log.Error(err)
	}
	return mailConfigReady(data)
}

func mailConfigReady(data *entity.Mail) bool {
	return data != nil && data.Open && data.Host != "" && data.From != "" &&
		data.AuthCode != "" && data.ToList != ""
}

// loadMailConfig 读取并校验配置，返回可直接用于发送的配置。
func (m *mailDao) loadMailConfig() (*entity.Mail, error) {
	data, err := m.GetMail()
	if err != nil {
		return nil, fmt.Errorf("读取邮件配置失败: %w", err)
	}
	if data.Host == "" || data.From == "" || data.AuthCode == "" || data.ToList == "" {
		return nil, errors.New("邮件配置不完整，请先完善 SMTP 配置")
	}
	if !data.Open {
		return nil, errors.New("邮件通知未开启，请先打开开关")
	}
	return data, nil
}

// Send 把邮件放入异步队列；队列满时丢弃并记录，避免阻塞监测链路。
func (m *mailDao) Send(title, body string) {
	// 未配置时直接返回，避免无意义的入队
	if !m.IsMail() {
		return
	}

	startMailWorkers()
	select {
	case mailQueue <- mailJob{title: title, body: body}:
	default:
		log.Error("邮件队列已满，丢弃本次通知: ", title)
	}
}

// SendSync 同步发送邮件，返回配置或发送错误。
func (m *mailDao) SendSync(title, body string) error {
	cfg, err := m.loadMailConfig()
	if err != nil {
		return err
	}
	return sendMailNow(cfg, title, body)
}

func sendMailNow(cfg *entity.Mail, title, body string) error {
	send := mail.NewMail(cfg.Host, cfg.From, cfg.AuthCode, cfg.Port)
	toList := strings.Split(cfg.ToList, ";")

	if err := send.Title(title).HtmlBody(body).SendMore(toList); err != nil {
		return fmt.Errorf("发送失败: %w", err)
	}
	return nil
}

// Check 校验并规范化邮件配置。
func (m *mailDao) Check(data *entity.Mail) error {
	errFormat := "邮件设置参数错误: %s"

	if len(data.From) < 1 {
		return fmt.Errorf(errFormat, "发件人不能为空!")
	}

	if len(data.Host) < 1 {
		return fmt.Errorf(errFormat, "邮件服务器不能为空!")
	}

	if len(data.AuthCode) < 1 {
		return fmt.Errorf(errFormat, "邮件服务授权码不能为空!")
	}

	if len(data.ToList) < 1 {
		return fmt.Errorf(errFormat, "通知收件人不能为空!")
	}

	if data.Port == 0 {
		data.Port = 25
	}

	data.ToList = utils.CleaningStr(data.ToList)
	data.ToList = strings.Replace(data.ToList, "；", ";", -1)

	return nil
}
