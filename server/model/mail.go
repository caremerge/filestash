package model

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/gomail.v2"
)

var errMailNotEncrypted = errors.New("mail server connection is not encrypted")

// mailRootCAs overrides the system trust store when non nil.
var mailRootCAs *x509.CertPool

// sendMail refuses to authenticate or transmit anything until the connection
// is encrypted with a certificate that the system trust store accepts for
// host. Port 465 uses implicit TLS, any other port must offer STARTTLS.
// Operators with a private CA can install it in the system store or point
// SSL_CERT_FILE / SSL_CERT_DIR at it.
func sendMail(host string, port int, username string, password string, m *gomail.Message) error {
	tlsConfig := &tls.Config{ServerName: host, RootCAs: mailRootCAs, MinVersion: tls.VersionTLS12}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 10*time.Second)
	if err != nil {
		return err
	}
	if port == 465 {
		conn = tls.Client(conn, tlsConfig)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()

	if port != 465 {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errMailNotEncrypted
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if _, ok := c.TLSConnectionState(); !ok {
		return errMailNotEncrypted
	}

	if username != "" {
		if ok, mechanisms := c.Extension("AUTH"); ok {
			var auth smtp.Auth
			switch {
			case strings.Contains(mechanisms, "CRAM-MD5"):
				auth = smtp.CRAMMD5Auth(username, password)
			case strings.Contains(mechanisms, "LOGIN") && !strings.Contains(mechanisms, "PLAIN"):
				auth = &loginAuth{username: username, password: password}
			default:
				auth = smtp.PlainAuth("", username, password, host)
			}
			if err := c.Auth(auth); err != nil {
				return err
			}
		}
	}

	err = gomail.Send(gomail.SendFunc(func(from string, to []string, msg io.WriterTo) error {
		if err := c.Mail(from); err != nil {
			return err
		}
		for _, addr := range to {
			if err := c.Rcpt(addr); err != nil {
				return err
			}
		}
		w, err := c.Data()
		if err != nil {
			return err
		}
		if _, err := msg.WriteTo(w); err != nil {
			w.Close()
			return err
		}
		return w.Close()
	}), m)
	if err != nil {
		return err
	}
	return c.Quit()
}

type loginAuth struct {
	username string
	password string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errMailNotEncrypted
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch {
	case bytes.Equal(fromServer, []byte("Username:")):
		return []byte(a.username), nil
	case bytes.Equal(fromServer, []byte("Password:")):
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected server challenge: %s", fromServer)
	}
}
