package dto

import (
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestAudioLedgerNotSerialized(t *testing.T) {
	k := service.APIKey{ID: 31, Key: service.AudioLedgerPrefix + "hidden"}
	u := service.User{APIKeys: []service.APIKey{k, {ID: 32, Key: "ordinary"}}}
	user := UserFromService(&u)
	require.Len(t, user.APIKeys, 1)
	require.Equal(t, "ordinary", user.APIKeys[0].Key)
	l := UsageLogFromService(&service.UsageLog{APIKeyID: k.ID, APIKey: &k})
	b, e := json.Marshal(l)
	require.NoError(t, e)
	require.NotContains(t, string(b), k.Key)
	require.Contains(t, string(b), `"api_key_id":31`)
}
