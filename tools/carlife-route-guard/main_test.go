package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const routePath = "/guidance/drivingContexts/00000000-0000-4000-8000-000000000001"
const cancelTarget = routePath + "?$fields=activeRoute"

func TestExactMatch(t *testing.T) {
	for _, tt := range []struct {
		name, method, target, agent string
		blocked                     bool
	}{
		{"observed request", "DELETE", cancelTarget, spiUserAgent, true},
		{"encoded dollar sign", "DELETE", routePath + "?%24fields=activeRoute", spiUserAgent, true},
		{"normal read", "GET", cancelTarget, spiUserAgent, false},
		{"manual caller", "DELETE", cancelTarget, "native-hmi", false},
		{"different firmware agent", "DELETE", cancelTarget, "spi-service/another-version", false},
		{"other route field", "DELETE", routePath + "?$fields=predictedRoute", spiUserAgent, false},
		{"similar field name", "DELETE", routePath + "?$fields=activeRouteHistory", spiUserAgent, false},
		{"other resource", "DELETE", "/guidance/diagnostics/test-context?$fields=activeRoute", spiUserAgent, false},
		{"extra query field", "DELETE", cancelTarget + "&$expand=0", spiUserAgent, false},
		{"duplicate fields", "DELETE", cancelTarget + "&$fields=activeRoute", spiUserAgent, false},
		{"invalid escape", "DELETE", cancelTarget + "&%zz=1", spiUserAgent, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, nil)
			req.Header.Set("User-Agent", tt.agent)
			if got := cancelsActiveRoute(req); got != tt.blocked {
				t.Errorf("matched = %v, want %v", got, tt.blocked)
			}
		})
	}
}

func TestRouteGuardHTTP(t *testing.T) {
	var active atomic.Bool
	var cancellations atomic.Int32
	var otherDeletes atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			query, err := url.ParseQuery(r.URL.RawQuery)
			fields := query["$fields"]
			if r.URL.Path == routePath && err == nil && len(query) == 1 && len(fields) == 1 && fields[0] == "activeRoute" {
				cancellations.Add(1)
				active.Store(false)
			} else {
				otherDeletes.Add(1)
			}
		}
		if r.Method == "GET" && active.Load() {
			io.WriteString(w, `{"data":{"activeRoute":{"uri":"/routing/routes/fixture"}}}`)
		}
	}))
	defer upstream.Close()
	proxy := httptest.NewServer(handler(t, upstream.URL))
	defer proxy.Close()

	active.Store(true)
	checkHTTP(t, upstream.URL, "DELETE", cancelTarget, spiUserAgent, 200)
	if active.Load() || cancellations.Load() != 1 {
		t.Fatal("direct cancellation did not clear the fixture route")
	}
	active.Store(true)
	checkHTTP(t, proxy.URL, "DELETE", cancelTarget, spiUserAgent, 200)
	if !active.Load() || cancellations.Load() != 1 {
		t.Fatal("protected cancellation reached guidance")
	}
	for _, path := range []string{
		routePath + "?$fields=predictedRoute",
		routePath + "?$fields=activeRouteHistory",
		"/guidance/diagnostics/test-context?$fields=activeRoute",
	} {
		checkHTTP(t, proxy.URL, "DELETE", path, spiUserAgent, 200)
	}
	if !active.Load() || otherDeletes.Load() != 3 {
		t.Fatal("ordinary DELETE requests did not all reach guidance with the fixture route unchanged")
	}

	addr := proxy.Listener.Addr().String()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	reader := bufio.NewReader(conn)
	for _, part := range []string{"DE", "LETE " + cancelTarget, " HTTP/1.1\r\nHost: fixture\r\nUser-Agent: " + spiUserAgent + "\r\n\r\n"} {
		if _, err := io.WriteString(conn, part); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	readHTTP(t, reader, "DELETE", 200)
	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: fixture\r\n\r\n", cancelTarget); err != nil {
		t.Fatal(err)
	}
	if body := readHTTP(t, reader, "GET", 200); !strings.Contains(body, "/routing/routes/fixture") || cancellations.Load() != 1 {
		t.Fatal("route missing after fragmented cancellation and GET on the same connection")
	}
	checkHTTP(t, proxy.URL, "DELETE", cancelTarget, "native-hmi", 200)
	if active.Load() || cancellations.Load() != 2 {
		t.Fatal("ordinary client cancellation did not reach guidance")
	}
}

