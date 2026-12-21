//go:build neo4jintegration

// Integration tests for System.isTreeNode on the order-line "create subsystem under parent"
// paths, against a disposable Neo4j 4.4 + APOC. They wipe the database, so NEVER point them
// at a shared instance (see services/systems-service/systems-patch_integration_test.go):
//
//	PANDA_INTEGRATION_NEO4J_URI=bolt://localhost:7699 PANDA_INTEGRATION_NEO4J_PASSWORD=verifypass123 \
//	  go test -tags neo4jintegration ./services/orders-service -run Integration -v
package ordersService

import (
	"context"
	"os"
	"testing"

	"panda/apigateway/helpers"
	codebookModels "panda/apigateway/services/codebook-service/models"
	"panda/apigateway/services/orders-service/models"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ordersTreeNodeFixture = `
CREATE (f:Facility{code: 'B'})
CREATE (:User{uid: 'u-1', firstName: 'Eva', lastName: 'Editor'})
CREATE (:CatalogueCategory{uid: '` + CATALOGUE_CATEGORY_GENERAL_UID + `', name: 'General'})
CREATE (:CatalogueItem{uid: 'ci-1', name: 'Pump', catalogueNumber: 'P-1'})
CREATE (:Order{uid: 'o-1', name: 'PO-1'})-[:BELONGS_TO_FACILITY]->(f)
CREATE (:System{uid: 's-parent', name: 'Parent', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
`

func ordersIntegrationDriver(t *testing.T) neo4j.DriverWithContext {
	ctx := context.Background()
	t.Helper()
	uri := os.Getenv("PANDA_INTEGRATION_NEO4J_URI")
	if uri == "" {
		t.Skip("PANDA_INTEGRATION_NEO4J_URI not set")
	}
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth("neo4j", os.Getenv("PANDA_INTEGRATION_NEO4J_PASSWORD"), ""))
	require.NoError(t, err)
	t.Cleanup(func() { driver.Close(ctx) })
	session := driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)
	guard, err := session.Run(ctx, `OPTIONAL MATCH (m:SchemaMigration) WITH count(m) AS migrations
		OPTIONAL MATCH (n) RETURN migrations, count(n) AS nodes`, nil)
	require.NoError(t, err)
	rec, err := guard.Single(ctx)
	require.NoError(t, err)
	migrations, _ := rec.Get("migrations")
	nodes, _ := rec.Get("nodes")
	if migrations.(int64) > 0 || nodes.(int64) > 500 {
		t.Fatalf("refusing to wipe %s: looks like a real database", uri)
	}
	_, err = session.Run(ctx, `MATCH (n) DETACH DELETE n`, nil)
	require.NoError(t, err)
	_, err = session.Run(ctx, ordersTreeNodeFixture, nil)
	require.NoError(t, err)
	return driver
}

func parentTreeNodeState(t *testing.T, driver neo4j.DriverWithContext) (interface{}, int64) {
	ctx := context.Background()
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{})
	defer session.Close(ctx)
	rec, err := session.Run(ctx, `MATCH (p:System{uid: 's-parent'})
		OPTIONAL MATCH (p)-[r:WAS_UPDATED_BY]->() WHERE r.changes CONTAINS '"isTreeNode"'
		RETURN p.isTreeNode AS flag, count(r) AS audits`, nil)
	require.NoError(t, err)
	single, err := rec.Single(ctx)
	require.NoError(t, err)
	flag, _ := single.Get("flag")
	audits, _ := single.Get("audits")
	return flag, audits.(int64)
}

func TestIntegration_OrderLineUnderParentFlagsParentOnce(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(line *models.OrderLine) helpers.DatabaseQuery{
		"insert": func(line *models.OrderLine) helpers.DatabaseQuery {
			return InsertNewOrderOrderLineQuery("o-1", line, "B", "u-1")
		},
		"update": func(line *models.OrderLine) helpers.DatabaseQuery {
			return UpdateOrderLineQuery("o-1", line, "B", "u-1")
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			driver := ordersIntegrationDriver(t)
			for i := 0; i < 2; i++ {
				line := &models.OrderLine{Name: "Pump", CatalogueUID: "ci-1", ParentSystem: &codebookModels.Codebook{UID: "s-parent"}}
				q := build(line)
				session := driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
				res, err := session.Run(ctx, q.Query, q.Parameters)
				require.NoError(t, err)
				_, err = res.Consume(ctx)
				session.Close(ctx)
				require.NoError(t, err)
			}
			flag, audits := parentTreeNodeState(t, driver)
			assert.Equal(t, true, flag)
			assert.Equal(t, int64(1), audits, "second child does not re-audit")
		})
	}
}
