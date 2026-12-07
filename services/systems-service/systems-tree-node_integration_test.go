//go:build neo4jintegration

// Integration tests for the System.isTreeNode flag. Same disposable Neo4j as
// systems-patch_integration_test.go (see its header for how to start it).
package systemsService

import (
	"context"
	"testing"
	"time"

	"panda/apigateway/helpers"
	codebookModels "panda/apigateway/services/codebook-service/models"
	"panda/apigateway/services/systems-service/models"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runCypher(t *testing.T, driver neo4j.DriverWithContext, cypher string) {
	ctx := context.Background()
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)
	res, err := session.Run(ctx, cypher, nil)
	require.NoError(t, err)
	// Consume so the write is committed before the service under test reads it (driver v5).
	_, err = res.Consume(ctx)
	require.NoError(t, err)
}

func findHierarchyNode(nodes []models.SystemHierarchyNode, uid string) *models.SystemHierarchyNode {
	for i := range nodes {
		if nodes[i].UID == uid {
			return &nodes[i]
		}
		if found := findHierarchyNode(nodes[i].Children, uid); found != nil {
			return found
		}
	}
	return nil
}

func leafUIDs(t *testing.T, svc *SystemsService, parentUID string) []string {
	t.Helper()
	res, err := svc.GetSystemLeavesByParentUID(parentUID, "B", "", nil, nil, nil, false)
	require.NoError(t, err)
	uids := []string{}
	for _, s := range res.Data {
		uids = append(uids, s.UID)
	}
	return uids
}

