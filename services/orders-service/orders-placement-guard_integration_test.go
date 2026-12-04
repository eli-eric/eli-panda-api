//go:build neo4jintegration

// Integration tests for the order-line placement guard: an order line may only be placed into
// an empty, non-container system (see orders-tree-node_integration_test.go for the setup).
package ordersService

import (
	"errors"
	"testing"
	"time"

	"panda/apigateway/helpers"
	codebookModels "panda/apigateway/services/codebook-service/models"
	"panda/apigateway/services/orders-service/models"

	"github.com/neo4j/neo4j-go-driver/v4/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ordersGuardFixture = `
MATCH (f:Facility{code: 'B'})
CREATE (:System{uid: 's-empty', name: 'Empty', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
CREATE (full:System{uid: 's-full', name: 'Full', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
CREATE (full)-[:CONTAINS_ITEM]->(:Item{uid: 'i-old', name: 'Old'})
CREATE (stock:System{uid: 's-stock', name: 'Stock', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
CREATE (f)-[:HAS_DEFAULT_SYSTEM{purpose: 'STOCK'}]->(stock)
`

func ordersGuardService(t *testing.T) (*OrdersService, neo4j.Driver) {
	// server.go runs with Europe/Prague as time.Local; "Local" is not a zone Neo4j knows
	prague, err := time.LoadLocation("Europe/Prague")
	require.NoError(t, err)
	time.Local = prague
	driver := ordersIntegrationDriver(t)
	session := driver.NewSession(neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close()
	_, err = session.Run(ordersGuardFixture, nil)
	require.NoError(t, err)
	return &OrdersService{neo4jDriver: &driver}, driver
}

func lineInto(systemUID string) models.OrderLine {
	return models.OrderLine{Name: "Pump", CatalogueUID: "ci-1", System: &codebookModels.Codebook{UID: systemUID}}
}

func guardCode(err error) string {
	var c *OrderLinePlacementConflict
	if errors.As(err, &c) {
		return c.Code
	}
	return ""
}

func itemsIn(t *testing.T, driver neo4j.Driver, systemUID string) int64 {
	session := driver.NewSession(neo4j.SessionConfig{})
	defer session.Close()
	res, err := session.Run(`MATCH (:System{uid: $uid})-[:CONTAINS_ITEM]->(i) RETURN count(i) AS c`, map[string]interface{}{"uid": systemUID})
	require.NoError(t, err)
	rec, err := res.Single()
	require.NoError(t, err)
	return rec.Values[0].(int64)
}

func TestIntegration_OrderLineGuardOnInsert(t *testing.T) {
	svc, driver := ordersGuardService(t)

	_, err := svc.InsertNewOrder(&models.OrderDetail{Name: "PO", OrderLines: []models.OrderLine{lineInto("s-full")}}, "B", "u-1")
	assert.Equal(t, "DESTINATION_OCCUPIED", guardCode(err))
	_, err = svc.InsertNewOrder(&models.OrderDetail{Name: "PO", OrderLines: []models.OrderLine{lineInto("s-stock")}}, "B", "u-1")
	assert.Equal(t, "CONTAINER", guardCode(err))
	_, err = svc.InsertNewOrder(&models.OrderDetail{Name: "PO", OrderLines: []models.OrderLine{lineInto("s-empty"), lineInto("s-empty")}}, "B", "u-1")
	assert.Equal(t, "DESTINATION_OCCUPIED", guardCode(err), "two lines into one system")
	assert.Equal(t, int64(0), itemsIn(t, driver, "s-empty"))

	_, err = svc.InsertNewOrder(&models.OrderDetail{Name: "PO", OrderLines: []models.OrderLine{lineInto("s-empty")}}, "B", "u-1")
	require.NoError(t, err)
	assert.Equal(t, int64(1), itemsIn(t, driver, "s-empty"))
}

func TestIntegration_OrderLineGuardOnUpdateNewLine(t *testing.T) {
	svc, driver := ordersGuardService(t)
	uid, err := svc.InsertNewOrder(&models.OrderDetail{Name: "PO", OrderLines: []models.OrderLine{lineInto("s-empty")}}, "B", "u-1")
	require.NoError(t, err)
	order, err := svc.GetOrderWithOrderLinesByUid(uid, "B")
	require.NoError(t, err)

	order.OrderLines = append(order.OrderLines, lineInto("s-full"))
	err = svc.UpdateOrder(&order, "B", "u-1")
	assert.Equal(t, "DESTINATION_OCCUPIED", guardCode(err))
	assert.Equal(t, int64(1), itemsIn(t, driver, "s-full"))

	// the existing line keeps its (now occupied) system: only NEW lines are checked
	order.OrderLines = order.OrderLines[:1]
	require.NoError(t, svc.UpdateOrder(&order, "B", "u-1"))
}

func TestIntegration_OrderLineGuardInTransaction(t *testing.T) {
	_, driver := ordersGuardService(t)
	// the pre-check can be raced: the order-line query re-checks inside the write
	for name, q := range map[string]func() error{
		"insert": func() error {
			line := lineInto("s-full")
			return runQuery(driver, InsertNewOrderOrderLineQuery("o-1", &line, "B", "u-1"))
		},
		"update": func() error {
			line := lineInto("s-stock")
			return runQuery(driver, UpdateOrderLineQuery("o-1", &line, "B", "u-1"))
		},
	} {
		err := q()
		require.Error(t, err, name)
		assert.NotEmpty(t, guardCode(mapOrderLineWriteError(err)), name)
	}
}

func runQuery(driver neo4j.Driver, q helpers.DatabaseQuery) error {
	session := driver.NewSession(neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close()
	res, err := session.Run(q.Query, q.Parameters)
	if err != nil {
		return err
	}
	_, err = res.Consume()
	return err
}
