package pandaapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakeClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	api := httptest.NewServer(handler)
	t.Cleanup(api.Close)
	baseURL, err := url.Parse(api.URL)
	require.NoError(t, err)
	return New(baseURL, time.Second)
}

func TestListZones(t *testing.T) {
	var query url.Values
	client := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/zones", r.URL.Path)
		query = r.URL.Query()
		_, _ = w.Write([]byte(`{"totalCount": 61, "data": [{"uid": "z-1", "name": "L3 laser", "code": "03",
			"defaultParentSystem": {"uid": "s-1", "name": "03 - L3 laser"}}]}`))
	})

	zones, err := client.ListZones(context.Background(), "t", "laser", 2, 50)
	require.NoError(t, err)
	assert.Equal(t, 61, zones.TotalCount)
	assert.Equal(t, []Zone{{UID: "z-1", Name: "L3 laser", Code: "03", DefaultParentSystem: &Ref{UID: "s-1", Name: "03 - L3 laser"}}}, zones.Zones)
	assert.Equal(t, "laser", query.Get("search"))
	assert.JSONEq(t, `{"page": 2, "pageSize": 50}`, query.Get("pagination"))

	_, err = client.ListZones(context.Background(), "t", "", 1, 50)
	require.NoError(t, err)
	assert.False(t, query.Has("search"))
}

func TestGetRoomCard(t *testing.T) {
	client := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/room-card/layout/location/LB.1.40", r.URL.Path)
		_, _ = w.Write([]byte(`{"uid": "rc-1", "name": "Clean room", "status": "OK", "purityClass": "ISO 7",
			"operationalState": {"uid": "os-1", "name": "In operation"},
			"location": {"uid": "l-1", "name": "LB.1.40", "code": "LB.1.40"}}`))
	})

	card, err := client.GetRoomCard(context.Background(), "t", "LB.1.40")
	require.NoError(t, err)
	assert.Equal(t, "ISO 7", card.PurityClass)
	assert.Equal(t, "In operation", card.OperationalState.Name)
	assert.Equal(t, "LB.1.40", card.Location.Code)
}

func TestGetCodebook(t *testing.T) {
	var query url.Values
	client := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/codebook/SYSTEM_TYPE", r.URL.Path)
		query = r.URL.Query()
		_, _ = w.Write([]byte(`{"metadata": {"code": "SYSTEM_TYPE", "type": "SIMPLE"}, "data": [{"uid": "t-1", "name": "Turbomolecular pump"}]}`))
	})

	codebook, err := client.GetCodebook(context.Background(), "t", "SYSTEM_TYPE", "pump", 500)
	require.NoError(t, err)
	assert.Equal(t, Codebook{Values: []CodebookValue{{UID: "t-1", Name: "Turbomolecular pump"}}}, codebook)
	assert.Equal(t, "pump", query.Get("searchText"))
	assert.Equal(t, "500", query.Get("limit"))
}

func TestGetCodebook_Autocomplete(t *testing.T) {
	client := fakeClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"metadata": {"code": "TEAM", "type": "AUTOCOMPLETE"}, "data": []}`))
	})

	codebook, err := client.GetCodebook(context.Background(), "t", "TEAM", "cerpadla", 500)
	require.NoError(t, err)
	assert.True(t, codebook.Searched)
}
