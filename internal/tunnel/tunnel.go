package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
)

const (
	Port = 3789

	tailcatDialAttemptTimeout = 3 * time.Second
	tailcatReconnectTimeout   = 15 * time.Second
	tailcatMinReconnectGap    = 3 * time.Second
)

type tailcatClientIface interface {
	Ping(ctx context.Context) error
	DialTCPPort(ctx context.Context, port uint16) (net.Conn, error)
	Close() error
}

type realTailcatClient struct {
	c *tailcat.Client
}

func (r *realTailcatClient) Ping(ctx context.Context) error {
	_, err := r.c.Ping(ctx)
	return err
}

func (r *realTailcatClient) DialTCPPort(ctx context.Context, port uint16) (net.Conn, error) {
	return r.c.DialTCPPort(ctx, port)
}

func (r *realTailcatClient) Close() error {
	return r.c.Close()
}

type managedTailcatClient struct {
	newClient          func() tailcatClientIface
	port               uint16
	dialAttemptTimeout time.Duration
	reconnectTimeout   time.Duration
	minReconnectGap    time.Duration

	lifeCtx    context.Context
	lifeCancel context.CancelFunc

	mu               sync.Mutex
	client           tailcatClientIface
	gen              uint64
	reconnecting     chan struct{}
	lastReconnectAt  time.Time
	lastReconnectErr error
	closed           bool
}

func newManagedTailcatClient(
	ctx context.Context,
	port uint16,
	newClient func() tailcatClientIface,
) (*managedTailcatClient, error) {
	initial := newClient()
	err := waitForPing(ctx, 60*time.Second, 250*time.Millisecond, func(pctx context.Context) error {
		return initial.Ping(pctx)
	})
	if err != nil {
		_ = initial.Close()
		return nil, fmt.Errorf("tailcat: server unreachable: %w", err)
	}
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	return &managedTailcatClient{
		newClient:          newClient,
		port:               port,
		dialAttemptTimeout: tailcatDialAttemptTimeout,
		reconnectTimeout:   tailcatReconnectTimeout,
		minReconnectGap:    tailcatMinReconnectGap,
		lifeCtx:            lifeCtx,
		lifeCancel:         lifeCancel,
		client:             initial,
		gen:                1,
	}, nil
}

func (m *managedTailcatClient) currentClient(dctx context.Context) (tailcatClientIface, uint64, error) {
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, 0, net.ErrClosed
		}
		if ch := m.reconnecting; ch != nil {
			m.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-dctx.Done():
				return nil, 0, dctx.Err()
			}
		}
		cli := m.client
		gen := m.gen
		m.mu.Unlock()
		if cli == nil {
			return nil, 0, net.ErrClosed
		}
		return cli, gen, nil
	}
}

func (m *managedTailcatClient) Dial(dctx context.Context) (net.Conn, error) {
	cli, gen, err := m.currentClient(dctx)
	if err != nil {
		return nil, err
	}

	attemptCtx, cancel := context.WithTimeout(dctx, m.dialAttemptTimeout)
	conn, err := cli.DialTCPPort(attemptCtx, m.port)
	cancel()
	if err == nil {
		return conn, nil
	}
	if dctx.Err() != nil {
		return nil, dctx.Err()
	}

	if rerr := m.reconnect(dctx, gen); rerr != nil {
		if dctx.Err() != nil {
			return nil, dctx.Err()
		}
		return nil, err
	}

	cli2, _, err := m.currentClient(dctx)
	if err != nil {
		return nil, err
	}
	return cli2.DialTCPPort(dctx, m.port)
}

func (m *managedTailcatClient) reconnect(dctx context.Context, failedGen uint64) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return net.ErrClosed
	}
	if m.gen != failedGen {
		m.mu.Unlock()
		return nil
	}
	if ch := m.reconnecting; ch != nil {
		m.mu.Unlock()
		select {
		case <-ch:
		case <-dctx.Done():
			return dctx.Err()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed {
			return net.ErrClosed
		}
		if m.gen != failedGen {
			return nil
		}
		if m.lastReconnectErr != nil {
			return m.lastReconnectErr
		}
		return errors.New("tailcat reconnect failed")
	}
	if !m.lastReconnectAt.IsZero() && time.Since(m.lastReconnectAt) < m.minReconnectGap {
		m.mu.Unlock()
		return errors.New("tailcat reconnect cooling down")
	}

	ch := make(chan struct{})
	m.reconnecting = ch
	m.mu.Unlock()

	go func() {
		rctx, rcancel := context.WithTimeout(m.lifeCtx, m.reconnectTimeout)
		defer rcancel()

		nextCli := m.newClient()
		perr := waitForPing(rctx, m.reconnectTimeout, 250*time.Millisecond, func(pctx context.Context) error {
			return nextCli.Ping(pctx)
		})

		var oldCli tailcatClientIface
		var newGen uint64
		m.mu.Lock()
		now := time.Now()
		if perr == nil && !m.closed {
			oldCli = m.client
			m.client = nextCli
			m.gen++
			newGen = m.gen
			m.lastReconnectAt = now
			m.lastReconnectErr = nil
		} else {
			if perr == nil {
				perr = net.ErrClosed
			}
			m.lastReconnectAt = now
			m.lastReconnectErr = perr
		}
		m.mu.Unlock()

		if oldCli != nil {
			log.Printf("[tailcat] reconnected tunnel after dial failure (gen=%d)", newGen)
			_ = oldCli.Close()
		} else {
			_ = nextCli.Close()
		}

		m.mu.Lock()
		m.reconnecting = nil
		close(ch)
		m.mu.Unlock()
	}()

	select {
	case <-ch:
	case <-dctx.Done():
		return dctx.Err()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return net.ErrClosed
	}
	if m.gen != failedGen {
		return nil
	}
	if m.lastReconnectErr != nil {
		return m.lastReconnectErr
	}
	return errors.New("tailcat reconnect failed")
}

