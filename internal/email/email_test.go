package email

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/stdlib"
)

// fakeServer is enough of an SMTP server to receive one message per
// connection. It records the conversation.
type fakeServer struct {
	ln       net.Listener
	cert     *tls.Certificate // nil: no STARTTLS
	implicit bool

	mu   sync.Mutex
	log  []string // commands received
	data string   // the last message
	auth string   // decoded AUTH PLAIN credentials
}

func newCert(t *testing.T) (*tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

func startServer(t *testing.T, cert *tls.Certificate, implicit bool) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if implicit {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{*cert}})
	}
	f := &fakeServer{ln: ln, cert: cert, implicit: implicit}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeServer) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeServer) serve(conn net.Conn) {
	defer conn.Close()
	r, w := bufio.NewReader(conn), conn
	reply := func(s string) { w.Write([]byte(s + "\r\n")) }
	upgraded := f.implicit
	reply("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		f.mu.Lock()
		f.log = append(f.log, strings.Fields(line + " ")[0])
		f.mu.Unlock()
		cmd := strings.ToUpper(strings.Fields(line + " ")[0])
		switch cmd {
		case "EHLO":
			if f.cert != nil && !upgraded {
				reply("250-fake\r\n250-STARTTLS\r\n250 AUTH PLAIN")
			} else {
				reply("250-fake\r\n250 AUTH PLAIN")
			}
		case "STARTTLS":
			reply("220 go ahead")
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*f.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			conn, r, w, upgraded = tc, bufio.NewReader(tc), tc, true
		case "AUTH":
			creds, _ := base64.StdEncoding.DecodeString(strings.Fields(line)[2])
			f.mu.Lock()
			f.auth = strings.ReplaceAll(string(creds), "\x00", "|")
			f.mu.Unlock()
			reply("235 ok")
		case "MAIL":
			reply("250 ok")
		case "RCPT":
			if strings.Contains(line, "reject@") {
				reply("550 no such user")
			} else {
				reply("250 ok")
			}
		case "DATA":
			reply("354 go on")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.data = b.String()
			f.mu.Unlock()
			reply("250 queued")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

func (f *fakeServer) commands() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, " ")
}

var msg = stdlib.Message{
	To:      []string{`"Ada" <ada@example.com>`},
	Cc:      []string{"<bob@example.com>"},
	ReplyTo: "<help@example.com>",
	Subject: "Refund approved — 12",
	Body:    "Hello Ada,\nYour refund of €12 was approved.\n",
}

func TestSMTPModes(t *testing.T) {
	cert, pool := newCert(t)
	tests := []struct {
		name     string
		cert     *tls.Certificate
		implicit bool
		mode     string
		user     string
		want     string
	}{
		{"starttls with auth", cert, false, StartTLS, "user", "EHLO STARTTLS EHLO AUTH MAIL RCPT RCPT DATA QUIT"},
		{"implicit tls", cert, true, Implicit, "", "EHLO MAIL RCPT RCPT DATA QUIT"},
		{"plain local relay", nil, false, NoTLS, "", "EHLO MAIL RCPT RCPT DATA QUIT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := startServer(t, tt.cert, tt.implicit)
			s := &SMTP{From: "Refunds <refunds@example.com>", Host: "127.0.0.1", Port: f.port(), TLS: tt.mode,
				Username: tt.user, Password: "secret", RootCAs: pool, Timeout: 5 * time.Second}
			if err := s.Send(context.Background(), msg); err != nil {
				t.Fatal(err)
			}
			if got := f.commands(); got != tt.want {
				t.Errorf("commands = %s\nwant       %s", got, tt.want)
			}
			if tt.user != "" && f.auth != "|user|secret" {
				t.Errorf("auth = %q", f.auth)
			}
		})
	}
}

