package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// catalogueItemJSON is what the API returns, including fields tools must
// not pass on (images, who changed the item).
const catalogueItemJSON = `{
	"uid": "ci-1", "name": "HiPace 700", "catalogueNumber": "PM P04 000", "description": "Turbomolecular pump",
	"category": {"uid": "cat-2", "name": "Turbomolecular pumps"},
	"supplier": {"uid": "sup-1", "name": "Pfeiffer Vacuum GmbH"},
	"manufacturerUrl": "https://example.org/PMP04000", "lastUpdateTime": "2026-12-02T11:40:00Z",
	"lastUpdateBy": "Jane Doe", "miniImageUrl": ["data:image/png;base64,AAAA"],
	"details": [{"propertyGroup": "Technical", "value": "685.0",
		"property": {"uid": "p-1", "name": "Pumping speed", "type": {"code": "number"}, "unit": {"uid": "u-1", "name": "L/sec"}}}]
}`

func TestCatalogueItemsSearch(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/catalogue/items": {200, `{"totalCount": 21, "data": [` + catalogueItemJSON + `]}`},
	}, "https://panda.example.org")
	c := catalogue(s)

	res, out, err := c.search(signedIn(), nil, catalogueSearchInput{Query: " pump ", CategoryUID: "cat-1", Supplier: "pfeiffer"})
	require.NoError(t, err)
	assert.Equal(t, "Found 21 catalogue items. Showing 1–1. Ask for page 2 for more.", summaryOf(t, res, out))

	assert.Equal(t, 21, out.Total)
	assert.Equal(t, 2, out.NextPage)
	assert.Equal(t, catalogueItemSummary{
		UID: "ci-1", Name: "HiPace 700", CatalogueNumber: "PM P04 000", Description: "Turbomolecular pump",
		Category: "Turbomolecular pumps", Supplier: "Pfeiffer Vacuum GmbH",
		Properties: []property{{Group: "Technical", Name: "Pumping speed", Value: "685.0", Unit: "L/sec"}},
		URL:        "https://panda.example.org/catalogue/item/ci-1",
	}, out.Items[0])

	query := fake.lastQuery()
	assert.Equal(t, "pump", query.Get("search"))
	assert.Equal(t, "cat-1", query.Get("categoryUID"))
	assert.JSONEq(t, `[{"id": "supplier", "value": "pfeiffer"}]`, query.Get("columnFilter"))
	assert.Equal(t, "1", query.Get("page"))
	assert.Equal(t, "20", query.Get("pageSize"))

	for _, hidden := range []string{"Jane Doe", "base64"} {
		assert.NotContains(t, asJSON(t, out), hidden)
	}
}

func TestCatalogueItemGet(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/catalogue/item/ci-1": {200, catalogueItemJSON},
	}, "")

	res, out, err := catalogue(s).get(signedIn(), nil, catalogueItemInput{UID: "ci-1"})
	require.NoError(t, err)

	assert.Equal(t, "HiPace 700 (PM P04 000), category Turbomolecular pumps, supplier Pfeiffer Vacuum GmbH, 1 property.",
		summaryOf(t, res, out))
	assert.Equal(t, "2026-12-02T11:40:00Z", out.LastUpdated)
	assert.Equal(t, &ref{UID: "sup-1", Name: "Pfeiffer Vacuum GmbH"}, out.Supplier)
	assert.Equal(t, &ref{UID: "cat-2", Name: "Turbomolecular pumps"}, out.Category)
	assert.Equal(t, "https://example.org/PMP04000", out.ManufacturerURL)
	assert.Equal(t, []property{{Group: "Technical", Name: "Pumping speed", Value: "685.0", Unit: "L/sec"}}, out.Properties)
	assert.NotContains(t, asJSON(t, out), "Jane Doe")
}

func TestCatalogueItemGet_NeverChanged(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/catalogue/item/ci-1": {200, `{"uid": "ci-1", "name": "HiPace 700", "lastUpdateTime": "0001-01-01T00:00:00Z"}`},
	}, "")

	_, out, err := catalogue(s).get(signedIn(), nil, catalogueItemInput{UID: "ci-1"})
	require.NoError(t, err)
	assert.Empty(t, out.LastUpdated, "the zero time means never changed")
}

