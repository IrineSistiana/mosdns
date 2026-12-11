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
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
 * General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package fallback

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/IrineSistiana/mosdns/v5/pkg/query_context"
	"github.com/IrineSistiana/mosdns/v5/plugin/executable/ecs_handler"
	"github.com/IrineSistiana/mosdns/v5/plugin/executable/sequence"
	"github.com/miekg/dns"
	"go.uber.org/zap"
)

func TestFallbackPreservesWinningBranchECS(t *testing.T) {
	ecs, err := ecs_handler.NewHandler(ecs_handler.Args{Forward: true})
	if err != nil {
		t.Fatal(err)
	}
	subnet := &dns.EDNS0_SUBNET{
		Code: dns.EDNS0SUBNET, Family: 1, SourceNetmask: 24, Address: net.IPv4(192, 0, 2, 0),
	}
	reply := sequence.ExecutableFunc(func(_ context.Context, qCtx *query_context.Context) error {
		opts := qCtx.QOpt().Option
		if len(opts) != 1 || opts[0].String() != subnet.String() {
			return fmt.Errorf("upstream query ECS = %v, want %v", opts, subnet)
		}
		r := new(dns.Msg).SetReply(qCtx.Q()).SetEdns0(1232, false)
		ack := *subnet
		ack.SourceScope = 24
		r.IsEdns0().Option = []dns.EDNS0{&ack}
		qCtx.SetResponse(r)
		return nil
	})
	withECS := sequence.ExecutableFunc(func(ctx context.Context, qCtx *query_context.Context) error {
		next := sequence.NewChainWalker([]*sequence.ChainNode{{E: reply}}, nil)
		return ecs.Exec(ctx, qCtx, next)
	})
	noResponse := sequence.ExecutableFunc(func(context.Context, *query_context.Context) error { return nil })

	for _, tc := range []struct {
		name               string
		primary, secondary sequence.Executable
	}{
		{"primary", withECS, noResponse},
		{"secondary", noResponse, withECS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fallback{
				logger:               zap.NewNop(),
				primary:              tc.primary,
				secondary:            tc.secondary,
				fastFallbackDuration: time.Hour,
			}
			q := new(dns.Msg).SetQuestion("example.org.", dns.TypeA).SetEdns0(1232, false)
			q.IsEdns0().Option = []dns.EDNS0{subnet}
			qCtx := query_context.NewContext(q)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := f.Exec(ctx, qCtx); err != nil {
				t.Fatal(err)
			}
			if qCtx.R() == nil {
				t.Fatal("fallback did not return a response")
			}
			for _, opt := range []struct {
				name string
				rr   *dns.OPT
				want uint8
			}{
				{"client response", qCtx.RespOpt(), 24},
				{"upstream response", qCtx.UpstreamOpt(), 24},
				{"upstream query", qCtx.QOpt(), 0},
			} {
				want := *subnet
				want.SourceScope = opt.want
				if opt.rr == nil || len(opt.rr.Option) != 1 || opt.rr.Option[0].String() != want.String() {
					t.Errorf("%s OPT = %v, want ECS %s", opt.name, opt.rr, &want)
				}
			}
		})
	}
}
