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
		{"https://graph.example.test", StatusOK},
		{"http://localhost.:6969", StatusOK},
		{"http://helix:8080", StatusOK},
		{"http://127.42.0.1", StatusOK},
		{"http://10.255.255.254", StatusOK},
		{"http://172.16.0.1", StatusOK},
		{"http://172.31.255.254", StatusOK},
		{"http://192.168.7.2", StatusOK},
		{"http://[::1]:8080", StatusOK},
		{"http://[fd00::1]", StatusOK},
		{"http://[::ffff:192.168.7.2]", StatusOK},
		{"http://172.15.255.254", StatusWarn},
		{"http://172.32.0.1", StatusWarn},
		{"http://198.51.100.1", StatusWarn},
		{"http://[2001:db8::1]", StatusWarn},
		{"http://[::ffff:198.51.100.1]", StatusWarn},
		{"http://[fe80::1%25eth0]", StatusWarn},
		{"http://user:test-secret@graph.example.test:8080", StatusWarn},
	} {
		t.Run(tc.address, func(t *testing.T) {
			report := &Report{}
			report.checkTransport(tc.address)
			require.Len(t, report.Checks, 1)
			check := report.Checks[0]
			assert.Equal(t, "transport", check.Name)
			assert.Equal(t, tc.want, check.Status)
			assert.NotContains(t, check.Detail+check.Fix, "test-secret")
			if tc.want == StatusWarn {
				assert.Contains(t, check.Fix, "https://")
			}
		})
	}
}
