package helpers

import "fmt"

// TreeNodeFlagChanges is the audit delta written when adding a child flips the parent's
// System.isTreeNode (ChangeEntry JSON).
const TreeNodeFlagChanges = `[{"field":"isTreeNode","type":"boolean","oldValue":false,"newValue":true}]`

// MarkTreeNodeCypher sets parent.isTreeNode = true when it is not already true and audits that
// false→true change on the parent (user alias in scope). outside is a Cypher expression for the
// audit's outsideResponsibility. Call it after the HAS_SUBSYSTEM edge is created; it keeps the
// row count unchanged, and repeated calls for the same parent audit only once.
//
// It deliberately does NOT bump parent.lastUpdateTime: adding a child must not 409 someone who
// is editing the parent at the same time. Trade-off: a narrow lost-update window — a client
// holding the parent's pre-flip token can still PATCH isTreeNode=false once the new child has
// been deleted again, clearing a flag it never saw set. The result is a valid state (an empty
// system shown as a leaf), so this is accepted.
func MarkTreeNodeCypher(parent, user, outside string) string {
	return fmt.Sprintf(`
	WITH *
	CALL {
		WITH %[1]s, %[2]s
		WITH %[1]s, %[2]s WHERE coalesce(%[1]s.isTreeNode, false) = false
		SET %[1]s.isTreeNode = true
		CREATE (%[1]s)-[:WAS_UPDATED_BY{at: datetime(), action: "UPDATE", changes: '%[3]s', outsideResponsibility: %[4]s}]->(%[2]s)
	}
	`, parent, user, TreeNodeFlagChanges, outside)
}
