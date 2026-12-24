package model

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"math/big"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/mickael-kerjean/filestash/server/common"
)

const (
	testMailUser      = "placeholder-mailbox-user"
	testMailPassword  = "placeholder-mailbox-password"
	testMailFrom      = "noreply@example.com"
	testShareReceiver = "allowed@example.com"
)

func TestShareProofEmailMailTransport(t *testing.T) {
	trusted := newTestCertificate(t, nil, []net.IP{net.ParseIP("127.0.0.1")})
	otherHost := newTestCertificate(t, []string{"mail.example.com"}, nil)
	selfSigned := newTestCertificate(t, []string{"mail.example.com"}, []net.IP{net.ParseIP("127.0.0.1")})

	roots := x509.NewCertPool()
	roots.AddCert(trusted.Leaf)
	roots.AddCert(otherHost.Leaf)
	mailRootCAs = roots
	t.Cleanup(func() { mailRootCAs = nil })

	for _, tc := range []struct {
		name      string
		cert      tls.Certificate
		startTLS  bool
		authMech  string
		delivered bool
	}{
		{name: "verified certificate", cert: trusted, startTLS: true, authMech: "PLAIN", delivered: true},
		{name: "verified certificate with LOGIN", cert: trusted, startTLS: true, authMech: "LOGIN", delivered: true},
		{name: "untrusted certificate", cert: selfSigned, startTLS: true, authMech: "PLAIN"},
		{name: "certificate for another host", cert: otherHost, startTLS: true, authMech: "PLAIN"},
		{name: "STARTTLS not offered", startTLS: false, authMech: "PLAIN"},
		{name: "STARTTLS not offered with LOGIN", startTLS: false, authMech: "LOGIN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := startTestSMTPServer(t, tc.cert, tc.startTLS, tc.authMech)
			share := setupEmailShare(t, srv.addr)

			_, err := ShareProofVerifier(share, Proof{Key: "email", Value: testShareReceiver})
			codes := verificationCodes(t)
			if len(codes) != 1 {
				t.Fatalf("expected one verification code, got %d", len(codes))
			}
			gotPassword := srv.received(testMailPassword)
			gotCode := srv.received(codes[0])

			if tc.delivered {
				if err != nil || !gotPassword || !gotCode {
					t.Fatalf("delivery failed: err=%v password=%v code=%v", err, gotPassword, gotCode)
				}
				return
			}
			if err == nil {
				t.Fatal("expected the email to be refused")
			}
			if gotPassword || gotCode {
				t.Fatalf("mail server received password=%v code=%v", gotPassword, gotCode)
			}
			if _, err := ShareProofVerifier(share, Proof{Key: "code", Value: codes[0]}); err != nil {
				t.Fatalf("the generated code should still be valid for the real recipient: %v", err)
			}
		})
	}
}

func setupEmailShare(t *testing.T, mailAddr string) Share {
	t.Helper()
	InitLogger()
	InitConfig()
	host, port, err := net.SplitHostPort(mailAddr)
	if err != nil {
		t.Fatal(err)
	}
	portNum, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	Config.Get("email.server").Set(host)
	Config.Get("email.port").Set(portNum)
	Config.Get("email.username").Set(testMailUser)
	Config.Get("email.password").Set(testMailPassword)
	Config.Get("email.from").Set(testMailFrom)

	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "share.sql")+"?_fk=true")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range []string{
		`CREATE TABLE Location(backend VARCHAR(16), path VARCHAR(512), CONSTRAINT pk_location PRIMARY KEY(backend, path))`,
		`CREATE TABLE Share(id VARCHAR(64) PRIMARY KEY, related_backend VARCHAR(16), related_path VARCHAR(512), params JSON, auth VARCHAR(4093) NOT NULL, FOREIGN KEY (related_backend, related_path) REFERENCES Location(backend, path) ON UPDATE CASCADE ON DELETE CASCADE)`,
		`CREATE TABLE Verification(key VARCHAR(512), code VARCHAR(4), expire DATETIME DEFAULT (datetime('now', '+10 minutes')))`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	DB = db

	users := testShareReceiver
	share := Share{Id: "sharemail", Backend: "local", Path: "/shared", Auth: "session", Users: &users, CanRead: true}
	if err := ShareUpsert(&share); err != nil {
		t.Fatal(err)
	}
	return share
}

func verificationCodes(t *testing.T) []string {
	t.Helper()
	rows, err := DB.Query(`SELECT code FROM Verification`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var codes []string
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			t.Fatal(err)
		}
		codes = append(codes, code)
	}
	return codes
}

func newTestCertificate(t *testing.T, dnsNames []string, ips []net.IP) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "filestash test mail"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

type testSMTPServer struct {
	addr string
	mu   sync.Mutex
	log  []string
}

func (s *testSMTPServer) record(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, line)
	if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(line)); err == nil {
		s.log = append(s.log, string(decoded))
	}
	for _, field := range strings.Fields(line) {
		if decoded, err := base64.StdEncoding.DecodeString(field); err == nil {
			s.log = append(s.log, string(decoded))
		}
	}
}

func (s *testSMTPServer) received(secret string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range s.log {
		if strings.Contains(line, secret) {
			return true
		}
	}
	return false
}

func startTestSMTPServer(t *testing.T, cert tls.Certificate, startTLS bool, authMech string) *testSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv := &testSMTPServer{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(conn, cert, startTLS, authMech)
		}
	}()
	return srv
}

func (s *testSMTPServer) serve(conn net.Conn, cert tls.Certificate, startTLS bool, authMech string) {
	defer func() { conn.Close() }()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)
	reply := func(msg string) { conn.Write([]byte(msg + "\r\n")) }
	readLine := func() (string, bool) {
		line, err := r.ReadString('\n')
		if err != nil {
			return "", false
		}
		line = strings.TrimRight(line, "\r\n")
		s.record(line)
		return line, true
	}

	reply("220 mail.test ESMTP")
	for {
		line, ok := readLine()
		if !ok {
			return
		}
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			if startTLS {
				reply("250-mail.test")
				reply("250-STARTTLS")
			} else {
				reply("250-mail.test")
			}
			reply("250 AUTH " + authMech)
		case cmd == "STARTTLS" && startTLS:
			reply("220 ready")
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			r = bufio.NewReader(conn)
		case strings.HasPrefix(cmd, "AUTH LOGIN"):
			reply("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
			if _, ok := readLine(); !ok {
				return
			}
			reply("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
			if _, ok := readLine(); !ok {
				return
			}
			reply("235 ok")
		case strings.HasPrefix(cmd, "AUTH"):
			reply("235 ok")
		case cmd == "DATA":
			reply("354 go ahead")
			for {
				dataLine, ok := readLine()
				if !ok {
					return
				}
				if dataLine == "." {
					break
				}
			}
			reply("250 ok")
		case cmd == "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}
