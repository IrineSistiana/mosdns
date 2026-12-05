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

package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/IrineSistiana/mosdns/v5/pkg/dnsutils"
	"go.uber.org/zap"
)

const (
	defaultTCPIdleTimeout = time.Second * 10
	tcpFirstReadTimeout   = time.Second * 2
	tcpFrameReadTimeout   = time.Second * 2
	tcpHandlerTimeout     = time.Second * 30
	tcpWriteTimeout       = time.Second * 10
)

type TCPServerOpts struct {
	// Logger is used for response errors. A nil logger disables logging.
	Logger *zap.Logger

	// IdleTimeout limits the time waiting for a new query when no requests
	// are in flight. The default is 10 seconds. Waiting for the first byte
	// of the first query is limited to the smaller of IdleTimeout and 2 seconds.
	// Once any frame byte arrives, the rest must arrive within 2 seconds.
	// Handlers have 30 seconds to return and response writes have 10 seconds;
	// a handler or write timeout closes the connection. A handler timeout
	// cancels its context with cause context.DeadlineExceeded. Handlers must
	// honor context cancellation to release their resources promptly.
	IdleTimeout time.Duration
}

// ServeTCP starts a server at l. It returns if l had an Accept() error.
// It always returns a non-nil error.
func ServeTCP(l net.Listener, h Handler, opts TCPServerOpts) error {
	logger := opts.Logger
	if logger == nil {
		logger = nopLogger
	}
	idleTimeout := opts.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = defaultTCPIdleTimeout
	}
	listenerCtx, cancel := context.WithCancelCause(context.Background())
	defer cancel(errListenerCtxCanceled)
	for {
		c, err := l.Accept()
		if err != nil {
			return fmt.Errorf("unexpected listener err: %w", err)
		}

		tcpConnCtx, cancelConn := context.WithCancelCause(listenerCtx)
		go func() {
			defer cancelConn(errConnectionCtxCanceled)
			serveTCPConn(tcpConnCtx, c, h, logger, idleTimeout)
		}()
	}
}

// tcpConnState protects the read deadline and the number of requests that
// have not finished writing their responses. Only the reader changes waiting;
// a completed response may arm the idle deadline while that reader is blocked.
type tcpConnState struct {
	conn        net.Conn
	idleTimeout time.Duration
	mu          sync.Mutex
	waiting     bool
	inFlight    int
	writeMu     sync.Mutex
}

func (s *tcpConnState) waitForQuery(first bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting = true
	var deadline time.Time
	if first {
		timeout := min(tcpFirstReadTimeout, s.idleTimeout)
		deadline = time.Now().Add(timeout)
	} else if s.inFlight == 0 {
		deadline = time.Now().Add(s.idleTimeout)
	}
	return s.conn.SetReadDeadline(deadline)
}

func (s *tcpConnState) startFrame() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting = false
	return s.conn.SetReadDeadline(time.Now().Add(tcpFrameReadTimeout))
}

func (s *tcpConnState) startRequest() {
	s.mu.Lock()
	s.inFlight++
	s.mu.Unlock()
}

func (s *tcpConnState) finishRequest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight--
	if s.inFlight == 0 && s.waiting {
		if err := s.conn.SetReadDeadline(time.Now().Add(s.idleTimeout)); err != nil {
			s.conn.Close()
		}
	}
}

func serveTCPConn(ctx context.Context, c net.Conn, h Handler, logger *zap.Logger, idleTimeout time.Duration) {
	defer c.Close()
	stopClose := context.AfterFunc(ctx, func() { c.Close() })
	defer stopClose()
	s := &tcpConnState{conn: c, idleTimeout: idleTimeout}
	var clientAddr netip.Addr
	if addr, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		clientAddr = addr.AddrPort().Addr()
	}
	first := true
	for {
		if err := s.waitForQuery(first); err != nil {
			return
		}
		var prefix [1]byte
		if _, err := io.ReadFull(c, prefix[:]); err != nil {
			return
		}
		if err := s.startFrame(); err != nil {
			return
		}
		first = false
		req, _, err := dnsutils.ReadMsgFromTCP(io.MultiReader(bytes.NewReader(prefix[:]), c))
		if err != nil {
			return
		}
		var serverName string
		if tlsConn, ok := c.(*tls.Conn); ok {
			serverName = tlsConn.ConnectionState().ServerName
		}
		s.startRequest()
		go func() {
			defer s.finishRequest()
			queryCtx, cancel := context.WithCancelCause(ctx)
			// Synchronize the timer with handler completion so an expiry cannot
			// close the connection after this response has already succeeded.
			timeoutDone := make(chan struct{})
			stopTimeout := time.AfterFunc(tcpHandlerTimeout, func() {
				defer close(timeoutDone)
				cancel(context.DeadlineExceeded)
				c.Close()
			})
			resp := h.Handle(queryCtx, req, QueryMeta{ClientAddr: clientAddr, ServerName: serverName})
			if !stopTimeout.Stop() {
				<-timeoutDone
			}
			cancel(context.Canceled)
			if resp == nil {
				c.Close()
				return
			}
			payload, err := dnsutils.PackTCPMsg(resp)
			if err != nil {
				logger.Warn("failed to pack response", zap.Stringer("client", c.RemoteAddr()), zap.Error(err))
				return
			}
			s.writeMu.Lock()
			defer s.writeMu.Unlock()
			if ctx.Err() != nil {
				return
			}
			err = c.SetWriteDeadline(time.Now().Add(tcpWriteTimeout))
			if err == nil {
				var n int
				n, err = c.Write(payload)
				if err == nil && n != len(payload) {
					err = io.ErrShortWrite
				}
			}
			if err != nil {
				logger.Warn("failed to write response", zap.Stringer("client", c.RemoteAddr()), zap.Error(err))
				c.Close()
			}
		}()
	}
}
