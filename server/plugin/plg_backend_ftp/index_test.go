package plg_backend_ftp

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/mickael-kerjean/filestash/server/common"
)

const (
	testUser     = "placeholder-user"
	testPassword = "placeholder-password"
	testFileName = "hello.txt"
	testFileBody = "hello world"
)

type serverMode int

const (
	modePlain serverMode = iota
	modeImplicitTLS
	modeExplicitTLS
)

// testServer is a minimal FTP server speaking the subset of commands goftp uses
// to log in, list a directory and retrieve a file.
type testServer struct {
	mode     serverMode
	addr     string
	tls      *tls.Config
	dataTLS  *tls.Config
	cert     tls.Certificate
	mu       sync.Mutex
	password bool
}

func newTestServer(t *testing.T, mode serverMode) *testServer {
	t.Helper()
	cert := selfSignedCert(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &testServer{
		mode: mode,
		addr: ln.Addr().String(),
		cert: cert,
		tls:  &tls.Config{Certificates: []tls.Certificate{cert}},
	}
	s.dataTLS = s.tls
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *testServer) fingerprint() string {
	sum := sha256.Sum256(s.cert.Certificate[0])
	return hex.EncodeToString(sum[:])
}

func (s *testServer) receivedPassword() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.password
}

func (s *testServer) serve(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))

	// implicit TLS clients send a ClientHello right away while plain and
	// explicit TLS clients wait for the banner
	conn.SetReadDeadline(time.Now().Add(time.Second))
	first := make([]byte, 1)
	n, _ := conn.Read(first)
	conn.SetReadDeadline(time.Time{})
	var c net.Conn = conn
	if n == 1 {
		c = &prefixConn{Conn: conn, rest: first}
	}
	if n == 1 && first[0] == 0x16 {
		if s.mode != modeImplicitTLS {
			return
		}
		tlsConn := tls.Server(c, s.tls)
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		s.session(tlsConn, true)
		return
	}
	s.session(c, false)
}

func (s *testServer) session(conn net.Conn, secure bool) {
	reader := bufio.NewReader(conn)
	reply(conn, "220 ready")
	var dataConn chan net.Conn
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch strings.ToUpper(verb) {
		case "AUTH":
			if s.mode != modeExplicitTLS {
				reply(conn, "502 not supported")
				continue
			}
			reply(conn, "234 AUTH TLS successful")
			tlsConn := tls.Server(conn, s.tls)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn, reader, secure = tlsConn, bufio.NewReader(tlsConn), true
		case "USER":
			reply(conn, "331 password required")
		case "PASS":
			if arg == testPassword {
				s.mu.Lock()
				s.password = true
				s.mu.Unlock()
			}
			reply(conn, "230 logged in")
		case "PBSZ", "PROT", "TYPE", "NOOP":
			reply(conn, "200 ok")
		case "FEAT":
			reply(conn, "500 unknown")
		case "PWD":
			reply(conn, "257 \"/\" is current directory")
		case "EPSV":
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				reply(conn, "425 cannot open data connection")
				continue
			}
			dataConn = make(chan net.Conn, 1)
			go s.acceptData(ln, secure, dataConn)
			reply(conn, "229 Entering Extended Passive Mode (|||%d|)", ln.Addr().(*net.TCPAddr).Port)
		case "MLSD", "RETR":
			reply(conn, "150 opening data connection")
			dc := <-dataConn
			if dc == nil {
				reply(conn, "425 data connection failed")
				continue
			}
			if strings.ToUpper(verb) == "RETR" {
				io.WriteString(dc, testFileBody)
			} else {
				io.WriteString(dc, mlstFacts()+"\r\n")
			}
			dc.Close()
			reply(conn, "226 transfer complete")
		case "MLST":
			reply(conn, "250-Listing")
			reply(conn, " "+mlstFacts())
			reply(conn, "250 End")
		default:
			reply(conn, "502 not implemented")
		}
	}
}

func (s *testServer) acceptData(ln net.Listener, secure bool, ready chan net.Conn) {
	defer ln.Close()
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	conn, err := ln.Accept()
	if err != nil {
		ready <- nil
		return
	}
	if secure {
		tlsConn := tls.Server(conn, s.dataTLS)
		if err := tlsConn.Handshake(); err != nil {
			conn.Close()
			ready <- nil
			return
		}
		conn = tlsConn
	}
	ready <- conn
}