func TestIntegration_TreeNode_EmptyFlaggedChildIsInTreeNotInLeaves(t *testing.T) {
	svc, driver := integrationService(t)
	runCypher(t, driver, `MATCH (tu:System{uid: 's-tu'}), (f:Facility{code: 'B'})
		CREATE (tu)-[:HAS_SUBSYSTEM]->(:System{uid: 's-folder', name: 'Folder', deleted: false, isTreeNode: true})-[:BELONGS_TO_FACILITY]->(f)`)

	tree, err := svc.GetSystemsHierarchy("B")
	require.NoError(t, err)
	tu := findHierarchyNode(tree, "s-tu")
	require.NotNil(t, tu)
	require.NotNil(t, findHierarchyNode(tu.Children, "s-folder"), "empty flagged child is a tree node")
	assert.Nil(t, findHierarchyNode(tree, "s-ks"), "unflagged childless system stays a leaf")

	assert.ElementsMatch(t, []string{"s-ks", "s-spare"}, leafUIDs(t, svc, "s-tu"))
	count, err := svc.GetSystemLeavesByParentUIDCount("s-tu", "B", "", nil, false)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestIntegration_TreeNode_OnlyDeletedChildrenIsNotTreeNode(t *testing.T) {
	svc, driver := integrationService(t)
	runCypher(t, driver, `MATCH (root:System{uid: 's-root'}), (f:Facility{code: 'B'})
		CREATE (root)-[:HAS_SUBSYSTEM]->(x:System{uid: 's-x', name: 'X', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
		CREATE (x)-[:HAS_SUBSYSTEM]->(:System{uid: 's-x-gone', name: 'Gone', deleted: true})-[:BELONGS_TO_FACILITY]->(f)`)

	tree, err := svc.GetSystemsHierarchy("B")
	require.NoError(t, err)
	assert.Nil(t, findHierarchyNode(tree, "s-x"))
	assert.Contains(t, leafUIDs(t, svc, "s-root"), "s-x")
	assert.True(t, findHierarchyNode(tree, "s-root").HasLeafChildren, "s-x is a direct leaf of s-root")
}

func TestIntegration_TreeNode_DetailDefaultsToFalse(t *testing.T) {
	svc, _ := integrationService(t)

	d, err := svc.GetSystemDetail("s-tu", "B")
	require.NoError(t, err)
	assert.False(t, d.IsTreeNode, "missing property reads as false")
}

func TestIntegration_TreeNode_PatchFalseWithChildrenIs400(t *testing.T) {
	svc, driver := integrationService(t)
	runCypher(t, driver, `MATCH (tu:System{uid: 's-tu'}) SET tu.isTreeNode = true`)

	no := false
	_, err := svc.PatchSystem("s-tu", "B", "u-owner", &models.PatchSystemFields{IsTreeNode: &no})
	var ve *ValidationError
	assert.ErrorAs(t, err, &ve)
	d, err := svc.GetSystemDetail("s-tu", "B")
	require.NoError(t, err)
	assert.True(t, d.IsTreeNode)
}

func TestIntegration_TreeNode_PatchWithoutChildrenIsAudited(t *testing.T) {
	svc, driver := integrationService(t)

	tu, err := svc.GetSystemDetail("s-tu", "B")
	require.NoError(t, err)
	yes, no := true, false
	d, err := svc.PatchSystem("s-ks", "B", "u-owner", &models.PatchSystemFields{IsTreeNode: &yes})
	require.NoError(t, err)
	assert.True(t, d.IsTreeNode)
	changes := decodeChanges(t, lastAudit(t, driver, "s-ks"))
	require.Len(t, changes, 1)
	assert.Equal(t, map[string]interface{}{"field": "isTreeNode", "type": "boolean", "oldValue": false, "newValue": true}, changes[0])

	// re-sending the current value is a no-op
	same, err := svc.PatchSystem("s-ks", "B", "u-owner", &models.PatchSystemFields{IsTreeNode: &yes})
	require.NoError(t, err)
	assert.True(t, same.LastUpdateTime.Equal(*d.LastUpdateTime))

	// stale token rejected, current token accepted
	_, err = svc.PatchSystem("s-ks", "B", "u-owner", &models.PatchSystemFields{
		Token: models.PatchToken{Present: true, Value: tu.LastUpdateTime}, IsTreeNode: &no,
	})
	assert.ErrorIs(t, err, ErrStaleSystem)
	d, err = svc.PatchSystem("s-ks", "B", "u-owner", &models.PatchSystemFields{
		Token: models.PatchToken{Present: true, Value: d.LastUpdateTime}, IsTreeNode: &no,
	})
	require.NoError(t, err)
	assert.False(t, d.IsTreeNode)
	changes = decodeChanges(t, lastAudit(t, driver, "s-ks"))
	assert.Equal(t, true, changes[0]["oldValue"])
	assert.Equal(t, false, changes[0]["newValue"])
}

func TestIntegration_TreeNode_WriteGuardRejectsClearWithChildren(t *testing.T) {
	ctx := context.Background()
	_, driver := integrationService(t)

	// simulate a child added between the pre-check read and the write
	plan := newPatchPlan()
	plan.scalars["isTreeNode"] = false
	tok := time.Date(2026, 1, 1, 10, 0, 0, 123456789, time.UTC)
	session := driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)
	_, err := helpers.WriteNeo4jAndReturnSingleValue[string](session, PatchSystemQuery("s-tu", "B", "u-owner", &tok, plan, nil, "[]", false))
	var ve *ValidationError
	assert.ErrorAs(t, mapWriteError(err), &ve)
}

func TestIntegration_TreeNode_CreateSubsystemFlagsParentWithAudit(t *testing.T) {
	svc, driver := integrationService(t)

	yes := true
	child, err := svc.CreateSubsystem("s-ks", "B", "u-editor", &models.CreateSubsystemRequest{Name: "Folder", SystemLevel: "KEY_SYSTEMS", IsTreeNode: &yes})
	require.NoError(t, err)
	assert.True(t, child.IsTreeNode, "explicit flag on the new system")

	parent, err := svc.GetSystemDetail("s-ks", "B")
	require.NoError(t, err)
	assert.True(t, parent.IsTreeNode)
	audit := lastAudit(t, driver, "s-ks")
	assert.Equal(t, "UPDATE", audit["action"])
	assert.Equal(t, true, audit["outside"], "editor is outside s-ks responsibility")
	assert.Equal(t, []map[string]interface{}{{"field": "isTreeNode", "type": "boolean", "oldValue": false, "newValue": true}}, decodeChanges(t, audit))

	// already flagged: no second parent audit
	plain, err := svc.CreateSubsystem("s-ks", "B", "u-editor", &models.CreateSubsystemRequest{Name: "Leaf", SystemLevel: "KEY_SYSTEMS"})
	require.NoError(t, err)
	assert.False(t, plain.IsTreeNode, "new systems default to leaf")
	assert.Equal(t, int64(1), countTreeNodeAudits(t, driver, "s-ks"))
}

