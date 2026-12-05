/*
 * Copyright (C) 2020-2022, IrineSistiana
 *
 * This file is part of mosdns.
 *
 * mosdns is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * mosdns is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package upstream

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/IrineSistiana/mosdns/v5/pkg/dnsutils"
	"github.com/IrineSistiana/mosdns/v5/pkg/utils"
	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

func newUDPTestServer(t testing.TB, handler dns.Handler) (addr string, shutdownFunc func()) {
	udpConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	udpAddr := udpConn.LocalAddr().String()
	udpServer := dns.Server{
		PacketConn: udpConn,
		Handler:    handler,
	}
	go udpServer.ActivateAndServe()
	return udpAddr, func() {
		udpServer.Shutdown()
	}
}

func TestDoHCloseClosesIdleConnections(t *testing.T) {
	closed := make(chan struct{}, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(make([]byte, 12))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	server.StartTLS()
	defer server.Close()

	u, err := NewUpstream(server.URL, Opt{TLSConfig: &tls.Config{InsecureSkipVerify: true}})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := u.ExchangeContext(ctx, make([]byte, 12)); err != nil {
		t.Fatal(err)
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("idle HTTPS connection remained open after Close")
	}
}

func TestQUICUpstreamClosesSocket(t *testing.T) {
	for _, addr := range []string{"quic://127.0.0.1", "h3://127.0.0.1/dns-query"} {
		t.Run(addr, func(t *testing.T) {
			u, err := NewUpstream(addr, Opt{})
			if err != nil {
				t.Fatal(err)
			}
			var group *closeGroup
			switch v := u.(type) {
			case *upstreamWithCloser:
				group = v.closer.(*closeGroup)
			case *dohWithClose:
				group = v.closer.(*closeGroup)
			default:
				t.Fatalf("unexpected upstream type %T", u)
			}
			qt := group.closers[1].(*quic.Transport)
			if err := u.Close(); err != nil {
				t.Fatal(err)
			}
			if err := u.Close(); err != nil {
				t.Fatalf("second Close: %v", err)
			}
			_, err = qt.Conn.WriteTo([]byte{0}, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 53})
			if !errors.Is(err, net.ErrClosed) {
				t.Fatalf("socket write error = %v, want net.ErrClosed", err)
			}
		})
	}
}

func TestDoHConstructionErrorClosesHTTP3Resources(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	qt := &quic.Transport{Conn: conn}
	h3 := &http3.Transport{}
	var calls []int
	track := func(i int, closer io.Closer) io.Closer {
		return testCloser(func() error {
			calls = append(calls, i)
			return closer.Close()
		})
	}
	group := &closeGroup{closers: []io.Closer{track(1, h3), track(2, qt), track(3, conn)}}
	u, err := newDoHUpstream("https://%invalid", h3, group, nil, nil)
	if err == nil || u != nil {
		t.Fatalf("newDoHUpstream = %v, %v; want error", u, err)
	}
	_, err = conn.WriteTo([]byte{0}, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 53})
	if !errors.Is(err, net.ErrClosed) {
		t.Fatalf("socket write error = %v, want net.ErrClosed", err)
	}
	if err := group.Close(); err != nil {
		t.Fatalf("repeated cleanup: %v", err)
	}
	if len(calls) != 3 || calls[0] != 1 || calls[1] != 2 || calls[2] != 3 {
		t.Fatalf("close calls = %v", calls)
	}
}

func TestQUICExchangesAndClose(t *testing.T) {
	cert, err := utils.GenerateCertificate("localhost")
	if err != nil {
		t.Fatal(err)
	}
	for _, scheme := range []string{"quic", "h3"} {
		t.Run(scheme, func(t *testing.T) {
			msg := new(dns.Msg)
			msg.SetQuestion("example.test.", dns.TypeA)
			msg.Id = 0x1234
			q, err := msg.Pack()
			if err != nil {
				t.Fatal(err)
			}
			reply := new(dns.Msg)
			reply.SetReply(msg)
			reply.Id = 0
			response, err := reply.Pack()
			if err != nil {
				t.Fatal(err)
			}
			var addr string
			if scheme == "quic" {
				l, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"doq"}}, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = l.Close() })
				addr = l.Addr().String()
				go func() {
					c, err := l.Accept(context.Background())
					if err != nil {
						return
					}
					defer c.CloseWithError(0, "")
					s, err := c.AcceptStream(context.Background())
					if err != nil {
						return
					}
					_, err = dnsutils.ReadRawMsgFromTCP(s)
					if err == nil {
						_, _ = dnsutils.WriteRawMsgToTCP(s, response)
					}
					_ = s.Close()
					<-c.Context().Done()
				}()
			} else {
				conn, err := net.ListenPacket("udp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				s := &http3.Server{TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write(response)
				})}
				t.Cleanup(func() { _ = s.Close(); _ = conn.Close() })
				addr = conn.LocalAddr().String()
				go s.Serve(conn)
			}
			u, err := NewUpstream(scheme+"://"+addr, Opt{TLSConfig: &tls.Config{InsecureSkipVerify: true}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = u.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r, err := u.ExchangeContext(ctx, q)
			if err != nil || len(r) != len(response) || r[0] != q[0] || r[1] != q[1] {
				t.Fatalf("ExchangeContext = %x, %v", r, err)
			}
			if err := u.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type testCloser func() error

func (f testCloser) Close() error { return f() }

func TestCloseGroupClosesAllOnce(t *testing.T) {
	want := errors.New("close error")
	var calls []int
	g := &closeGroup{closers: []io.Closer{
		testCloser(func() error { calls = append(calls, 1); return want }),
		testCloser(func() error { calls = append(calls, 2); return nil }),
	}}
	for i := 0; i < 2; i++ {
		if err := g.Close(); !errors.Is(err, want) {
			t.Fatalf("Close error = %v", err)
		}
	}
	if len(calls) != 2 || calls[0] != 1 || calls[1] != 2 {
		t.Fatalf("close calls = %v", calls)
	}
}

func newTCPTestServer(t testing.TB, handler dns.Handler) (addr string, shutdownFunc func()) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tcpAddr := l.Addr().String()
	tcpServer := dns.Server{
		Listener:      l,
		Handler:       handler,
		MaxTCPQueries: -1,
	}
	go tcpServer.ActivateAndServe()
	return tcpAddr, func() {
		tcpServer.Shutdown()
	}
}

func newDoTTestServer(t testing.TB, handler dns.Handler) (addr string, shutdownFunc func()) {
	serverName := "test"
	cert, err := utils.GenerateCertificate(serverName)
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig := new(tls.Config)
	tlsConfig.Certificates = []tls.Certificate{cert}
	tlsListener, err := tls.Listen("tcp", "127.0.0.1:0", tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	doTAddr := tlsListener.Addr().String()
	doTServer := dns.Server{
		Net:           "tcp-tls",
		Listener:      tlsListener,
		TLSConfig:     tlsConfig,
		Handler:       handler,
		MaxTCPQueries: -1,
	}
	go doTServer.ActivateAndServe()
	return doTAddr, func() {
		doTServer.Shutdown()
	}
}

type newTestServerFunc func(t testing.TB, handler dns.Handler) (addr string, shutdownFunc func())

var m = map[string]newTestServerFunc{
	"udp": newUDPTestServer,
	"tcp": newTCPTestServer,
	"tls": newDoTTestServer,
}

func Test_fastUpstream(t *testing.T) {

	// TODO: add test for doh
	// TODO: add test for socks5

	// server config
	for scheme, f := range m {
		for _, bigMsg := range [...]bool{true, false} {
			for _, latency := range [...]time.Duration{0, time.Millisecond * 10} {

				// client specific
				for _, idleTimeout := range [...]time.Duration{0, time.Second} {

					testName := fmt.Sprintf(
						"test: protocol: %s, bigMsg: %v, latency: %s, getIdleTimeout: %s",
						scheme,
						bigMsg,
						latency,
						idleTimeout,
					)

					t.Run(testName, func(t *testing.T) {
						addr, shutdownServer := f(t, &vServer{
							latency: latency,
							bigMsg:  bigMsg,
						})
						defer shutdownServer()
						u, err := NewUpstream(
							scheme+"://"+addr,
							Opt{
								IdleTimeout: idleTimeout,
								TLSConfig:   &tls.Config{InsecureSkipVerify: true},
							},
						)
						if err != nil {
							t.Fatal(err)
						}
						defer u.Close()

						if err := testUpstream(u); err != nil {
							t.Fatal(err)
						}
					})
				}
			}
		}

	}
}

func testUpstream(u Upstream) error {
	wg := sync.WaitGroup{}
	errs := make([]error, 0)
	errsLock := sync.Mutex{}
	logErr := func(err error) {
		errsLock.Lock()
		errs = append(errs, err)
		errsLock.Unlock()
	}
	errsToString := func() string {
		s := fmt.Sprintf("%d err(s) occured during the test: ", len(errs))
		for i := range errs {
			s = s + errs[i].Error() + "|"
		}
		return s
	}

	for i := uint16(0); i < 10; i++ {
		wg.Add(1)
		i := i
		go func() {
			defer wg.Done()

			q := new(dns.Msg)
			q.SetQuestion("example.com.", dns.TypeA)
			q.Id = i
			queryPayload, err := q.Pack()
			if err != nil {
				logErr(err)
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			r, err := u.ExchangeContext(ctx, queryPayload)
			if err != nil {
				logErr(err)
				return
			}

			resp := new(dns.Msg)
			err = resp.Unpack(r)
			if err != nil {
				logErr(err)
				return
			}
			if q.Id != resp.Id {
				logErr(dns.ErrId)
				return
			}
			if !resp.Response {
				logErr(fmt.Errorf("resp is not a resp bit"))
				return
			}
		}()
	}

	wg.Wait()
	if len(errs) != 0 {
		return errors.New(errsToString())
	}
	return nil
}

type vServer struct {
	latency time.Duration
	bigMsg  bool // with 1kb padding
}

var padding = make([]byte, 1024)

func (s *vServer) ServeDNS(w dns.ResponseWriter, q *dns.Msg) {
	r := new(dns.Msg)
	r.SetReply(q)
	if s.bigMsg {
		r.SetEdns0(dns.MaxMsgSize, false)
		opt := r.IsEdns0()
		opt.Option = append(opt.Option, &dns.EDNS0_PADDING{Padding: padding})
	}

	time.Sleep(s.latency)
	w.WriteMsg(r)
}
