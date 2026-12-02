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
	client := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/zones", r.URL.Path)
		_, _ = w.Write([]byte(`{"totalCount": 1, "data": [{"uid": "z-1", "name": "L3 laser", "code": "03",
			"defaultParentSystem": {"uid": "s-1", "name": "03 - L3 laser"}}]}`))
	})

	zones, err := client.ListZones(context.Background(), "t")
	require.NoError(t, err)
	assert.Equal(t, []Zone{{UID: "z-1", Name: "L3 laser", Code: "03", DefaultParentSystem: &Ref{UID: "s-1", Name: "03 - L3 laser"}}}, zones)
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
		_, _ = w.Write([]byte(`{"metadata": {"code": "SYSTEM_TYPE"}, "data": [{"uid": "t-1", "name": "Turbomolecular pump"}]}`))
	})

	values, err := client.GetCodebook(context.Background(), "t", "SYSTEM_TYPE", "pump", 500)
	require.NoError(t, err)
	assert.Equal(t, []CodebookValue{{UID: "t-1", Name: "Turbomolecular pump"}}, values)
	assert.Equal(t, "pump", query.Get("searchText"))
	assert.Equal(t, "500", query.Get("limit"))
}
