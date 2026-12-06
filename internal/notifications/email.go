// Package notifications sends transactional email.
package notifications

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/config"
)

// Mailer sends magic links over SMTP.
type Mailer struct {
	cfg *config.Config
}

// NewMailer creates a mailer. An empty SMTP host disables sending.
func NewMailer(cfg *config.Config) *Mailer { return &Mailer{cfg: cfg} }

// Send delivers the login link. It satisfies auth's sender signature.
func (m *Mailer) Send(_ context.Context, to, link string) error {
	if m.cfg.SMTP.Host == "" {
		return fmt.Errorf("smtp is not configured")
	}
	from := m.cfg.SMTP.From
	subject := "Sign in to Relay"
	body := "Open this link to sign in to Relay:\r\n\r\n" + link + "\r\n\r\n" +
		"The link expires in 15 minutes. If you did not request it, ignore this email.\r\n"
	msg := strings.Join([]string{
		"From: " + from,
		"To: " + to,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"Date: " + time.Now().UTC().Format(time.RFC1123Z),
		"",
		body,
	}, "\r\n")

	addr := net.JoinHostPort(m.cfg.SMTP.Host, fmt.Sprintf("%d", m.cfg.SMTP.Port))
	var auth smtp.Auth
	if m.cfg.SMTP.Username != "" {
		auth = smtp.PlainAuth("", m.cfg.SMTP.Username, m.cfg.SMTP.Password, m.cfg.SMTP.Host)
	}
	if m.cfg.SMTP.Port == 465 {
		return sendImplicitTLS(addr, m.cfg.SMTP.Host, auth, from, to, []byte(msg))
	}
	return smtp.SendMail(addr, auth, from, []string{to}, []byte(msg))
}

func sendImplicitTLS(addr, host string, auth smtp.Auth, from, to string, msg []byte) error {
	conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if auth != nil {
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