func (m *managedTailcatClient) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	cli := m.client
	m.client = nil
	m.mu.Unlock()

	m.lifeCancel()
	if cli != nil {
		return cli.Close()
	}
	return nil
}

func Listen(ctx context.Context, identityFile, derpMapURL string) (net.Listener, string, func(), error) {
	id, err := loadIdentity(identityFile)
	if err != nil {
		return nil, "", nil, err
	}
	srv := &tailcat.Server{Key: id.Private, PresharedKey: id.Public.PresharedKey, DERPMapURL: derpMapURL, Logf: logf}
	if len(id.Public.Region) > 0 && derpMapURL == "" {
		srv.Region = id.Public.Region[0]
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	ln, err := srv.Listen(ctx, "tcp", fmt.Sprintf(":%d", Port))
	if err != nil {
		srv.Close()
		return nil, "", nil, fmt.Errorf("tailcat: %w", err)
	}
	addr, err := srv.TailcatAddr().Resolve(ctx)
	if err == nil {
		var info tailcat.ConnInfo
		if info, err = tailcat.ParseAddr(addr); err == nil {
			id.Public = info
			err = saveIdentity(identityFile, id)
		}
	}
	if err != nil {
		ln.Close()
		srv.Close()
		return nil, "", nil, fmt.Errorf("tailcat: %w", err)
	}
	link := fmt.Sprintf("tailcat://connect/%s?port=%d", addr, Port)
	return ln, link, func() { ln.Close(); srv.Close() }, nil
}

func Connect(ctx context.Context, link string) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error) {
	addr, port, err := ParseLink(link)
	if err != nil {
		return nil, nil, err
	}
	managed, err := newManagedTailcatClient(ctx, port, func() tailcatClientIface {
		return &realTailcatClient{c: &tailcat.Client{Server: addr, Logf: logf}}
	})
	if err != nil {
		return nil, nil, err
	}
	return managed.Dial, managed.Close, nil
}

func waitForPing(ctx context.Context, timeout, retryDelay time.Duration, pingFn func(context.Context) error) error {
	if retryDelay <= 0 {
		retryDelay = 250 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	var err error
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = pingFn(ctx); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return err
		}
		wait := retryDelay
		if wait > rem {
			wait = rem
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func Forward(ctx context.Context, link, localAddr string, ready func(localURL string)) error {
	if _, _, err := ParseLink(link); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", localAddr)
	if err != nil {
		return err
	}
	defer ln.Close()
	go func() { <-ctx.Done(); ln.Close() }()

	dial, closeClient, err := Connect(ctx, link)
	if err != nil {
		return err
	}
	defer closeClient()

	if ready != nil {
		ready("http://" + ln.Addr().String())
	}
	return ServeForward(ctx, ln, dial)
}

func ServeForward(ctx context.Context, ln net.Listener, dial func(context.Context) (net.Conn, error)) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return ctx.Err()
		}
		go func() {
			dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			remote, err := dial(dctx)
			if err != nil {
				c.Close()
				return
			}
			tailcat.ProxyConns(c, remote)
		}()
	}
}

func ExtractTokenFromLink(raw string) (cleanLink, token string) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return raw, ""
	}
	if frag := u.EscapedFragment(); frag != "" {
		if q, qerr := url.ParseQuery(frag); qerr == nil {
			token = strings.TrimSpace(q.Get("token"))
		}
		u.Fragment = ""
		u.RawFragment = ""
	}
	return u.String(), token
}

func ParseLink(link string) (tailcat.Addr, uint16, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "tailcat" || u.Host != "connect" {
		return "", 0, errors.New("invalid tailcat link")
	}
	port, err := strconv.ParseUint(u.Query().Get("port"), 10, 16)
	if err != nil || port == 0 {
		return "", 0, errors.New("invalid tailcat link port")
	}
	addr := tailcat.Addr(u.Path[min(1, len(u.Path)):])
	if _, err := tailcat.ParseAddr(addr); err != nil {
		return "", 0, errors.New("invalid tailcat address")
	}
	return addr, uint16(port), nil
}

func loadIdentity(path string) (*tailcat.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return tailcat.NewPrivateKey(), nil
	}
	if err != nil {
		return nil, err
	}
	var id tailcat.PrivateKey
	if json.Unmarshal(raw, &id) != nil || id.Private.IsZero() {
		return nil, fmt.Errorf("invalid tailcat identity %s (delete it to get a new link)", path)
	}
	return &id, nil
}

func saveIdentity(path string, id *tailcat.PrivateKey) error {
	raw, err := json.Marshal(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func tunnelLookupEnv(primary, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	if fallback != "" {
		return strings.TrimSpace(os.Getenv(fallback))
	}
	return ""
}

func logf(format string, args ...any) {
	if tunnelLookupEnv("PEBBLE_TAILCAT_DEBUG", "BOT_HUB_TAILCAT_DEBUG") == "1" {
		log.Printf("[tailcat] "+format, args...)
	}
}
