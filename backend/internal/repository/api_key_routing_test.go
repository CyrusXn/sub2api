package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestKeyRoutingSQLite(t *testing.T) {
	ctx := context.Background()
	repo, client := newAPIKeyRepoSQLite(t)
	user := mustCreateAPIKeyRepoUser(t, ctx, client, "route@example.test")
	g, err := client.Group.Create().SetName("route").SetPlatform(service.PlatformOpenAI).Save(ctx)
	require.NoError(t, err)
	manual := &service.APIKeyRouting{Mode: "manual", GroupIDs: []int64{g.ID, 42}}
	k := &service.APIKey{UserID: user.ID, GroupID: &g.ID, Name: "route", Key: t.Name(), Status: service.StatusActive, Routing: manual}
	require.NoError(t, repo.Create(ctx, k))
	check := func(expected *service.APIKeyRouting) {
		t.Helper()
		stored, e := repo.GetByID(ctx, k.ID)
		require.NoError(t, e)
		require.Equal(t, expected, stored.Routing)
		auth, e := repo.GetByKeyForAuth(ctx, k.Key)
		require.NoError(t, e)
		require.Equal(t, expected, auth.Routing)
	}
	check(manual)
	k.Name, k.Routing = "renamed", nil
	require.NoError(t, repo.Update(ctx, k, service.APIKeyUpdateFields{Name: true}))
	check(manual)
	zero := 0.
	k.Routing = &service.APIKeyRouting{Mode: "smart", Preference: "fast", MinRate: &zero, RequiredModels: []string{"a", "b"}, ExcludedGroupIDs: []int64{42}, FallbackGroupID: &g.ID}
	require.NoError(t, repo.Update(ctx, k, service.APIKeyUpdateFields{GroupID: true}))
	check(k.Routing)
	k.Routing = nil
	require.NoError(t, repo.Update(ctx, k, service.APIKeyUpdateFields{GroupID: true}))
	check(nil)
}