func TestIntegration_TreeNode_CreateSystemAcceptsFlag(t *testing.T) {
	svc, driver := integrationService(t)

	name, level, yes := "Root folder", "SYSTEM_DOMAIN", true
	root, err := svc.CreateSystem("B", "u-editor", &models.CreateSystemFields{Fields: models.PatchSystemFields{
		Name: &name, SystemLevel: &models.Optional[string]{Value: &level}, IsTreeNode: &yes,
	}})
	require.NoError(t, err)
	assert.True(t, root.IsTreeNode)

	parent := "s-tu"
	childName, childLevel := "Child", "KEY_SYSTEMS"
	_, err = svc.CreateSystem("B", "u-owner", &models.CreateSystemFields{ParentUID: &parent, Fields: models.PatchSystemFields{
		Name: &childName, SystemLevel: &models.Optional[string]{Value: &childLevel},
	}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), countTreeNodeAudits(t, driver, "s-tu"))
	assert.Nil(t, lastAudit(t, driver, "s-tu")["outside"], "owner is responsible for s-tu")
}

// countTreeNodeAudits counts audit edges on uid whose changes mention isTreeNode.
func countTreeNodeAudits(t *testing.T, driver neo4j.DriverWithContext, uid string) int64 {
	ctx := context.Background()
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{})
	defer session.Close(ctx)
	rec, err := session.Run(ctx, `MATCH (:System{uid: $uid})-[r:WAS_UPDATED_BY]->() WHERE r.changes CONTAINS '"isTreeNode"' RETURN count(r) AS n`,
		map[string]interface{}{"uid": uid})
	require.NoError(t, err)
	single, err := rec.Single(ctx)
	require.NoError(t, err)
	n, _ := single.Get("n")
	return n.(int64)
}

func treeNodeFlag(t *testing.T, driver neo4j.DriverWithContext, uid string) interface{} {
	ctx := context.Background()
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{})
	defer session.Close(ctx)
	rec, err := session.Run(ctx, `MATCH (s:System{uid: $uid}) RETURN s.isTreeNode AS v`, map[string]interface{}{"uid": uid})
	require.NoError(t, err)
	single, err := rec.Single(ctx)
	require.NoError(t, err)
	v, _ := single.Get("v")
	return v
}

