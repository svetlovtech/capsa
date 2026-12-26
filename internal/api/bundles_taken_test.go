package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// blindRead is the store as a second request reads it before the first request's write lands: the read of
// one slug answers that nothing stands, whatever the store holds. Every other request — a write among them —
// goes to the store itself, so its refusal of the slug is the store's own.
type blindRead struct {
	store.Store
	slug string
}

func (b blindRead) GetBundle(ctx context.Context, slug string) (*store.Bundle, error) {
	if slug == b.slug {
		return nil, store.ErrNotFound
	}
	return b.Store.GetBundle(ctx, slug)
}

// The race at the door: two creations of one slug pass the service's read before either writes, and the second
// meets the store's refusal. It is answered as the refusal that came before the write is — the service's
// ErrExists, the admin route's 409, never 500 — and it names the slug the caller gave, and nothing of the
// bundle that stands.
func TestTheStoresRefusalOfATakenSlugIsAnsweredAsTheServicesOwn(t *testing.T) {
	const title = "The Base Another Request Made"
	for _, tc := range []struct {
		name string
		ask  func(t *testing.T, svc *service.Service, h http.Handler, admin string) string
	}{
		{"the service", func(t *testing.T, svc *service.Service, _ http.Handler, _ string) string {
			t.Helper()
			_, err := svc.CreateBundle(t.Context(), "admin", "kb", "", "")
			require.ErrorIs(t, err, service.ErrExists)
			return err.Error()
		}},
		{"the admin route", func(t *testing.T, _ *service.Service, h http.Handler, admin string) string {
			t.Helper()
			r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"kb"}`)
			require.Equal(t, http.StatusConflict, r.status, "never 500: %s", r.raw)
			detail, _ := r.obj()["detail"].(string)
			return detail
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, h, admin := adminOver(t, blindRead{Store: teststore.Store(t), slug: "kb"})
			first := call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":"kb","title":%q}`, title))
			require.Equal(t, http.StatusCreated, first.status, first.raw)

			// The second request reads the slug as the first did — nothing stands — and its write meets the row.
			answer := tc.ask(t, svc, h, admin)
			assert.Equal(t, "create bundle kb: create bundle: slug kb is taken", answer)
			assert.NotContains(t, answer, title)
			id, _ := first.obj()["id"].(string)
			assert.NotContains(t, answer, id)
		})
	}
}

// A token restricted to some bundles makes none. The creation is refused before the slug is read: 403 under a
// slug its restriction hides — the same status and the same words as under a slug nothing stands under — so
// the token learns nothing of the bundle under the first, not even that it stands.
func TestARestrictedTokenIsRefusedABundlesCreationUnderAnySlug(t *testing.T) {
	svc, h, _ := adminAPI(t)
	hidden, err := svc.CreateBundle(t.Context(), "admin", "kb", "The Base It May Not See", "")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "ops", "", "")
	require.NoError(t, err)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)

	answers := make([]string, 0, 2)
	for _, slug := range []string{"kb", "ghost"} {
		t.Run("under "+slug, func(t *testing.T) {
			r := call(t, h, methodPOST, "/api/admin/bundles", restricted, fmt.Sprintf(`{"slug":%q}`, slug))
			assert.Equal(t, http.StatusForbidden, r.status, r.raw)
			assert.NotContains(t, r.raw, hidden.ID)
			assert.NotContains(t, r.raw, hidden.Title)
			answers = append(answers, r.raw)
		})
	}
	assert.Equal(t, answers[0], answers[1], "a hidden slug and a free one are answered alike")
}
