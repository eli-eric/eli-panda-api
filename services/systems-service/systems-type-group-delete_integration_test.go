//go:build neo4jintegration

// Integration tests for deleting a system type group. Same disposable Neo4j as
// systems-patch_integration_test.go (see its header for how to start it).
package systemsService

import (
	"context"
	"testing"

	"panda/apigateway/helpers"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nodeExists(t *testing.T, driver neo4j.DriverWithContext, label, uid string) bool {
	ctx := context.Background()
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer session.Close(ctx)
	res, err := session.Run(ctx, `MATCH (n) WHERE $label IN labels(n) AND n.uid = $uid RETURN count(n) AS c`,
		map[string]interface{}{"label": label, "uid": uid})
	require.NoError(t, err)
	rec, err := res.Single(ctx)
	require.NoError(t, err)
	c, _ := rec.Get("c")
	return c.(int64) > 0
}

// A group whose types no system uses yet must still be protected: DETACH DELETE on the
// group would orphan its SystemTypes (they are only reachable through their group).
func TestIntegration_DeleteSystemTypeGroup_WithUnusedTypesIsBlocked(t *testing.T) {
	svc, driver := integrationService(t)
	runCypher(t, driver, `CREATE (:SystemTypeGroup{uid: 'stg-unused', name: 'Unused group'})
		-[:CONTAINS_SYSTEM_TYPE]->(:SystemType{uid: 'st-unused-1', name: 'Unused type 1'})`)
	runCypher(t, driver, `MATCH (g:SystemTypeGroup{uid: 'stg-unused'})
		CREATE (g)-[:CONTAINS_SYSTEM_TYPE]->(:SystemType{uid: 'st-unused-2', name: 'Unused type 2'})`)

	err, related := svc.DeleteSystemTypeGroup("stg-unused")

	assert.ErrorIs(t, err, helpers.ERR_DELETE_RELATED_ITEMS)
	assert.Equal(t, []helpers.RelatedNodeLabelAmount{{Label: "SystemType", Count: 2}}, related)
	assert.True(t, nodeExists(t, driver, "SystemTypeGroup", "stg-unused"))
	assert.True(t, nodeExists(t, driver, "SystemType", "st-unused-1"))
}

func TestIntegration_DeleteSystemTypeGroup_EmptyGroupIsDeleted(t *testing.T) {
	svc, driver := integrationService(t)
	runCypher(t, driver, `CREATE (:SystemTypeGroup{uid: 'stg-empty', name: 'Empty group'})`)

	err, related := svc.DeleteSystemTypeGroup("stg-empty")

	require.NoError(t, err)
	assert.Empty(t, related)
	assert.False(t, nodeExists(t, driver, "SystemTypeGroup", "stg-empty"))
}