// Every legacy path that adds a child flags the target/parent (s-ks or s-other, both unflagged
// leaves in the fixture) and audits the flip once.
func TestIntegration_TreeNode_LegacyChildPathsFlagTarget(t *testing.T) {
	cases := []struct {
		name   string
		target string
		setup  string
		run    func(t *testing.T, driver neo4j.DriverWithContext)
	}{
		{"copy carries flag and flags destination", "s-ks",
			`MATCH (s:System{uid: 's-spare'}) SET s.isTreeNode = true`,
			func(t *testing.T, driver neo4j.DriverWithContext) {
				res := writeQuery[map[string]interface{}](t, driver, CopySystemsQuery(&models.SystemCopyRequest{SourceSystemUID: "s-spare", DestinationSystemUID: "s-ks"}, "B", "u-editor"))
				copied := res["uids"].([]interface{})
				require.Len(t, copied, 1)
				assert.Equal(t, true, treeNodeFlag(t, driver, copied[0].(string)), "copy carries the source flag")
			}},
		{"move", "s-ks", "",
			func(t *testing.T, driver neo4j.DriverWithContext) {
				writeQuery[string](t, driver, MoveSystemsQuery(&models.SystemsMovement{TargetParentSystemUid: "s-ks", SystemsToMoveUids: []string{"s-spare"}}, "u-editor"))
			}},
		{"legacy create with parent", "s-ks", "",
			func(t *testing.T, driver neo4j.DriverWithContext) {
				parent := "s-ks"
				writeQuery[string](t, driver, CreateNewSystemQuery(&models.System{Name: "Legacy", ParentUID: &parent}, "B", "u-editor"))
			}},
		{"system-code endpoint", "s-ks", "",
			func(t *testing.T, driver neo4j.DriverWithContext) {
				writeQuery[string](t, driver, CreateNewSystemForNewSystemCodeQuery("s-ks", "PMP-901", "st-1", "z-1", "B", "u-editor"))
			}},
		{"jira import", "s-ks", "",
			func(t *testing.T, driver neo4j.DriverWithContext) {
				req := &models.JiraSystemImportRequest{Name: "From Jira", Code: "JIRA-9", ParentSystemUID: "s-ks", ZoneUID: "z-1", SystemTypeUID: "st-1"}
				writeQuery[string](t, driver, CreateNewSystemFromJiraQuery(req, "B", "u-editor"))
			}},
		{"control systems batch", "s-ks",
			`MATCH (z:Zone{uid: 'z-1'}), (p:System{uid: 's-ks'}) CREATE (z)-[:HAS_DEFAULT_PARENT_SYSTEM]->(p)`,
			func(t *testing.T, driver neo4j.DriverWithContext) {
				ctx := context.Background()
				session := driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
				defer session.Close(ctx)
				created, err := helpers.WriteNeo4jAndReturnArrayOfNodes[models.SystemCodesResult](session, SaveNewSystemCodesQuery("st-1", "z-1", "PMP-", 3, 2, "B", "u-editor"))
				require.NoError(t, err)
				require.Len(t, created, 2)
			}},
		{"replace physical item", "s-other",
			`MATCH (sp:System{uid: 's-spare'}) CREATE (sp)-[:CONTAINS_ITEM]->(:Item{uid: 'i-2', name: 'Pump X #2'})`,
			func(t *testing.T, driver neo4j.DriverWithContext) {
				move := &models.PhysicalItemMovement{SourceSystemUID: "s-ks", DestinationSystemUID: "s-spare", ParentSystemUID: "s-other"}
				writeQuery[string](t, driver, ReplacePhysicalItemsQuery(move, "u-editor", "B"))
			}},
		{"move physical item", "s-other", "",
			func(t *testing.T, driver neo4j.DriverWithContext) {
				move := &models.PhysicalItemMovement{SourceSystemUID: "s-ks", DestinationSystemUID: "s-new", ParentSystemUID: "s-other", SystemName: "Moved"}
				writeQuery[string](t, driver, MovePhysicalItemQuery(move, "u-editor"))
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, driver := integrationService(t)
			if tc.setup != "" {
				runCypher(t, driver, tc.setup)
			}
			tc.run(t, driver)
			assert.Equal(t, true, treeNodeFlag(t, driver, tc.target))
			assert.Equal(t, int64(1), countTreeNodeAudits(t, driver, tc.target))
		})
	}
}

func TestIntegration_TreeNode_ResendingCurrentFalseWithChildrenIsNoOp(t *testing.T) {
	svc, _ := integrationService(t)

	// s-tu has children but no flag yet (pre-migration data): false == current, so no-op
	before, err := svc.GetSystemDetail("s-tu", "B")
	require.NoError(t, err)
	no := false
	d, err := svc.PatchSystem("s-tu", "B", "u-owner", &models.PatchSystemFields{IsTreeNode: &no})
	require.NoError(t, err)
	assert.True(t, d.LastUpdateTime.Equal(*before.LastUpdateTime))
}

func TestIntegration_TreeNode_AssignSpareItemFlagsNewParentOnce(t *testing.T) {
	svc, driver := integrationService(t)
	runCypher(t, driver, `MATCH (sp:System{uid: 's-spare'}) CREATE (sp)-[:CONTAINS_ITEM]->(:Item{uid: 'i-2', name: 'Pump X #2'})`)

	_, err := svc.AssignSpareItem(models.AssignSpareRequest{
		SpareItemUid: "i-2", SystemUid: "s-ks", NewParentSystemUid: "s-other",
		OldItemCondition: codebookModels.Codebook{UID: "ic-1"},
	}, "u-editor")
	require.NoError(t, err)
	assert.Equal(t, true, treeNodeFlag(t, driver, "s-other"))
	assert.Equal(t, int64(1), countTreeNodeAudits(t, driver, "s-other"))
}
