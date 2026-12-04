package systemsService

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSetDefaultSystemsPayload(t *testing.T) {
	req, err := parseSetDefaultSystemsPayload(rawBody(t, `{"stock": {"uid": "s1"}, "trash": null}`))
	require.NoError(t, err)
	require.NotNil(t, req.Stock)
	assert.Equal(t, "s1", req.Stock.Value.UID)
	require.NotNil(t, req.Trash)
	assert.Nil(t, req.Trash.Value)

	req, err = parseSetDefaultSystemsPayload(rawBody(t, `{}`))
	require.NoError(t, err)
	assert.Nil(t, req.Stock)
	assert.Nil(t, req.Trash)

	_, err = parseSetDefaultSystemsPayload(rawBody(t, `{"spare": {"uid": "s1"}}`))
	assert.Error(t, err)
	_, err = parseSetDefaultSystemsPayload(rawBody(t, `{"stock": {"uid": ""}}`))
	assert.Error(t, err)
}

func TestContainerPurposeCypher(t *testing.T) {
	assert.Contains(t, containerPurposeCypher("x"), "HAS_DEFAULT_SYSTEM]->(x)")
}
