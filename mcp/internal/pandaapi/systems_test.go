package pandaapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSystemsQueryFilters(t *testing.T) {
	for name, tc := range map[string]struct {
		query SystemsQuery
		want  string
	}{
		"text only is no filter": {
			SystemsQuery{Text: "pump"}, `null`,
		},
		"codebook filters carry an empty name": {
			SystemsQuery{ZoneUID: "z-1", LocationUID: "l-1"},
			`[{"id":"zone","value":{"uid":"z-1","name":""}},{"id":"location","value":{"uid":"l-1","name":""}}]`,
		},
		"text becomes a name filter next to other filters": {
			SystemsQuery{Text: "pump", SystemTypeUID: "t-1"},
			`[{"id":"systemType","value":{"uid":"t-1","name":""}},{"id":"name","value":"pump"}]`,
		},
		"eun": {
			SystemsQuery{EUN: "E-1001"}, `[{"id":"eun","value":"E-1001"}]`,
		},
		"code, levels and within": {
			SystemsQuery{SystemCode: "L3", SystemLevels: []string{"KEY_SYSTEMS"}, WithinUID: "p-1"},
			`[{"id":"parentSystem","value":{"uid":"p-1","name":""}},{"id":"systemCode","value":"L3"},{"id":"systemLevel","value":["KEY_SYSTEMS"]}]`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(tc.query.filters())
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}

func TestSearchSystems_Request(t *testing.T) {
	var got url.Values
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/systems", r.URL.Path)
		assert.Equal(t, "Bearer user-token", r.Header.Get("Authorization"))
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"totalCount": 1, "data": [{"uid": "s-1", "name": "Pump"}]}`))
	}))
	t.Cleanup(api.Close)
	baseURL, _ := url.Parse(api.URL)
	client := New(baseURL, time.Second)

	page, err := client.SearchSystems(context.Background(), "user-token", SystemsQuery{Text: "pump", Page: 2, PageSize: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, page.TotalCount)
	assert.Equal(t, "Pump", page.Systems[0].Name)
	assert.Equal(t, "pump", got.Get("search"), "text without filters is a full-text search")
	assert.JSONEq(t, `{"page": 2, "pageSize": 10}`, got.Get("pagination"))
	assert.Empty(t, got.Get("columnFilter"))

	_, err = client.SearchSystems(context.Background(), "user-token", SystemsQuery{Text: "pump", ZoneUID: "z-1", Page: 1, PageSize: 10})
	require.NoError(t, err)
	assert.Empty(t, got.Get("search"), "with filters the API ignores search, so it isn't sent")
	assert.Contains(t, got.Get("columnFilter"), `"id":"name","value":"pump"`)
}

func TestGetSystem_PathEscapesUID(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/system/a%2Fb", r.URL.EscapedPath())
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(api.Close)
	baseURL, _ := url.Parse(api.URL)

	_, err := New(baseURL, time.Second).GetSystem(context.Background(), "t", "a/b")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestGetJSON_StatusErrors(t *testing.T) {
	for status, want := range map[int]error{
		http.StatusUnauthorized: ErrUnauthorized,
		http.StatusForbidden:    ErrForbidden,
		http.StatusNotFound:     ErrNotFound,
		http.StatusBadGateway:   ErrServerError,
	} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		baseURL, _ := url.Parse(api.URL)
		_, err := New(baseURL, time.Second).GetSystemHistory(context.Background(), "t", "s-1")
		assert.ErrorIs(t, err, want, status)
		api.Close()
	}
}

func TestSearchText(t *testing.T) {
	for in, want := range map[string]string{
		"pump":                      "pump",
		"  turbo   pump ":           "turbo pump",
		"L3-VAC-TP01":               "L3 VAC TP01",
		`(pump) AND "turbo"~2 :*`:   "pump AND turbo 2",
		"čerpadlo 1.5_kW":           "čerpadlo 1.5_kW",
		"field:value OR /regex/ \\": "field value OR regex",
		"-+&|!{}[]^\"~*?:/":         "",
	} {
		assert.Equal(t, want, SearchText(in), in)
	}
}

func TestSearchSystems_CleansFullTextSearch(t *testing.T) {
	var got url.Values
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"totalCount": 0, "data": []}`))
	}))
	t.Cleanup(api.Close)
	baseURL, _ := url.Parse(api.URL)
	client := New(baseURL, time.Second)

	_, err := client.SearchSystems(context.Background(), "t", SystemsQuery{Text: "L3-VAC (TP01)", Page: 1, PageSize: 10})
	require.NoError(t, err)
	assert.Equal(t, "L3 VAC TP01", got.Get("search"))

	_, err = client.SearchSystems(context.Background(), "t", SystemsQuery{Text: "--", Page: 1, PageSize: 10})
	require.NoError(t, err)
	assert.False(t, got.Has("search"), "nothing searchable is not sent")
}
