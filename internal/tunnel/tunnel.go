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
	"time"

	"github.com/tailscale/tailcat"
)

const Port = 3789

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
	client := &tailcat.Client{Server: addr, Logf: logf}

	err = waitForPing(ctx, 60*time.Second, 250*time.Millisecond, func(pctx context.Context) error {
		_, perr := client.Ping(pctx)
		return perr
	})
	if err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("tailcat: server unreachable: %w", err)
	}
	return func(dctx context.Context) (net.Conn, error) {
		return client.DialTCPPort(dctx, port)
	}, client.Close, nil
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