func TestCatalogueItemGet_UnknownItem(t *testing.T) {
	// The API answers an unknown item with 500, so the tool checks that the
	// API can list items.
	s, fake, logs := newSystems(t, map[string]fakeAnswer{
		"/v1/catalogue/item/nope": {500, `{"message":"Internal Server Error"}`},
		"/v1/catalogue/items":     {200, `{"totalCount": 4, "data": []}`},
	}, "")

	_, _, err := catalogue(s).get(signedIn(), nil, catalogueItemInput{UID: "nope"})
	assert.EqualError(t, err, `no catalogue item with UID "nope"`)
	assert.Empty(t, logs.String(), "an unknown item isn't an incident")
	assert.Equal(t, "1", fake.lastQuery().Get("pageSize"))

	_, _, err = catalogue(s).get(signedIn(), nil, catalogueItemInput{UID: " "})
	assert.EqualError(t, err, "uid is required")
}

func TestCatalogueItemGet_OutageIsNotNotFound(t *testing.T) {
	s, _, logs := newSystems(t, map[string]fakeAnswer{
		"/v1/catalogue/item/ci-1": {500, ``},
		"/v1/catalogue/items":     {500, ``},
	}, "")

	_, _, err := catalogue(s).get(signedIn(), nil, catalogueItemInput{UID: "ci-1"})
	assert.EqualError(t, err, "PANDA couldn't answer right now; try again later")
	assert.Contains(t, logs.String(), "PANDA API call failed")
}

func TestCatalogueItemStatistics(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/catalogue/item/ci-1": {200, catalogueItemJSON},
		"/v1/catalogue/item/ci-1/statistics": {200, `[
			{"facilityName": "ELI Beamlines", "total": 5, "inSystemPartsCount": 3, "sparePartsCount": 1, "stockItemsCount": 1},
			{"facilityName": "ELI ALPS", "total": 2, "othersCount": 2}
		]`},
	}, "")

	res, out, err := catalogue(s).statistics(signedIn(), nil, catalogueItemInput{UID: "ci-1"})
	require.NoError(t, err)

	assert.Equal(t, 7, out.TotalPieces)
	assert.Equal(t, facilityCounts{Facility: "ELI Beamlines", Total: 5, InSystems: 3, SpareParts: 1, InStock: 1}, out.ByFacility[0])
	assert.Equal(t, 2, out.ByFacility[1].Other)
	assert.Equal(t, "HiPace 700: 7 pieces, 5 at ELI Beamlines (3 in systems, 1 spare, 1 in stock); "+
		"2 at ELI ALPS (0 in systems, 0 spare, 0 in stock).", summaryOf(t, res, out))
}

func TestCatalogueItemStatistics_UnknownItem(t *testing.T) {
	// The API answers statistics of an unknown item with an empty list.
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/catalogue/item/nope":            {500, ``},
		"/v1/catalogue/items":                {200, `{"totalCount": 4, "data": []}`},
		"/v1/catalogue/item/nope/statistics": {200, `[]`},
	}, "")

	_, _, err := catalogue(s).statistics(signedIn(), nil, catalogueItemInput{UID: "nope"})
	assert.EqualError(t, err, `no catalogue item with UID "nope"`)
	assert.Empty(t, queriesTo(fake, "/v1/catalogue/item/nope/statistics"))
}

func TestCatalogueCategories(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/codebook/CATALOGUE_CATEGORY/tree": {200, `[
			{"uid": "c-0", "name": "General (unsorted)"},
			{"uid": "c-1", "name": "Vacuum", "children": [
				{"uid": "c-2", "name": "Vacuum gauges"},
				{"uid": "c-3", "name": "Turbomolecular pumps", "children": [{"uid": "c-4", "name": "Spare rotors"}]}
			]}
		]`},
	}, "")
	c := catalogue(s)

	_, all, err := c.categories(signedIn(), nil, catalogueCategoriesInput{})
	require.NoError(t, err)
	assert.Equal(t, 5, all.Total)
	assert.Equal(t, category{UID: "c-4", Name: "Spare rotors", Path: "Vacuum > Turbomolecular pumps > Spare rotors"}, all.Categories[4])

	res, vacuum, err := c.categories(signedIn(), nil, catalogueCategoriesInput{Search: "VACUUM", Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, 4, vacuum.Total, "the path matches, so subcategories of Vacuum count too")
	assert.Len(t, vacuum.Categories, 2)
	assert.True(t, vacuum.Truncated)
	assert.Equal(t, `Found 4 catalogue categories matching "VACUUM". Showing the first 2 of 4. Narrow the search or raise the limit (up to 500).`,
		summaryOf(t, res, vacuum))
}

func TestCatalogueTools_NeedSignIn(t *testing.T) {
	s, fake, _ := newSystems(t, nil, "")

	_, _, err := catalogue(s).categories(context.Background(), nil, catalogueCategoriesInput{})
	assert.True(t, errors.Is(err, errNotSignedIn))
	assert.Empty(t, fake.requests)
}
