package testframework

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/cenkalti/backoff/v4"
)

// DaemonStartTimeout bounds the wait for a daemon of the test framework to
// accept connections. It is long enough for a slow machine and short enough
// that a daemon which never comes up fails the test rather than holding it
// until the test timeout.
const DaemonStartTimeout = 2 * time.Minute

// daemonStartBackoff retries until DaemonStartTimeout has passed.
func daemonStartBackoff() backoff.BackOff {
	b := backoff.NewExponentialBackOff()
	b.MaxElapsedTime = DaemonStartTimeout
	b.MaxInterval = 2 * time.Second
	return b
}

type LWK struct {
	Process *DaemonProcess
	RPCURL  *url.URL
}

func NewLWK(testDir string, id int, electrs *Electrs) (*LWK, error) {
	rpcPort, err := GetFreePort()
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", rpcPort))
	if err != nil {
		return nil, err
	}
	cmdLine := []string{
		"lwk_cli",
		"--network=regtest",
		fmt.Sprintf("--addr=%s", u.Host),
		"server",
		"start",
		"--server-url=" + electrs.RPCURL.String(),
		fmt.Sprintf("--datadir=%s", testDir),
	}
	return &LWK{
		Process: NewDaemonProcess(cmdLine, fmt.Sprintf("lwk-%d", id)),
		RPCURL:  u,
	}, nil
}

// Run starts the lwk server and waits until it accepts connections. Without
// the wait the first call races the server as it binds its port, and fails
// with a connection refused that looks like a swap failing rather than a
// daemon that is not up yet.
func (l *LWK) Run(ctx context.Context) error {
	l.Process.Run()
	return backoff.Retry(func() error {
		conn, err := new(net.Dialer).DialContext(ctx, "tcp", l.RPCURL.Host)
		if err != nil {
			return err
		}
		return conn.Close()
	}, backoff.WithContext(daemonStartBackoff(), ctx))
}
