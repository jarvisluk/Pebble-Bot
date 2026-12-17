package vault

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

func GenerateEd25519SSHKey(comment string) (privPEM, pubAuthorizedKey, fingerprint, alg string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", "", "", fmt.Errorf("generate ed25519 key: %w", err)
	}
	comment = strings.TrimSpace(comment)
	block, err := ssh.MarshalPrivateKey(crypto.PrivateKey(priv), comment)
	if err != nil {
		return "", "", "", "", fmt.Errorf("marshal openssh private key: %w", err)
	}
	privBytes := pem.EncodeToMemory(block)
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", "", "", fmt.Errorf("create ssh public key: %w", err)
	}
	authLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	zzSet(comment != "", &authLine, authLine+" "+comment)
	fp := ssh.FingerprintSHA256(sshPub)
	return string(privBytes), authLine + "\n", fp, sshPub.Type(), nil
}
func ParseSSHPrivateKey(privPEM, passphrase string) (rawKey any, pubAuthorizedKey, fingerprint, alg string, err error) {
	trimmed := strings.TrimSpace(privPEM)
	if trimmed == "" {
		return nil, "", "", "", errors.New("SSH private key is empty")
	}
	if data := []byte(trimmed + "\n"); passphrase != "" {
		rawKey, err = ssh.ParseRawPrivateKeyWithPassphrase(data, []byte(passphrase))
	} else {
		rawKey, err = ssh.ParseRawPrivateKey(data)
	}
	if err != nil {
		return nil, "", "", "", fmt.Errorf("parse SSH private key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(rawKey)
	if err != nil {
		return nil, "", "", "", fmt.Errorf("build SSH signer: %w", err)
	}
	pub := signer.PublicKey()
	authLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + "\n"
	return rawKey, authLine, ssh.FingerprintSHA256(pub), pub.Type(), nil
}

type SSHAgentServer struct {
	sockPath string
	ln       net.Listener
	keyring  agent.Agent
	onSign   func(fingerprint string)
	readOnly bool
	closeMu  sync.Once
	wg       sync.WaitGroup
}

type readOnlyAuditedAgent struct {
	inner  agent.ExtendedAgent
	onSign func(fingerprint string)
}

func (a *readOnlyAuditedAgent) List() ([]*agent.Key, error) {
	return a.inner.List()
}
func (a *readOnlyAuditedAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	sig, err := a.inner.Sign(key, data)
	if err == nil && a.onSign != nil && key != nil {
		a.onSign(ssh.FingerprintSHA256(key))
	}
	return sig, err
}
func (a *readOnlyAuditedAgent) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	sig, err := a.inner.SignWithFlags(key, data, flags)
	if err == nil && a.onSign != nil && key != nil {
		a.onSign(ssh.FingerprintSHA256(key))
	}
	return sig, err
}
func (a *readOnlyAuditedAgent) Add(agent.AddedKey) error    { return errors.New("pebble vault ssh agent is read-only") }
func (a *readOnlyAuditedAgent) Remove(ssh.PublicKey) error  { return errors.New("pebble vault ssh agent is read-only") }
func (a *readOnlyAuditedAgent) RemoveAll() error            { return errors.New("pebble vault ssh agent is read-only") }
func (a *readOnlyAuditedAgent) Lock([]byte) error           { return errors.New("pebble vault ssh agent is read-only") }
func (a *readOnlyAuditedAgent) Unlock([]byte) error         { return errors.New("pebble vault ssh agent is read-only") }
func (a *readOnlyAuditedAgent) Signers() ([]ssh.Signer, error) {
	return a.inner.Signers()
}
func (a *readOnlyAuditedAgent) Extension(string, []byte) ([]byte, error) {
	return nil, agent.ErrExtensionUnsupported
}

func StartSSHAgent(sockPath string) (*SSHAgentServer, error) {
	return startSSHAgent(sockPath, false, nil)
}

func StartReadOnlySSHAgent(sockPath string, onSign func(fingerprint string)) (*SSHAgentServer, error) {
	return startSSHAgent(sockPath, true, onSign)
}

func startSSHAgent(sockPath string, readOnly bool, onSign func(fingerprint string)) (*SSHAgentServer, error) {
	var bindPath string
	if strings.TrimSpace(sockPath) == "" {
		dir, err := os.MkdirTemp("", "pbl-ssh-*")
		if err != nil {
			return nil, err
		}
		_ = os.Chmod(dir, 0o700)
		sockPath = filepath.Join(dir, "a.sock")
		bindPath = sockPath
	} else {
		dir := filepath.Dir(sockPath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		if fi, err := os.Lstat(dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("refusing to listen in symlink directory %q", dir)
		}
		_ = os.Chmod(dir, 0o700)
		if fi, err := os.Lstat(sockPath); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("refusing to replace symlink socket %q", sockPath)
		}
		bindPath = filepath.Join(dir, fmt.Sprintf(".pbl-ssh-%d.sock", os.Getpid()))
		_ = os.Remove(bindPath)
	}
	ln, err := net.Listen("unix", bindPath)
	if err != nil {
		return nil, fmt.Errorf("listen ssh agent socket: %w", err)
	}
	_ = os.Chmod(bindPath, 0o600)
	if bindPath != sockPath {
		if err := os.Rename(bindPath, sockPath); err != nil {
			_ = ln.Close()
			_ = os.Remove(bindPath)
			return nil, fmt.Errorf("publish ssh agent socket: %w", err)
		}
	}
	kr := agent.NewKeyring()
	srv := &SSHAgentServer{sockPath: sockPath, ln: ln, keyring: kr, onSign: onSign, readOnly: readOnly}
	srv.wg.Add(1)
	go srv.acceptLoop()
	return srv, nil
}
func (s *SSHAgentServer) SocketPath() string {
	if s == nil {
		return ""
	}
	return s.sockPath
}
func (s *SSHAgentServer) AddPrivateKey(privPEM, passphrase, comment string, lifetimeSecs uint32) error {
	if s == nil {
		return errors.New("ssh agent not running")
	}
	rawKey, _, _, _, err := ParseSSHPrivateKey(privPEM, passphrase)
	if err != nil {
		return err
	}
	return s.keyring.Add(agent.AddedKey{PrivateKey: rawKey, Comment: strings.TrimSpace(comment), LifetimeSecs: lifetimeSecs})
}
func (s *SSHAgentServer) ReplaceAllKeys(entries []struct{ PrivPEM, Passphrase, Comment string }) error {
	if s == nil {
		return nil
	}
	_ = s.keyring.RemoveAll()
	for _, e := range entries {
		rawKey, _, _, _, err := ParseSSHPrivateKey(e.PrivPEM, e.Passphrase)
		if err != nil {
			continue
		}
		_ = s.keyring.Add(agent.AddedKey{PrivateKey: rawKey, Comment: e.Comment})
	}
	return nil
}
func (s *SSHAgentServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer c.Close()
			var served agent.Agent = s.keyring
			if s.readOnly {
				if ext, ok := s.keyring.(agent.ExtendedAgent); ok {
					served = &readOnlyAuditedAgent{inner: ext, onSign: s.onSign}
				}
			}
			if err := agent.ServeAgent(served, c); err != nil && !errors.Is(err, io.EOF) {
				return
			}
		}(conn)
	}
}
func (s *SSHAgentServer) Close() {
	if s == nil {
		return
	}
	s.closeMu.Do(func() {
		_ = s.keyring.RemoveAll()
		_ = s.ln.Close()
		_ = os.Remove(s.sockPath)
		if parent := filepath.Dir(s.sockPath); strings.HasPrefix(filepath.Base(parent), "pbl-ssh-") {
			_ = os.Remove(parent)
		}
	})
	s.wg.Wait()
}
func RunWithEphemeralSSHKey(ctx context.Context, privPEM, passphrase, comment string, fn func(sockPath string) error) error {
	srv, err := StartSSHAgent("")
	if err != nil {
		return err
	}
	defer srv.Close()
	if err := srv.AddPrivateKey(privPEM, passphrase, comment, 900); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			srv.Close()
		case <-done:
		}
	}()
	return fn(srv.SocketPath())
}
