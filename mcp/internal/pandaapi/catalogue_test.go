package pandaapi

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchCatalogueItems_Request(t *testing.T) {
	var query url.Values
	client := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/catalogue/items", r.URL.Path)
		query = r.URL.Query()
		_, _ = w.Write([]byte(`{"totalCount": 1, "data": [{"uid": "ci-1", "name": "HiPace 700",
			"details": [{"propertyGroup": "Technical", "value": 685, "property": {"name": "Pumping speed", "unit": {"name": "L/sec"}}}]}]}`))
	})

	page, err := client.SearchCatalogueItems(context.Background(), "t", CatalogueQuery{Text: "pump", CategoryUID: "c-1", Supplier: "pfeiffer", Page: 2, PageSize: 10})
	require.NoError(t, err)

	assert.Equal(t, "Pumping speed", page.Items[0].Properties[0].Property.Name)
	assert.Equal(t, "L/sec", page.Items[0].Properties[0].Property.Unit.Name)
	assert.Equal(t, "pump", query.Get("search"))
	assert.Equal(t, "c-1", query.Get("categoryUID"))
	assert.Equal(t, "2", query.Get("page"))
	assert.Equal(t, "10", query.Get("pageSize"))
	assert.JSONEq(t, `[{"id": "supplier", "value": "pfeiffer"}]`, query.Get("columnFilter"))

	_, err = client.SearchCatalogueItems(context.Background(), "t", CatalogueQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	assert.False(t, query.Has("search") || query.Has("categoryUID") || query.Has("columnFilter"), "empty filters aren't sent")
}

func TestCatalogueCalls(t *testing.T) {
	client := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/catalogue/item/ci-1/statistics":
			_, _ = w.Write([]byte(`[{"facilityName": "ELI Beamlines", "total": 3, "inSystemPartsCount": 2}]`))
		case "/v1/codebook/CATALOGUE_CATEGORY/tree":
			_, _ = w.Write([]byte(`[{"uid": "c-1", "name": "Vacuum", "children": [{"uid": "c-2", "name": "Vacuum gauges"}]}]`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	ctx := context.Background()

	stats, err := client.GetCatalogueItemStatistics(ctx, "t", "ci-1")
	require.NoError(t, err)
	assert.Equal(t, []CatalogueItemStatistics{{Facility: "ELI Beamlines", Total: 3, InSystems: 2}}, stats)

	tree, err := client.GetCatalogueCategoryTree(ctx, "t")
	require.NoError(t, err)
	assert.Equal(t, "Vacuum gauges", tree[0].Children[0].Name)

	_, err = client.GetCatalogueItem(ctx, "t", "unknown")
	assert.ErrorIs(t, err, ErrServerError, "the API answers an unknown item with 500")
}
