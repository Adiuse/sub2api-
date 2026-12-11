package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestTLSProfileCacheIsolation(t *testing.T) {
	for _, mode := range []string{
		config.ConnectionPoolIsolationProxy,
		config.ConnectionPoolIsolationAccount,
		config.ConnectionPoolIsolationAccountProxy,
	} {
		t.Run(mode, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Gateway.ConnectionPoolIsolation = mode
			svc, ok := NewHTTPUpstream(cfg).(*httpUpstreamService)
			require.True(t, ok, "NewHTTPUpstream should return the repository implementation")

			t.Cleanup(func() {
				for _, entry := range svc.clients {
					entry.client.CloseIdleConnections()
				}
			})

			get := func(p *tlsfingerprint.Profile, id int64) *upstreamClientEntry {
				t.Helper()
				entry, err := svc.getClientEntryWithTLS(
					"", id, 1, p,
					service.HTTPUpstreamProfileDefault,
					false, false,
				)
				require.NoError(t, err)
				return entry
			}

			a := &tlsfingerprint.Profile{
				Name:         "same-profile",
				CipherSuites: []uint16{0x1301},
			}

			b := &tlsfingerprint.Profile{
				Name:         "same-profile",
				CipherSuites: []uint16{0x1302},
			}

			first := get(a, 1)
			require.Same(t, first, get(a, 1))

			second := get(b, 1)
			require.NotSame(t, first, second)

			a.CipherSuites[0] = 0x1303
			third := get(a, 1)

			require.NotSame(t, first, third)
			require.NotSame(t, second, third)
			require.Same(t, third, get(a, 1))

			require.NotSame(t, third, get(b, 2))

			normal, err := svc.getOrCreateClient("", 1, 1)
			require.NoError(t, err)
			require.NotSame(t, normal, third)
		})
	}
}
