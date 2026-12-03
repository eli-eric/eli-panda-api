package systemsService

import (
	"encoding/json"
	"testing"

	"panda/apigateway/services/systems-service/models"

	"github.com/stretchr/testify/assert"
)

func TestGetSystemDetailQuery_ProjectsCatalogueDescription(t *testing.T) {
	query := GetSystemDetailQuery("sys-uid", "FAC")

	assert.Equal(t, "system", query.ReturnAlias)
	assert.Contains(t, query.Query, "description: ci.description")
	assert.Equal(t, "sys-uid", query.Parameters["uid"])
	assert.Equal(t, "FAC", query.Parameters["facilityCode"])
}

func TestSystemDetailCatalogueItem_SerializesDescription(t *testing.T) {
	description := "Vacuum pump, 230 V"
	payload, err := json.Marshal(models.SystemDetailCatalogueItem{UID: "ci-1", Name: "Pump", Description: &description})

	assert.NoError(t, err)
	assert.Contains(t, string(payload), `"description":"Vacuum pump, 230 V"`)

	payload, err = json.Marshal(models.SystemDetailCatalogueItem{UID: "ci-1", Name: "Pump"})
	assert.NoError(t, err)
	assert.Contains(t, string(payload), `"description":null`)
}
