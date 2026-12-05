//go:build neo4jintegration

// Integration tests for the per-facility Stock/Trash containers (see the header of
// systems-patch_integration_test.go for the disposable Neo4j).
package systemsService

import (
	"testing"

	"panda/apigateway/services/systems-service/models"

	"github.com/neo4j/neo4j-go-driver/v4/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containersFixture = `
MATCH (f:Facility{code: 'B'})
MATCH (root:System{uid: 's-root'})
CREATE (fa:Facility{code: 'A', name: 'Other facility'})
CREATE (stock:System{uid: 's-stock', name: 'Stock', systemCode: 'STK', systemLevel: 'KEY_SYSTEMS', deleted: false, isTreeNode: true})-[:BELONGS_TO_FACILITY]->(f)
CREATE (trash:System{uid: 's-trash', name: 'Trash', systemLevel: 'TECHNOLOGY_UNIT', deleted: false, isTreeNode: true})-[:BELONGS_TO_FACILITY]->(f)
CREATE (root)-[:HAS_SUBSYSTEM]->(stock)
CREATE (root)-[:HAS_SUBSYSTEM]->(trash)
CREATE (:System{uid: 's-gone', name: 'Gone', deleted: true})-[:BELONGS_TO_FACILITY]->(f)
CREATE (:System{uid: 's-foreign', name: 'Foreign', deleted: false})-[:BELONGS_TO_FACILITY]->(fa)
`

func seed(t *testing.T, driver neo4j.Driver, cypher string) {
	t.Helper()
	session := driver.NewSession(neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close()
	_, err := session.Run(cypher, nil)
	require.NoError(t, err)
}

func containersService(t *testing.T) (*SystemsService, neo4j.Driver) {
	svc, driver := integrationService(t)
	seed(t, driver, containersFixture)
	return svc, driver
}

func refUID(uid string) *models.Optional[models.UIDRef] {
	return &models.Optional[models.UIDRef]{Value: &models.UIDRef{UID: uid}}
}

func TestIntegration_DefaultSystemsGetEmpty(t *testing.T) {
	svc, _ := containersService(t)
	got, err := svc.GetFacilityDefaultSystems("B")
	require.NoError(t, err)
	assert.Nil(t, got.Stock)
	assert.Nil(t, got.Trash)
}

func TestIntegration_DefaultSystemsSetGetClearAndAudit(t *testing.T) {
	svc, driver := containersService(t)

	got, err := svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{
		Stock: refUID("s-stock"), Trash: refUID("s-trash"),
	})
	require.NoError(t, err)
	require.NotNil(t, got.Stock)
	assert.Equal(t, "s-stock", got.Stock.UID)
	assert.Equal(t, "Stock", got.Stock.Name)
	assert.Equal(t, "STK", *got.Stock.SystemCode)
	assert.Equal(t, "s-trash", got.Trash.UID)

	read, err := svc.GetFacilityDefaultSystems("B")
	require.NoError(t, err)
	assert.Equal(t, got, read)

	// facility audit
	session := driver.NewSession(neo4j.SessionConfig{})
	defer session.Close()
	res, err := session.Run(`MATCH (:Facility{code: 'B'})-[r:WAS_UPDATED_BY]->(:User{uid: 'u-editor'}) RETURN r.changes AS c ORDER BY r.at`, nil)
	require.NoError(t, err)
	recs, err := res.Collect()
	require.NoError(t, err)
	require.Len(t, recs, 1)
	changes := decodeChanges(t, map[string]interface{}{"changes": recs[0].Values[0]})
	require.Len(t, changes, 2)
	assert.Equal(t, "stockSystem", changes[0]["field"])
	assert.Equal(t, "trashSystem", changes[1]["field"])

	// absent key = unchanged, null = clear
	got, err = svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Trash: &models.Optional[models.UIDRef]{}})
	require.NoError(t, err)
	assert.Equal(t, "s-stock", got.Stock.UID)
	assert.Nil(t, got.Trash)

	// re-sending the same values is a no-op (no extra audit)
	_, err = svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Stock: refUID("s-stock")})
	require.NoError(t, err)
	res, err = session.Run(`MATCH (:Facility{code: 'B'})-[r:WAS_UPDATED_BY]->() RETURN count(r) AS c`, nil)
	require.NoError(t, err)
	single, err := res.Single()
	require.NoError(t, err)
	assert.Equal(t, int64(2), single.Values[0])
}

func TestIntegration_DefaultSystemsValidation(t *testing.T) {
	svc, driver := containersService(t)
	var ve *ValidationError

	for name, uid := range map[string]string{"deleted": "s-gone", "other facility": "s-foreign", "missing": "nope", "holds item": "s-ks"} {
		_, err := svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Stock: refUID(uid)})
		assert.ErrorAs(t, err, &ve, name)
	}
	_, err := svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Stock: refUID("s-stock"), Trash: refUID("s-stock")})
	assert.ErrorAs(t, err, &ve, "stock and trash must differ")

	got, err := svc.GetFacilityDefaultSystems("B")
	require.NoError(t, err)
	assert.Nil(t, got.Stock, "failed writes leave nothing behind")
	_ = driver
}

func TestIntegration_ContainerFlagInDetailAndHierarchy(t *testing.T) {
	svc, _ := containersService(t)
	_, err := svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Stock: refUID("s-stock"), Trash: refUID("s-trash")})
	require.NoError(t, err)

	d, err := svc.GetSystemDetail("s-stock", "B")
	require.NoError(t, err)
	require.NotNil(t, d.IsContainer)
	assert.Equal(t, "STOCK", *d.IsContainer)
	d, err = svc.GetSystemDetail("s-ks", "B")
	require.NoError(t, err)
	assert.Nil(t, d.IsContainer)

	tree, err := svc.GetSystemsHierarchy("B")
	require.NoError(t, err)
	found := map[string]*string{}
	var walk func(nodes []models.SystemHierarchyNode)
	walk = func(nodes []models.SystemHierarchyNode) {
		for _, n := range nodes {
			found[n.UID] = n.IsContainer
			walk(n.Children)
		}
	}
	walk(tree)
	require.Contains(t, found, "s-stock")
	require.NotNil(t, found["s-trash"])
	assert.Equal(t, "TRASH", *found["s-trash"])
	assert.Nil(t, found["s-root"])
}

func TestIntegration_DeleteConfiguredContainerConflicts(t *testing.T) {
	svc, _ := containersService(t)
	_, err := svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Trash: refUID("s-trash")})
	require.NoError(t, err)

	err = svc.DeleteSystemRecursive("s-trash", "u-editor")
	assert.ErrorIs(t, err, ErrContainerProtected)
	err = svc.DeleteSystemRecursive("s-root", "u-editor")
	assert.ErrorIs(t, err, ErrContainerProtected, "an ancestor of a container cannot be deleted either")

	// an unconfigured container candidate deletes normally
	require.NoError(t, svc.DeleteSystemRecursive("s-stock", "u-editor"))
}

func TestIntegration_DefaultSystemsLevelRules(t *testing.T) {
	svc, _ := containersService(t)
	var ve *ValidationError
	// a TECHNOLOGY_UNIT does not allow SUBSYSTEMS_AND_PARTS children -> no Stock
	_, err := svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Stock: refUID("s-tu")})
	assert.ErrorAs(t, err, &ve)
	// a SYSTEM_DOMAIN does not allow TRASH children -> no Trash
	_, err = svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Trash: refUID("s-root")})
	assert.ErrorAs(t, err, &ve)
	// TECHNOLOGY_UNIT allows TRASH, KEY_SYSTEMS allows SUBSYSTEMS_AND_PARTS
	_, err = svc.SetFacilityDefaultSystems("B", "u-editor", &models.SetDefaultSystemsRequest{Stock: refUID("s-stock"), Trash: refUID("s-tu")})
	require.NoError(t, err)
}
