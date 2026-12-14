package vault

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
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
	if comment != "" {
		authLine = authLine + " " + comment
	}
	fp := ssh.FingerprintSHA256(sshPub)
	return string(privBytes), authLine + "\n", fp, sshPub.Type(), nil
}

func ParseSSHPrivateKey(privPEM, passphrase string) (rawKey any, pubAuthorizedKey, fingerprint, alg string, err error) {
	trimmed := strings.TrimSpace(privPEM)
	if trimmed == "" {
		return nil, "", "", "", errors.New("SSH private key is empty")
	}
	data := []byte(trimmed + "\n")
	if passphrase != "" {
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
	closeMu  sync.Once
	wg       sync.WaitGroup
}

func StartSSHAgent(sockPath string) (*SSHAgentServer, error) {
	if strings.TrimSpace(sockPath) == "" {
		dir, err := os.MkdirTemp("", "pbl-ssh-*")
		if err != nil {
			return nil, err
		}
		_ = os.Chmod(dir, 0o700)
		sockPath = filepath.Join(dir, "a.sock")
	} else {
		dir := filepath.Dir(sockPath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		_ = os.Remove(sockPath)
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen ssh agent socket: %w", err)
	}
	_ = os.Chmod(sockPath, 0o600)

	kr := agent.NewKeyring()
	srv := &SSHAgentServer{
		sockPath: sockPath,
		ln:       ln,
		keyring:  kr,
	}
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
	return s.keyring.Add(agent.AddedKey{
		PrivateKey:   rawKey,
		Comment:      strings.TrimSpace(comment),
		LifetimeSecs: lifetimeSecs,
	})
}

func (s *SSHAgentServer) ReplaceAllKeys(entries []struct {
	PrivPEM    string
	Passphrase string
	Comment    string
}) error {
	if s == nil {
		return nil
	}
	_ = s.keyring.RemoveAll()
	for _, e := range entries {
		rawKey, _, _, _, err := ParseSSHPrivateKey(e.PrivPEM, e.Passphrase)
		if err != nil {
			continue
		}
		_ = s.keyring.Add(agent.AddedKey{
			PrivateKey: rawKey,
			Comment:    e.Comment,
		})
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
			if err := agent.ServeAgent(s.keyring, c); err != nil && !errors.Is(err, io.EOF) {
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
		parent := filepath.Dir(s.sockPath)
		if strings.HasPrefix(filepath.Base(parent), "pbl-ssh-") {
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
