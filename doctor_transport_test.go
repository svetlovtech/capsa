package capsa

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoctorTransport(t *testing.T) {
	for _, tc := range []struct {
		address string
		want    Status
	}{
		{"postgres://capsa@db.example.test:5432/capsa?sslmode=verify-full", StatusOK},
		{"postgres://capsa@db.example.test:5432/capsa?sslmode=verify-ca", StatusOK},
		{"postgres://capsa@localhost.:5432/capsa", StatusOK},
		{"postgres://capsa@db:5432/capsa", StatusOK},
		{"postgres://capsa@127.42.0.1:5432/capsa", StatusOK},
		{"postgres://capsa@10.255.255.254:5432/capsa", StatusOK},
		{"postgres://capsa@172.16.0.1:5432/capsa", StatusOK},
		{"postgres://capsa@172.31.255.254:5432/capsa", StatusOK},
		{"postgres://capsa@192.168.7.2:5432/capsa", StatusOK},
		{"postgres://capsa@[::1]:5432/capsa", StatusOK},
		{"postgres://capsa@[fd00::1]:5432/capsa", StatusOK},
		{"postgres://capsa@[::ffff:192.168.7.2]:5432/capsa", StatusOK},
		{"postgres://capsa@172.15.255.254:5432/capsa", StatusWarn},
		{"postgres://capsa@172.32.0.1:5432/capsa", StatusWarn},
		{"postgres://capsa@198.51.100.1:5432/capsa", StatusWarn},
		{"postgres://capsa@[2001:db8::1]:5432/capsa", StatusWarn},
		{"postgres://capsa@[::ffff:198.51.100.1]:5432/capsa", StatusWarn},
		{"postgres://capsa@[fe80::1%25eth0]:5432/capsa", StatusWarn},
		{"postgres://capsa:test-secret@db.example.test:5432/capsa", StatusWarn},
	} {
		t.Run(tc.address, func(t *testing.T) {
			report := &Report{}
			report.checkTransportDSN(tc.address)
			require.Len(t, report.Checks, 1)
			check := report.Checks[0]
			assert.Equal(t, "transport", check.Name)
			assert.Equal(t, tc.want, check.Status)
			assert.NotContains(t, check.Detail+check.Fix, "test-secret")
			if tc.want == StatusWarn {
				assert.Contains(t, check.Fix, "sslmode=verify-full")
			}
		})
	}
}
