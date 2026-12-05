package systemsService

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePhysicalItemsQueryDefaults(t *testing.T) {
	f, p, err := parsePhysicalItemsQuery(url.Values{})
	require.NoError(t, err)
	assert.False(t, f.IncludeUndelivered)
	assert.Nil(t, f.SpareFor)
	assert.Nil(t, f.Container)
	assert.Equal(t, 1, p.Page)
	assert.Equal(t, 50, p.PageSize)
}

func TestParsePhysicalItemsQueryValues(t *testing.T) {
	q := url.Values{"search": {" eun1 "}, "spareFor": {"s1"}, "container": {"STOCK"}, "includeUndelivered": {"true"}, "page": {"3"}, "pageSize": {"9999"}}
	f, p, err := parsePhysicalItemsQuery(q)
	require.NoError(t, err)
	assert.Equal(t, "eun1", f.Search)
	assert.Equal(t, "s1", *f.SpareFor)
	assert.Equal(t, "STOCK", *f.Container)
	assert.True(t, f.IncludeUndelivered)
	assert.Equal(t, 3, p.Page)
	assert.Equal(t, 500, p.PageSize, "capped")
}

func TestParsePhysicalItemsQueryInvalid(t *testing.T) {
	for _, q := range []url.Values{
		{"container": {"SPARE"}},
		{"includeUndelivered": {"maybe"}},
		{"page": {"0"}},
		{"pageSize": {"x"}},
	} {
		_, _, err := parsePhysicalItemsQuery(q)
		assert.Error(t, err, q.Encode())
	}
}
