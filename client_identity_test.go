//go:build windows || linux

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestDefaultIdentity(t *testing.T) {
	home := t.TempDir()
	setTestIdentityHome(t, home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}

	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	edPath := filepath.Join(sshDir, "id_ed25519")
	rsaPath := filepath.Join(sshDir, "id_rsa")
	edPub := writeTestIdentity(t, edPath, edKey)
	rsaPub := writeTestIdentity(t, rsaPath, rsaKey)

	cases := []struct {
		name     string        // 子测试名称
		accepted ssh.PublicKey // 服务端接受的公钥
		keyPath  string        // 显式指定的私钥路径
		wantOK   bool          // 是否应登录成功
	}{
		{name: "local profile ed25519", accepted: edPub, wantOK: true},
		{name: "fallback to rsa after ed25519 rejection", accepted: rsaPub, wantOK: true},
		{name: "explicit rsa", accepted: rsaPub, keyPath: rsaPath, wantOK: true},
		{name: "explicit rejected key has no fallback", accepted: rsaPub, keyPath: edPath},
		{name: "explicit missing key has no fallback", accepted: rsaPub, keyPath: filepath.Join(sshDir, "missing")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestSSHServerWithConfig(t, &ssh.ServerConfig{
				PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
					if !bytes.Equal(key.Marshal(), tc.accepted.Marshal()) {
						return nil, errors.New("test server rejected public key")
					}
					return nil, nil
				},
			})
			defer srv.Close()
			client, err := sshClientWithHostKeyCallback(srv.Addr(), "remote-owner", "", tc.keyPath, 5*time.Second, ssh.FixedHostKey(srv.hostKey))
			if client != nil {
				defer client.Close()
			}
			if (err == nil) != tc.wantOK {
				t.Fatalf("SSH login error = %v, want success = %t", err, tc.wantOK)
			}
		})
	}
}

// writeTestIdentity 保存测试私钥并返回其公钥。
func writeTestIdentity(t *testing.T, path string, key any) ssh.PublicKey {
	t.Helper()
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}
