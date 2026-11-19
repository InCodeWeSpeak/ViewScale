// Mail: sends 2FA codes, and the test message, through the mail setting.

package common

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// MailSender sends one plain-text message through the mail setting it is
// handed, its password open.
type MailSender interface {
	Send(ctx context.Context, through MailSetting, to, subject, body string) error
}

// Mail sends over SMTP, and with no host writes each message to the app
// server's log instead, where a 2FA code is read off the terminal. Whoever
// reads that log holds every code.
type Mail struct{ Logger *slog.Logger }

// MailOpened is the mail setting as it stands, its password opened with key,
// for a message about to go.
func MailOpened(ctx context.Context, q Querier, key []byte) (MailSetting, error) {
	st, err := LoadSettings(ctx, q)
	if err != nil {
		return MailSetting{}, err
	}
	m := st.Mail
	if m.Password != "" {
		if m.Password, err = Unseal(key, m.Password); err != nil {
			return MailSetting{}, fmt.Errorf("mail.password: %w", err)
		}
	}
	return m, nil
}

// tlsPort is the port that is TLS from the start. Any other is STARTTLS when
// the server offers it.
const tlsPort = 465

// Send hands the message over within twenty seconds, from s.From, named
// ViewScale so an inbox shows that rather than the address's local part.
func (l Mail) Send(ctx context.Context, s MailSetting, to, subject, body string) error {
	if s.Host == "" {
		l.Logger.Info("mail", "to", to, "subject", subject, "body", body)
		return nil
	}
	if strings.ContainsAny(to, "\r\n") {
		return fmt.Errorf("an address with a line break")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	host := s.Host
	addr := net.JoinHostPort(host, strconv.FormatInt(s.Port, 10))
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if s.Port == tlsPort {
		conn = tls.Client(conn, tlsConfig)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if s.Port != tlsPort {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsConfig); err != nil {
				return err
			}
		}
	}
	// PlainAuth itself refuses to send a password in the clear to anything
	// but this computer.
	if s.User != "" {
		if err := c.Auth(smtp.PlainAuth("", s.User, s.Password, host)); err != nil {
			return err
		}
	}
	if err := c.Mail(s.From); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	msg := "From: " + mime.QEncoding.Encode("utf-8", "ViewScale") + " <" + s.From + ">\r\n" +
		"To: " + to + "\r\n" +
		"Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n" +
		"Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\n" +
		strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
