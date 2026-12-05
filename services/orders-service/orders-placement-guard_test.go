package ordersService

import (
	"errors"
	"testing"

	"panda/apigateway/services/orders-service/models"

	codebookModels "panda/apigateway/services/codebook-service/models"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapOrderLineWriteError(t *testing.T) {
	assert.Nil(t, mapOrderLineWriteError(nil))
	other := errors.New("boom")
	assert.Equal(t, other, mapOrderLineWriteError(other))
	var c *OrderLinePlacementConflict
	require.ErrorAs(t, mapOrderLineWriteError(errors.New("x "+orderLineOccupiedMarker)), &c)
	assert.Equal(t, "DESTINATION_OCCUPIED", c.Code)
	require.ErrorAs(t, mapOrderLineWriteError(errors.New(orderLineContainerMarker)), &c)
	assert.Equal(t, "CONTAINER", c.Code)
}

func TestOrderLineQueriesGuardDirectPlacement(t *testing.T) {
	line := models.OrderLine{Name: "P", CatalogueUID: "ci", System: &codebookModels.Codebook{UID: "s"}}
	assert.Contains(t, InsertNewOrderOrderLineQuery("o", &line, "B", "u").Query, orderLineOccupiedMarker)
	assert.Contains(t, UpdateOrderLineQuery("o", &line, "B", "u").Query, orderLineContainerMarker)

	conflict, ok := orderLineConflict(&OrderLinePlacementConflict{Code: "CONTAINER", Msg: "m"})
	assert.True(t, ok)
	assert.Equal(t, models.OrderLineConflictResponse{Code: "CONTAINER", Message: "m"}, conflict)
	_, ok = orderLineConflict(errors.New("x"))
	assert.False(t, ok)
}
