package lock

import (
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type proxyMode int

const (
	forward proxyMode = iota
	refuseConnections
)

// flakyProxy sits between a test and Postgres to reproduce what a restart or a failover
// does to connections.
type flakyProxy struct {
	listener net.Listener
	upstream string

	mu    sync.Mutex
	mode  proxyMode
	links []*proxyLink
}

// proxyLink is one proxied connection. Once silent it swallows traffic without closing.
type proxyLink struct {
	client, server net.Conn

	mu     sync.Mutex
	silent bool
}

// newFlakyProxy starts a proxy in front of POSTGRES_DSN, or skips the test without one.
func newFlakyProxy(t *testing.T) *flakyProxy {
	t.Helper()

	if testing.Short() || os.Getenv("POSTGRES_DSN") == "" {
		t.Skip("requires POSTGRES_DSN; skipped in short mode")
	}
	target, err := pgx.ParseConfig(os.Getenv("POSTGRES_DSN"))
	require.NoError(t, err)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	proxy := &flakyProxy{
		listener: listener,
		upstream: net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port))),
	}
	go proxy.serve()
	t.Cleanup(func() {
		_ = listener.Close()
		proxy.closeOpenConnections()
	})

	return proxy
}

// db opens a gorm handle whose connections all run through the proxy.
func (p *flakyProxy) db(t *testing.T) *gorm.DB {
	t.Helper()

	target, err := pgx.ParseConfig(os.Getenv("POSTGRES_DSN"))
	require.NoError(t, err)
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(target.User, target.Password),
		Host:     p.listener.Addr().String(),
		Path:     target.Database,
		RawQuery: "sslmode=disable&connect_timeout=5",
	}

	db, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

// setMode changes how new connections are treated. Refusing also cuts the open ones, as a
// server going down does.
func (p *flakyProxy) setMode(mode proxyMode) {
	p.mu.Lock()
	p.mode = mode
	p.mu.Unlock()

	if mode == refuseConnections {
		p.closeOpenConnections()
	}
}

// silenceOpenConnections makes every open connection swallow traffic, while new ones work.
func (p *flakyProxy) silenceOpenConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, link := range p.links {
		link.mu.Lock()
		link.silent = true
		link.mu.Unlock()
	}
}

func (p *flakyProxy) closeOpenConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, link := range p.links {
		_ = link.client.Close()
		_ = link.server.Close()
	}
	p.links = nil
}

func (p *flakyProxy) serve() {
	for {
		client, err := p.listener.Accept()
		if err != nil {
			return
		}

		p.mu.Lock()
		if p.mode == refuseConnections {
			p.mu.Unlock()
			_ = client.Close()
			continue
		}
		server, err := net.Dial("tcp", p.upstream)
		if err != nil {
			p.mu.Unlock()
			_ = client.Close()
			continue
		}
		link := &proxyLink{client: client, server: server}
		p.links = append(p.links, link)
		p.mu.Unlock()

		go link.pipe(server, client)
		go link.pipe(client, server)
	}
}

func (l *proxyLink) pipe(dst io.WriteCloser, src io.Reader) {
	defer func() { _ = dst.Close() }()

	buffer := make([]byte, 32*1024)
	for {
		n, err := src.Read(buffer)
		if err != nil {
			return
		}
		l.mu.Lock()
		silent := l.silent
		l.mu.Unlock()
		if silent {
			continue
		}
		if _, err := dst.Write(buffer[:n]); err != nil {
			return
		}
	}
}
