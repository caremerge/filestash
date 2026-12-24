package plg_backend_sftp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	. "github.com/mickael-kerjean/filestash/server/common"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const testPassword = "placeholder-password"

type testServer struct {
	host   string
	port   string
	hostPK ssh.PublicKey

	mu         sync.Mutex
	authSeen   bool
	sftpOpened bool
}

func (s *testServer) seen() (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authSeen, s.sftpOpened
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func startTestServer(t *testing.T) *testServer {
	t.Helper()
	hostSigner := newSigner(t)
	srv := &testServer{hostPK: hostSigner.PublicKey()}
	markAuth := func() {
		srv.mu.Lock()
		srv.authSeen = true
		srv.mu.Unlock()
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			markAuth()
			return nil, nil
		},
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			markAuth()
			return nil, nil
		},
	}
	config.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv.host, srv.port, _ = net.SplitHostPort(ln.Addr().String())

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(conn, config)
		}
	}()
	return srv
}

func (s *testServer) serve(conn net.Conn, config *ssh.ServerConfig) {
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go func() {
			for req := range requests {
				var sub struct{ Name string }
				ok := req.Type == "subsystem" && ssh.Unmarshal(req.Payload, &sub) == nil && sub.Name == "sftp"
				if ok {
					s.mu.Lock()
					s.sftpOpened = true
					s.mu.Unlock()
				}
				req.Reply(ok, nil)
			}
		}()
		server, err := sftp.NewServer(channel)
		if err != nil {
			channel.Close()
			continue
		}
		go func() {
			server.Serve()
			server.Close()
		}()
	}
}

func (s *testServer) params(hostkey string) map[string]string {
	return map[string]string{
		"type":     "sftp",
		"hostname": s.host,
		"port":     s.port,
		"username": "sftp-user",
		"password": testPassword,
		"hostkey":  hostkey,
	}
}

func initBackend(t *testing.T, params map[string]string) (IBackend, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return Sftp{}.Init(params, &App{Context: ctx})
}

func assertServerRefused(t *testing.T, srv *testServer, params map[string]string) {
	t.Helper()
	if _, err := initBackend(t, params); err == nil {
		t.Fatal("expected the connection to be refused")
	}
	if auth, sftpOpened := srv.seen(); auth || sftpOpened {
		t.Fatalf("credentials or file traffic reached an unverified server: auth=%v sftp=%v", auth, sftpOpened)
	}
}

func TestInitRefusesServerWithoutHostKey(t *testing.T) {
	for name, hostkey := range map[string]*string{
		"missing":    nil,
		"empty":      ptr(""),
		"whitespace": ptr("   "),
	} {
		t.Run(name, func(t *testing.T) {
			srv := startTestServer(t)
			params := srv.params("")
			if hostkey == nil {
				delete(params, "hostkey")
			} else {
				params["hostkey"] = *hostkey
			}
			assertServerRefused(t, srv, params)
		})
	}
}

func TestInitRefusesServerWithoutHostKeyUsingPrivateKey(t *testing.T) {
	srv := startTestServer(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	params := srv.params("")
	params["password"] = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	assertServerRefused(t, srv, params)
}

func TestInitRefusesServerWithMismatchedHostKey(t *testing.T) {
	srv := startTestServer(t)
	other := newSigner(t).PublicKey()
	for _, hostkey := range []string{ssh.FingerprintSHA256(other), ssh.FingerprintLegacyMD5(other), "SHA256:"} {
		params := srv.params(hostkey)
		params["username"] = "SFTP-User"
		if _, err := initBackend(t, params); err != ErrHostKeyMismatch {
			t.Fatalf("hostkey %q: expected ErrHostKeyMismatch, got %v", hostkey, err)
		}
	}
	if auth, sftpOpened := srv.seen(); auth || sftpOpened {
		t.Fatalf("credentials or file traffic reached an unverified server: auth=%v sftp=%v", auth, sftpOpened)
	}
}

func TestInitWithPinnedHostKey(t *testing.T) {
	for name, fingerprint := range map[string]func(ssh.PublicKey) string{
		"sha256": ssh.FingerprintSHA256,
		"md5":    ssh.FingerprintLegacyMD5,
	} {
		t.Run(name, func(t *testing.T) {
			srv := startTestServer(t)
			backend, err := initBackend(t, srv.params(fingerprint(srv.hostPK)))
			if err != nil {
				t.Fatalf("pinned host key was refused: %v", err)
			}
			defer backend.(*Sftp).Close()

			path := filepath.Join(t.TempDir(), "upload.txt")
			content := []byte("hello")
			if err := backend.Save(path, bytes.NewReader(content)); err != nil {
				t.Fatalf("save: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, content) {
				t.Fatalf("uploaded content mismatch: %q, %v", got, err)
			}
		})
	}
}

func TestLoginFormRequiresHostKey(t *testing.T) {
	for _, el := range (Sftp{}).LoginForm().Elmnts {
		if el.Name == "hostkey" {
			if !el.Required || el.Id != "" {
				t.Fatalf("hostkey must be a required field outside the advanced section: %+v", el)
			}
			return
		}
	}
	t.Fatal("sftp login form is missing the hostkey field")
}

func ptr(s string) *string { return &s }
