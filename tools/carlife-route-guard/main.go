package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"syscall"
	"time"
)

const spiUserAgent = "spi-service/1.0.1.211231"
const activeRouteQuery = "$fields=activeRoute&$expand=0"

var drivingContext = regexp.MustCompile(`^/guidance/drivingContexts/[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

func cancelsActiveRoute(r *http.Request) bool {
	if r.Method != http.MethodDelete || r.UserAgent() != spiUserAgent || !drivingContext.MatchString(r.URL.EscapedPath()) {
		return false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	fields := query["$fields"]
	return err == nil && len(query) == 1 && len(fields) == 1 && fields[0] == "activeRoute"
}

func routeGuard(upstream *url.URL, transport http.RoundTripper, logger *log.Logger) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			if r.In.Method != http.MethodGet || r.In.URL.EscapedPath() != "/guidance/drivingContexts" {
				return
			}
			query, err := url.ParseQuery(r.In.URL.RawQuery)
			fields, expand := query["$fields"], query["$expand"]
			if err == nil && len(query) == 2 && len(fields) == 1 && fields[0] == "activeRoute" &&
				len(expand) == 1 && expand[0] == "0" {
				// S2995 expects this selector before the expansion option. Emit only a fixed, validated query.
				r.Out.URL.RawQuery = activeRouteQuery
			}
		},
		Transport: transport,
		ErrorLog:  logger,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cancelsActiveRoute(r) {
			proxy.ServeHTTP(w, r)
			return
		}

		// Use a read-only request to distinguish an acknowledged block from an unavailable service.
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := checkGuidance(ctx, upstream, r.URL, transport); err != nil {
			logger.Printf("guidance health check failed: %v", err)
			status := http.StatusBadGateway
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				status = http.StatusGatewayTimeout
			}
			http.Error(w, "guidance unavailable", status)
			return
		}
		logger.Print("blocked spi-service DELETE activeRoute")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
	})
}

func checkGuidance(ctx context.Context, upstream, target *url.URL, transport http.RoundTripper) error {
	check := &http.Request{
		Method: http.MethodGet,
		URL:    &url.URL{Scheme: upstream.Scheme, Host: upstream.Host, Path: target.Path, RawQuery: target.RawQuery},
		Header: make(http.Header),
	}
	resp, err := transport.RoundTrip(check.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("guidance GET returned HTTP %d", resp.StatusCode)
	}
	// Bound the health response read while allowing the normal connection to be reused.
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return err
}

func run(ctx context.Context, port int, upstreamHost string, logger *log.Logger) error {
	host, upstreamPort, err := net.SplitHostPort(upstreamHost)
	if err != nil || !net.ParseIP(host).IsLoopback() || !validPort(upstreamPort) {
		return errors.New("upstream must be an IP loopback address and port")
	}
	if port < 1 || port > 65535 || strconv.Itoa(port) == upstreamPort {
		return errors.New("listener port must be valid and differ from the upstream port")
	}
	portString := strconv.Itoa(port)
	v4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", portString))
	if err != nil {
		return err
	}
	defer v4.Close()
	v6, err := net.Listen("tcp6", net.JoinHostPort("::1", portString))
	if err != nil {
		return err
	}
	defer v6.Close()
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: time.Second}).DialContext,
		ResponseHeaderTimeout: 2 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
	defer transport.CloseIdleConnections()
	srv := &http.Server{
		Handler:           routeGuard(&url.URL{Scheme: "http", Host: upstreamHost}, transport, logger),
		ReadHeaderTimeout: 3 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	defer srv.Close()
	errCh := make(chan error, 2)
	go func() { errCh <- srv.Serve(v4) }()
	go func() { errCh <- srv.Serve(v6) }()
	logger.Printf("listening on %s and %s, upstream %s", v4.Addr(), v6.Addr(), upstreamHost)
	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		return err
	}
}

func validPort(raw string) bool {
	port, err := strconv.Atoi(raw)
	return err == nil && port >= 1 && port <= 65535 && strconv.Itoa(port) == raw
}

func main() {
	port := flag.Int("port", 49781, "local IPv4 and IPv6 loopback port")
	upstream := flag.String("upstream", "[::1]:49501", "guidance loopback host and port")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *port, *upstream, log.Default()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
