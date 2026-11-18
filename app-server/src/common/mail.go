// Mail: sends 2FA codes.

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

// MailSender sends one plain-text message.
type MailSender interface {
	Send(ctx context.Context, to, subject, body string) error
}

// MailToLog writes each message to the app server's log instead of sending it:
// an app server with no SMTP_HOST, where a 2FA code is read off the terminal.
// Whoever reads that log holds every code.
type MailToLog struct{ Logger *slog.Logger }

func (l MailToLog) Send(_ context.Context, to, subject, body string) error {
	l.Logger.Info("mail", "to", to, "subject", subject, "body", body)
	return nil
}

// SMTP sends through one server, from one address, named ViewScale so an
// inbox shows that rather than the address's local part.
type SMTP struct {
	Host           string
	Port           int
	User, Password string
	From           string
}

// tlsPort is the port that is TLS from the start. Any other is STARTTLS when
// the server offers it.
const tlsPort = 465

// Send hands the message over within twenty seconds.
func (s *SMTP) Send(ctx context.Context, to, subject, body string) error {
	if strings.ContainsAny(to, "\r\n") {
		return fmt.Errorf("an address with a line break")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	host := s.Host
	addr := net.JoinHostPort(host, strconv.Itoa(s.Port))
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