func mlstFacts() string {
	return fmt.Sprintf("type=file;size=%d;modify=20200101120000;unix.mode=0644; %s", len(testFileBody), testFileName)
}

func reply(conn net.Conn, format string, args ...interface{}) {
	fmt.Fprintf(conn, format+"\r\n", args...)
}

type prefixConn struct {
	net.Conn
	rest []byte
}

func (c *prefixConn) Read(p []byte) (int, error) {
	if len(c.rest) > 0 {
		n := copy(p, c.rest)
		c.rest = c.rest[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func login(t *testing.T, s *testServer, scheme string, extra map[string]string) (IBackend, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	host, port, _ := net.SplitHostPort(s.addr)
	params := map[string]string{
		"type":     "ftp",
		"hostname": scheme + host,
		"port":     port,
		"username": testUser,
		"password": testPassword,
		"path":     "/" + t.Name(),
	}
	for k, v := range extra {
		params[k] = v
	}
	b, err := Ftp{}.Init(params, &App{Context: ctx})
	if err == nil {
		t.Cleanup(func() { b.(*Ftp).Close() })
	}
	return b, err
}

func readFile(t *testing.T, b IBackend) (string, error) {
	t.Helper()
	reader, err := b.Cat("/" + testFileName)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	return string(body), err
}

func TestInitRejectsUnverifiedServer(t *testing.T) {
	cases := []struct {
		name        string
		mode        serverMode
		scheme      string
		fingerprint string
	}{
		{"plain server without scheme", modePlain, "", ""},
		{"plain server with ftps scheme", modePlain, "ftps://", ""},
		{"implicit tls with self signed cert", modeImplicitTLS, "", ""},
		{"implicit tls with self signed cert and ftps scheme", modeImplicitTLS, "ftps://", ""},
		{"explicit tls with self signed cert", modeExplicitTLS, "", ""},
		{"explicit tls with self signed cert and ftps scheme", modeExplicitTLS, "ftps://", ""},
		{"implicit tls with mismatched fingerprint", modeImplicitTLS, "", strings.Repeat("ab", sha256.Size)},
		{"explicit tls with mismatched fingerprint", modeExplicitTLS, "", strings.Repeat("ab", sha256.Size)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t, tc.mode)
			_, err := login(t, s, tc.scheme, map[string]string{"fingerprint": tc.fingerprint})
			if err == nil {
				t.Fatal("expected the connection to be refused")
			}
			if s.receivedPassword() {
				t.Fatal("password was sent to a server that was not verified")
			}
		})
	}
}

func TestInitRejectsInvalidFingerprint(t *testing.T) {
	s := newTestServer(t, modeExplicitTLS)
	if _, err := login(t, s, "", map[string]string{"fingerprint": "not-a-digest"}); err == nil {
		t.Fatal("expected an invalid fingerprint to be rejected")
	}
	if s.receivedPassword() {
		t.Fatal("password was sent despite an invalid fingerprint")
	}
}

func TestInitWithPinnedCertificate(t *testing.T) {
	for _, mode := range []serverMode{modeImplicitTLS, modeExplicitTLS} {
		t.Run(fmt.Sprintf("mode=%d", mode), func(t *testing.T) {
			s := newTestServer(t, mode)
			b, err := login(t, s, "ftps://", map[string]string{"fingerprint": s.fingerprint()})
			if err != nil {
				t.Fatalf("init: %v", err)
			}
			body, err := readFile(t, b)
			if err != nil || body != testFileBody {
				t.Fatalf("cat: body=%q err=%v", body, err)
			}
		})
	}
}

func TestInitRejectsDataConnectionWithOtherCertificate(t *testing.T) {
	s := newTestServer(t, modeExplicitTLS)
	s.dataTLS = &tls.Config{Certificates: []tls.Certificate{selfSignedCert(t)}}
	b, err := login(t, s, "", map[string]string{"fingerprint": s.fingerprint()})
	if err != nil {
		return
	}
	if body, err := readFile(t, b); err == nil && body == testFileBody {
		t.Fatal("file was read over a data connection with an unpinned certificate")
	}
}

func TestInitPlainFTPWhenExplicitlyRequested(t *testing.T) {
	s := newTestServer(t, modePlain)
	b, err := login(t, s, "ftp://", nil)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	body, err := readFile(t, b)
	if err != nil || body != testFileBody {
		t.Fatalf("cat: body=%q err=%v", body, err)
	}
}
