package server

import (
	"context"
	"net/netip"

	"github.com/miekg/dns"
)

// Handler processes DNS requests and may be called concurrently. It should
// return an appropriate DNS error response, such as SERVFAIL, on failure.
// A nil response drops the request: UDP sends nothing, TCP closes the
// connection, DoH returns HTTP 500, and DoQ closes the stream.
type Handler interface {
	Handle(ctx context.Context, q *dns.Msg, meta QueryMeta) (resp *dns.Msg)
}

type QueryMeta struct {
	FromUDP bool

	// Optional
	ClientAddr netip.Addr
	ServerName string
	UrlPath    string
}