func TestSMTPMessage(t *testing.T) {
	f := startServer(t, nil, false)
	s := &SMTP{From: "Refunds <refunds@example.com>", Host: "127.0.0.1", Port: f.port(), TLS: NoTLS,
		now: func() time.Time { return time.Date(2026, 11, 28, 9, 30, 0, 0, time.UTC) }}
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	data := f.data
	f.mu.Unlock()
	// The Message-ID is random.
	lines := strings.Split(data, "\r\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "Message-ID: <") && strings.HasSuffix(l, "@example.com>") {
			lines[i] = "Message-ID: <…@example.com>"
		}
	}
	want := strings.Join([]string{
		`From: "Refunds" <refunds@example.com>`,
		`To: "Ada" <ada@example.com>`,
		`Cc: <bob@example.com>`,
		`Reply-To: <help@example.com>`,
		`Subject: =?utf-8?q?Refund_approved_=E2=80=94_12?=`,
		`Date: Sat, 28 Nov 2026 09:30:00 +0000`,
		`Message-ID: <…@example.com>`,
		`MIME-Version: 1.0`,
		`Content-Type: text/plain; charset=utf-8`,
		`Content-Transfer-Encoding: quoted-printable`,
		``,
		`Hello Ada,`,
		`Your refund of =E2=82=AC12 was approved.`,
		``,
	}, "\r\n")
	if got := strings.Join(lines, "\r\n"); got != want {
		t.Errorf("message:\n%s\nwant:\n%s", got, want)
	}
}

func TestSMTPErrors(t *testing.T) {
	plain := startServer(t, nil, false)
	addr := "127.0.0.1:" + strconv.Itoa(plain.port())
	tests := []struct {
		name string
		s    *SMTP
		m    stdlib.Message
		want string
	}{
		{"no starttls offered", &SMTP{From: "a@example.com", Host: "127.0.0.1", Port: plain.port()}, msg,
			"sending email through " + addr + ": the server does not offer STARTTLS; set tls: implicit or tls: none"},
		{"rejected recipient", &SMTP{From: "a@example.com", Host: "127.0.0.1", Port: plain.port(), TLS: NoTLS},
			stdlib.Message{To: []string{"<reject@example.com>"}, Subject: "s"},
			"sending email through " + addr + ": recipient reject@example.com: 550 no such user"},
		{"bad from", &SMTP{From: "nobody", Host: "127.0.0.1", Port: plain.port(), TLS: NoTLS}, msg,
			`the workspace's email from address "nobody" is not valid`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.s.Send(context.Background(), tt.m)
			if err == nil || err.Error() != tt.want {
				t.Errorf("got  %v\nwant %s", err, tt.want)
			}
		})
	}
}

func TestSMTPCancel(t *testing.T) {
	// A server that accepts but never speaks.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	s := &SMTP{From: "a@example.com", Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, TLS: NoTLS}
	start := time.Now()
	err = s.Send(ctx, msg)
	if err == nil || !strings.HasSuffix(err.Error(), "context canceled") || time.Since(start) > 5*time.Second {
		t.Errorf("err = %v after %v", err, time.Since(start))
	}
}

func TestAddress(t *testing.T) {
	for _, tt := range []struct {
		s    SMTP
		want string
	}{
		{SMTP{Host: "smtp.example.com"}, "smtp.example.com:587"},
		{SMTP{Host: "smtp.example.com", TLS: Implicit}, "smtp.example.com:465"},
		{SMTP{Host: "localhost", Port: 1025, TLS: NoTLS}, "localhost:1025"},
	} {
		if got := tt.s.Address(); got != tt.want {
			t.Errorf("%+v: got %s", tt.s, got)
		}
	}
}

func TestLog(t *testing.T) {
	var b bytes.Buffer
	l := &Log{W: &b}
	if err := l.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	want := "email (not sent) to \"Ada\" <ada@example.com>, <bob@example.com>: Refund approved — 12\n  Hello Ada,\n  Your refund of €12 was approved.\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}
