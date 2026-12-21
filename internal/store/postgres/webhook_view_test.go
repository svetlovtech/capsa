package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The view over every log: the given up is summed and failing since is the earliest moment any log began to fail —
// the home's own columns beside the cursors' rows, and exactly the home's where no cursor stands. A unit test: the
// function is pure.
func TestOverLogsSumsTheLogs(t *testing.T) {
	early := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	late := early.Add(time.Minute)
	status := 502
	for _, tc := range []struct {
		name    string
		home    *store.TokenWebhook
		cursors []store.WebhookCursor
		gave    int64
		since   *time.Time
	}{
		{name: "no webhook, no view", home: nil, cursors: []store.WebhookCursor{{GivenUp: 3, FailingSince: &early}}},
		{name: "no cursor row: the home's own", home: &store.TokenWebhook{GivenUp: 2, FailingSince: &late}, gave: 2, since: &late},
		{name: "summed, the home's moment the earlier", home: &store.TokenWebhook{GivenUp: 2, FailingSince: &early},
			cursors: []store.WebhookCursor{{GivenUp: 3}, {GivenUp: 1, FailingSince: &late}}, gave: 6, since: &early},
		{name: "summed, a base's moment the earlier", home: &store.TokenWebhook{GivenUp: 2, FailingSince: &late},
			cursors: []store.WebhookCursor{{GivenUp: 3, FailingSince: &early}}, gave: 5, since: &early},
		// The last status stays the home's own: a base's failure shows as failing since, never as the status.
		{name: "a base fails where the home does not", home: &store.TokenWebhook{GivenUp: 2, LastStatus: &status},
			cursors: []store.WebhookCursor{{GivenUp: 3, FailingSince: &late, LastStatus: &status}}, gave: 5, since: &late},
	} {
		t.Run(tc.name, func(t *testing.T) {
			overLogs(tc.home, tc.cursors)
			if tc.home == nil {
				return
			}
			require.NotNil(t, tc.home)
			assert.Equal(t, tc.gave, tc.home.GivenUp)
			if tc.since == nil {
				assert.Nil(t, tc.home.FailingSince)
				return
			}
			require.NotNil(t, tc.home.FailingSince)
			assert.True(t, tc.since.Equal(*tc.home.FailingSince))
			if tc.home.LastStatus != nil {
				assert.Same(t, &status, tc.home.LastStatus, "the last status is the home's own, never a base's")
			}
		})
	}
}