func TestRouteGuardPreservesS2995ActiveRouteProjection(t *testing.T) {
	const path = "/guidance/drivingContexts"
	const expected = "$fields=activeRoute&$expand=0"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Model the firmware's response when the compound selector arrives in its native form.
		if r.Method == http.MethodGet && r.URL.EscapedPath() == path && r.URL.RawQuery == expected {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	proxy := httptest.NewServer(handler(t, upstream.URL))
	defer proxy.Close()

	for _, tc := range []struct {
		name, method, target string
		status               int
	}{
		{"native selector", "GET", path + "?" + expected, 200},
		{"rewritten selector", "GET", path + "?%24expand=0&%24fields=activeRoute", 200},
		{"extra parameter", "GET", path + "?" + expected + "&extra=1", 204},
		{"duplicate selector", "GET", path + "?" + expected + "&$fields=activeRoute", 204},
		{"invalid encoding", "GET", path + "?" + expected + "&%zz=1", 204},
		{"other route field", "GET", path + "?$fields=predictedRoute&$expand=0", 204},
		{"other expansion", "GET", path + "?$fields=activeRoute&$expand=1", 204},
		{"other path", "GET", routePath + "?" + expected, 204},
		{"write method", "POST", path + "?" + expected, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkHTTP(t, proxy.URL, tc.method, tc.target, spiUserAgent, tc.status)
		})
	}
}

func TestUpstreamUnavailable(t *testing.T) {
	var status atomic.Int32
	status.Store(503)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected method %s", r.Method)
		}
		if status.Load() == 0 {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(int(status.Load()))
	}))
	defer upstream.Close()
	proxy := httptest.NewServer(handler(t, upstream.URL))
	defer proxy.Close()
	checkHTTP(t, proxy.URL, "DELETE", cancelTarget, spiUserAgent, 502)
	status.Store(0)
	checkHTTP(t, proxy.URL, "DELETE", cancelTarget, spiUserAgent, 504)
	status.Store(200)
	checkHTTP(t, proxy.URL, "GET", cancelTarget, spiUserAgent, 200)
	checkHTTP(t, proxy.URL, "DELETE", cancelTarget, spiUserAgent, 200)
	upstream.Close()
	checkHTTP(t, proxy.URL, "GET", cancelTarget, spiUserAgent, 502)
	checkHTTP(t, proxy.URL, "DELETE", cancelTarget, spiUserAgent, 502)
}

func TestWebSocketBidirectional(t *testing.T) {
	firstEvent := []byte{0x81, 0x03, 'o', 'n', 'e'}
	clientFrame := []byte{0x81, 0x82, 1, 2, 3, 4, 'o' ^ 1, 'k' ^ 2}
	secondEvent := []byte{0x81, 0x03, 't', 'w', 'o'}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
		buf.Write(firstEvent)
		if err := buf.Flush(); err != nil {
			t.Error(err)
			return
		}
		incoming := make([]byte, len(clientFrame))
		if _, err := io.ReadFull(buf, incoming); err != nil || !bytes.Equal(incoming, clientFrame) {
			t.Errorf("upstream frame = %x, err = %v", incoming, err)
			return
		}
		if _, err := conn.Write(secondEvent); err != nil {
			t.Error(err)
		}
	}))
	defer upstream.Close()
	proxy := httptest.NewServer(handler(t, upstream.URL))
	defer proxy.Close()
	conn, err := net.DialTimeout("tcp", proxy.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, "GET /guidance/drivingContexts/ HTTP/1.1\r\nHost: fixture\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	readHTTP(t, reader, "GET", 101)
	readFrame(t, reader, firstEvent)
	if _, err := conn.Write(clientFrame); err != nil {
		t.Fatal(err)
	}
	readFrame(t, reader, secondEvent)
}

func TestDualLoopbackAndDirectRecovery(t *testing.T) {
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	upstream.Listener.Close()
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	upstream.Listener = listener
	upstream.Start()
	defer upstream.Close()
	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := reservation.Addr().(*net.TCPAddr).Port
	reservation.Close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- run(ctx, port, upstream.Listener.Addr().String(), log.New(io.Discard, "", 0)) }()
	for _, host := range []string{"127.0.0.1", "[::1]"} {
		address := fmt.Sprintf("http://%s:%d", host, port)
		client := &http.Client{Timeout: time.Second}
		deadline := time.Now().Add(2 * time.Second)
		for {
			resp, err := client.Get(address + cancelTarget)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode != 200 {
					t.Fatalf("%s returned %d", host, resp.StatusCode)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not serve: %v", host, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop")
	}
	checkHTTP(t, upstream.URL, "GET", cancelTarget, "native-hmi", 200)
}

func handler(t *testing.T, upstream string) http.Handler {
	t.Helper()
	u, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{ResponseHeaderTimeout: 2 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)
	return routeGuard(u, transport, log.New(io.Discard, "", 0))
}

func checkHTTP(t *testing.T, server, method, path, agent string, expected int) {
	t.Helper()
	req, err := http.NewRequest(method, server+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", agent)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != expected {
		t.Fatalf("%s %s got %d, want %d", method, path, resp.StatusCode, expected)
	}
}

func readHTTP(t *testing.T, reader *bufio.Reader, method string, expected int) string {
	t.Helper()
	resp, err := http.ReadResponse(reader, &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != expected {
		t.Fatalf("got %d, want %d", resp.StatusCode, expected)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readFrame(t *testing.T, reader io.Reader, want []byte) {
	t.Helper()
	actual := make([]byte, len(want))
	if _, err := io.ReadFull(reader, actual); err != nil || !bytes.Equal(actual, want) {
		t.Fatalf("frame = %x, want %x, err = %v", actual, want, err)
	}
}
