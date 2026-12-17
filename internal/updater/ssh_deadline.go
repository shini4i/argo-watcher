package updater

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"golang.org/x/net/proxy"
)

// sshDeadlineScheme names the dialer that carries an attempt's deadline into go-git's
// SSH transport. The URL's host is the deadline in Unix nanoseconds.
const sshDeadlineScheme = "argo-watcher-deadline"

func init() {
	proxy.RegisterDialerType(sshDeadlineScheme, newDeadlineDialer)
}

// sshDeadlineProxy returns the proxy options that bound an SSH connection to repoURL by
// ctx's deadline. go-git opens the connection without the caller's context, so a host
// that accepts it and stays silent would otherwise block forever. The options are empty
// for a URL of another transport and for a context without a deadline.
func sshDeadlineProxy(ctx context.Context, repoURL string) transport.ProxyOptions {
	deadline, ok := ctx.Deadline()
	if !ok {
		return transport.ProxyOptions{}
	}
	endpoint, err := transport.NewEndpoint(repoURL)
	if err != nil || endpoint.Protocol != "ssh" {
		return transport.ProxyOptions{}
	}
	return transport.ProxyOptions{URL: fmt.Sprintf("%s://%d", sshDeadlineScheme, deadline.UnixNano())}
}

// deadlineDialer opens connections that fail every read and write after deadline.
type deadlineDialer struct {
	deadline time.Time
}

var _ proxy.ContextDialer = deadlineDialer{}

// newDeadlineDialer builds a deadlineDialer from a URL made by sshDeadlineProxy.
func newDeadlineDialer(u *url.URL, _ proxy.Dialer) (proxy.Dialer, error) {
	nanos, err := strconv.ParseInt(u.Host, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid SSH connection deadline: %w", err)
	}
	return deadlineDialer{deadline: time.Unix(0, nanos)}, nil
}

// Dial is DialContext without a caller's context.
func (d deadlineDialer) Dial(network, addr string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, addr)
}

// DialContext connects through the proxy the environment names, if any, as go-git does
// on its own, and sets the deadline on the connection.
func (d deadlineDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithDeadline(ctx, d.deadline)
	defer cancel()

	conn, err := proxy.Dial(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(d.deadline); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to set the SSH connection deadline: %w", err)
	}
	return conn, nil
}
