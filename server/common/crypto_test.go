package common

import (
	"bytes"
	"encoding/base64"
	"sync"
	"testing"
)

const testSessionKey = "0123456789abcdef"

func TestNonceGeneratorReturnsIndependentNonces(t *testing.T) {
	first := GCMNonce.Next()
	issued := append([]byte(nil), first...)
	second := GCMNonce.Next()

	if len(first) != 12 || len(second) != 12 {
		t.Fatalf("unexpected nonce sizes %d and %d", len(first), len(second))
	}
	if !bytes.Equal(first, issued) {
		t.Fatal("nonce changed after it was returned")
	}
	if bytes.Equal(first, second) {
		t.Fatal("two successive nonces are identical")
	}
}

func TestEncryptStringConcurrentSealsUseUniqueNonces(t *testing.T) {
	const (
		workers   = 256
		perWorker = 20
	)
	plain := `{"type":"sftp","username":"user","password":"placeholder"}`
	sealed := make([]string, workers*perWorker)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			for j := 0; j < perWorker; j++ {
				s, err := EncryptString(testSessionKey, plain)
				if err != nil {
					t.Errorf("EncryptString: %v", err)
					return
				}
				sealed[w*perWorker+j] = s
			}
		}(w)
	}
	close(start)
	wg.Wait()
	if t.Failed() {
		return
	}

	seen := make(map[string]int, len(sealed))
	for i, s := range sealed {
		raw, err := base64.URLEncoding.DecodeString(s)
		if err != nil {
			t.Fatalf("decode seal %d: %v", i, err)
		}
		if len(raw) < 12+16 {
			t.Fatalf("seal %d is too short", i)
		}
		nonce := string(raw[:12])
		if j, ok := seen[nonce]; ok {
			t.Fatalf("seals %d and %d share nonce %x", j, i, raw[:12])
		}
		seen[nonce] = i

		opened, err := DecryptString(testSessionKey, s)
		if err != nil {
			t.Fatalf("decrypt seal %d: %v", i, err)
		}
		if opened != plain {
			t.Fatalf("seal %d round-tripped to %q", i, opened)
		}
	}
}
