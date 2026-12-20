package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
)

func sign(key []byte, path string, exp int64, user string) string {
	msg := fmt.Sprintf("%s:%d", path, exp)
	if user != "" {
		msg = fmt.Sprintf("%s:%d:%s", path, exp, user)
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

func TestVerify(t *testing.T) {
	key := []byte("test-signing-key")
	s := New(nil, key, map[string]bool{"u1": true}, false)
	path, exp, user := "abcdef0123/0", int64(1800000000), "u1"
	good := sign(key, path, exp, user)

	if !s.verify(path, exp, user, good) {
		t.Fatal("valid signature rejected")
	}
	if s.verify(path, exp, user, good[:len(good)-2]+"ff") {
		t.Error("tampered signature accepted")
	}
	if s.verify(path, exp, "u2", good) {
		t.Error("signature accepted for wrong user")
	}
	if s.verify("abcdef0123/1", exp, user, good) {
		t.Error("signature accepted for wrong path")
	}
	if s.verify(path, exp, user, "nothex!!") {
		t.Error("non-hex signature accepted")
	}
}
