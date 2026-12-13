package safehttp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
	"time"
)

// proxyConnectTimeout bounds how long the proxy waits for a connection to a destination.
const proxyConnectTimeout = 30 * time.Second

var proxyOnce = sync.OnceValues(startProxy)

// ProxyAddress returns the host:port of a process-wide HTTP forward proxy that only connects to public addresses, like NewDialer without allowPrivate.
// It starts the proxy on the loopback interface on first use.
//
// It is for HTTP clients that Rill cannot give a dialer, such as the ones inside DuckDB and its extensions, which hosted runtimes point at it.
// It supports CONNECT tunnels, which clients use for HTTPS, and plain HTTP requests in absolute form.
// Since it checks the address it dials, not the requested host name, a host name that resolves to a private address is refused too.
func ProxyAddress() (string, error) {
	return proxyOnce()
}

func startProxy() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	srv := &http.Server{
		Handler:           newProxy(NewDialer(false, proxyConnectTimeout)),
		ReadHeaderTimeout: proxyConnectTimeout,
	}
	go func() {
		// If the proxy stops, clients that use it fail, which is the safe outcome.
		_ = srv.Serve(ln)
	}()
	return ln.Addr().String(), nil
}

// proxy is the handler of the server started by ProxyAddress.
type proxy struct {
	dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	forward *httputil.ReverseProxy
}

func newProxy(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *proxy {
	p := &proxy{dial: dial}
	p.forward = &httputil.ReverseProxy{
		// The incoming URL is the absolute URL of the destination.
		// Rewrite (unlike Director) does not add X-Forwarded-For.
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = pr.In.URL
			pr.Out.Host = pr.In.Host
		},
		Transport: &http.Transport{
			DialContext:         dial,
			Proxy:               nil,
			DisableCompression:  true,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			writeDialError(w, err)
		},
	}
	return p
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodConnect:
		p.tunnel(w, r)
	case r.URL.IsAbs() && r.URL.Scheme == "http":
		p.forward.ServeHTTP(w, r)
	default:
		http.Error(w, "only CONNECT and absolute http:// requests are supported", http.StatusBadRequest)
	}
}

// tunnel connects to the destination of a CONNECT request and copies bytes in both directions until either side closes.
func (p *proxy) tunnel(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), proxyConnectTimeout)
	dst, err := p.dial(ctx, "tcp", r.Host)
	cancel()
	if err != nil {
		writeDialError(w, err)
		return
	}
	defer dst.Close()

	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "connection cannot be tunneled", http.StatusInternalServerError)
		return
	}
	src, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer src.Close()
	if _, err := src.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}

	done := make(chan struct{}, 2)
	go func() {
		// buf holds bytes the client sent after the CONNECT request, which belong to the tunnel.
		_, _ = io.Copy(dst, buf)
		closeWrite(dst)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(src, dst)
		closeWrite(src)
		done <- struct{}{}
	}()
	<-done
	<-done
}

// writeDialError responds with the reason the proxy could not reach a destination.
// A refused private address is a 403, so that clients report it instead of retrying.
func writeDialError(w http.ResponseWriter, err error) {
	if errors.Is(err, errPrivateAddress) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	http.Error(w, err.Error(), http.StatusBadGateway)
}

// closeWrite half-closes conn if it supports it, so that the peer sees the end of the stream while the other direction continues.
func closeWrite(conn net.Conn) {
	if c, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = c.CloseWrite()
		return
	}
	_ = conn.Close()
}
