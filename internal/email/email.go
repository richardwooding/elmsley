// Package email delivers the messages Patter scripts send with email.send:
// over SMTP, which every mail provider offers as a relay, or to a log when
// the workspace has no email section.
package email

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/stdlib"
)

// TLS modes.
const (
	StartTLS = "starttls" // upgrade a plain connection; port 587
	Implicit = "implicit" // TLS from the start; port 465
	NoTLS    = "none"     // plain text; only for a relay on this machine
)

// SMTP sends mail through an SMTP server.
type SMTP struct {
	From     string // the sender of every message, e.g. "Refunds <refunds@example.com>"
	Host     string
	Port     int    // default 587, or 465 with Implicit
	Username string // optional; then Password is required
	Password string
	TLS      string        // StartTLS (the default), Implicit or NoTLS
	Timeout  time.Duration // for the whole conversation; default 30s

	RootCAs *x509.CertPool // for tests; nil means the system's
	now     func() time.Time
}

// Address returns host:port.
func (s *SMTP) Address() string {
	port := s.Port
	if port == 0 {
		port = 587
		if s.TLS == Implicit {
			port = 465
		}
	}
	return net.JoinHostPort(s.Host, strconv.Itoa(port))
}

// Send delivers m.
func (s *SMTP) Send(ctx context.Context, m stdlib.Message) error {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return fmt.Errorf("the workspace's email from address %q is not valid", s.From)
	}
	data, err := s.compose(from, m)
	if err != nil {
		return err
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := s.deliver(ctx, from.Address, append(append([]string(nil), m.To...), m.Cc...), data); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return fmt.Errorf("sending email through %s: %w", s.Address(), err)
	}
	return nil
}

func (s *SMTP) deliver(ctx context.Context, from string, rcpts []string, data []byte) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", s.Address())
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() }) // unblock on cancel
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	tlsConfig := &tls.Config{ServerName: s.Host, RootCAs: s.RootCAs, MinVersion: tls.VersionTLS12}
	if s.TLS == Implicit {
		conn = tls.Client(conn, tlsConfig)
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return err
	}
	defer c.Close()
	if s.TLS == "" || s.TLS == StartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the server does not offer STARTTLS; set tls: implicit or tls: none")
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if s.Username != "" {
		// PlainAuth refuses to send the password without TLS, except to localhost.
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return reply(err)
		}
	}
	if err := c.Mail(from); err != nil {
		return reply(err)
	}
	for _, r := range rcpts {
		a, err := mail.ParseAddress(r)
		if err != nil {
			return err
		}
		if err := c.Rcpt(a.Address); err != nil {
			return fmt.Errorf("recipient %s: %w", a.Address, reply(err))
		}
	}
	w, err := c.Data()
	if err != nil {
		return reply(err)
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return reply(err)
	}
	return c.Quit()
}

// reply renders an SMTP server's refusal as its code and text, unquoted.
func reply(err error) error {
	var te *textproto.Error
	if errors.As(err, &te) {
		return fmt.Errorf("%d %s", te.Code, te.Msg)
	}
	return err
}

// compose writes the message: headers, then the body as quoted-printable
// UTF-8 text. Its lines end in \n; the SMTP client turns them into \r\n.
func (s *SMTP) compose(from *mail.Address, m stdlib.Message) ([]byte, error) {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	id := make([]byte, 12)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	domain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]

	var b bytes.Buffer
	header := func(k, v string) { fmt.Fprintf(&b, "%s: %s\n", k, v) }
	header("From", from.String())
	header("To", strings.Join(m.To, ", "))
	if len(m.Cc) > 0 {
		header("Cc", strings.Join(m.Cc, ", "))
	}
	if m.ReplyTo != "" {
		header("Reply-To", m.ReplyTo)
	}
	header("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	header("Date", now().Format(time.RFC1123Z))
	header("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\n")
	qp := quotedprintable.NewWriter(&b)
	if _, err := io.WriteString(qp, strings.ReplaceAll(m.Body, "\r\n", "\n")); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Log writes messages to W instead of sending them, for running without
// an email section in the workspace.
type Log struct {
	W  io.Writer
	mu sync.Mutex
}

// Send writes m.
func (l *Log) Send(_ context.Context, m stdlib.Message) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	to := strings.Join(append(append([]string(nil), m.To...), m.Cc...), ", ")
	body := strings.ReplaceAll(strings.TrimRight(m.Body, "\n"), "\n", "\n  ")
	_, err := fmt.Fprintf(l.W, "email (not sent) to %s: %s\n  %s\n", to, m.Subject, body)
	return err
}
