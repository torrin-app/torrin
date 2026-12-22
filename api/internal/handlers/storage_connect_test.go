package handlers

import (
	"errors"
	"testing"

	"github.com/torrin-app/torrin/shared/rclonerc"
)

func TestIsPrintablePass(t *testing.T) {
	if !isPrintablePass("a0104913418dbff2b1c2ddf93008b3830") {
		t.Error("a revealed plaintext token must count as printable (already-obscured input)")
	}
	if isPrintablePass("K\x02B\x9dW\x00\x1f\xff") {
		t.Error("reveal garbage (raw token) must not count as printable")
	}
	if isPrintablePass("K�2B�W") {
		t.Error("reveal garbage arrives as U+FFFD replacement chars via the rc json layer; must be rejected")
	}
}

func TestStorageAccessMsgSurfacesProviderReason(t *testing.T) {
	err := &rclonerc.Error{Method: "operations/list", Status: 500, Msg: `couldn't list files: Error "error-notPremium"`}
	if got := storageAccessMsg(err, "fallback"); got != err.Msg {
		t.Fatalf("want provider reason %q, got %q", err.Msg, got)
	}
}

func TestStorageAccessMsgFallsBack(t *testing.T) {
	if got := storageAccessMsg(errors.New("boom"), "fallback"); got != "fallback" {
		t.Fatalf("plain error should use fallback, got %q", got)
	}
	if got := storageAccessMsg(&rclonerc.Error{Method: "x", Status: 500}, "fallback"); got != "fallback" {
		t.Fatalf("empty-msg rclone error should use fallback, got %q", got)
	}
}

func TestParseRcloneConfigAllowlist(t *testing.T) {
	for _, cfg := range []string{
		"[pwn]\ntype = local",
		"[pwn]\ntype = alias\nremote = /data",
		"[pwn]\ntype = Alias\nremote = u_victim:",
		"[pwn]\ntype = http\nurl = http://169.254.169.254/",
	} {
		if _, _, err := parseRcloneConfig(cfg); err == nil {
			t.Errorf("expected disallowed backend to fail for %q", cfg)
		}
	}
	backend, params, err := parseRcloneConfig("[d]\ntype = Drive\ntoken = abc")
	if err != nil || backend != "drive" || params["token"] != "abc" {
		t.Fatalf("expected drive to be allowed, got backend=%q params=%v err=%v", backend, params, err)
	}
}
