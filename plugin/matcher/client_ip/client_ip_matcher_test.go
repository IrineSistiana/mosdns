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

package client_ip

import (
	"context"
	"net/netip"
	"testing"

	"github.com/IrineSistiana/mosdns/v5/coremain"
	"github.com/IrineSistiana/mosdns/v5/pkg/query_context"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
)

func TestClientIPMatcher_IPv6Zone(t *testing.T) {
	m := coremain.NewTestMosdnsWithPlugins(map[string]any{})
	matcher, err := QuickSetup(coremain.NewBP("test", m), "fe80::/32")
	require.NoError(t, err)

	qCtx := query_context.NewContext(new(dns.Msg))
	qCtx.ServerMeta = query_context.ServerMeta{ClientAddr: netip.MustParseAddr("fe80::1%eth0")}
	matched, err := matcher.Match(context.Background(), qCtx)
	require.NoError(t, err)
	require.True(t, matched)
}
