package ordersService

import (
	"fmt"
	"strings"

	"panda/apigateway/helpers"
	"panda/apigateway/services/orders-service/models"

	"github.com/neo4j/neo4j-go-driver/v4/neo4j"
)

// OrderLinePlacementConflict is a 409 of order-line placement: the target system already holds
// an item (DESTINATION_OCCUPIED) or is a facility stock/trash container (CONTAINER).
type OrderLinePlacementConflict struct {
	Code string
	Msg  string
}

func (e *OrderLinePlacementConflict) Error() string { return e.Msg }

const (
	orderLineOccupiedMarker  = "ORDER_LINE_TARGET_OCCUPIED"
	orderLineContainerMarker = "ORDER_LINE_TARGET_CONTAINER"
)

// orderLinePlacementGuardCypher re-checks, inside the order-line write, that system alias sys is
// not a container and holds no item yet (a pre-check alone can be raced).
func orderLinePlacementGuardCypher(sys string) string {
	return fmt.Sprintf(`CALL apoc.util.validate(exists((:Facility)-[:HAS_DEFAULT_SYSTEM]->(%[1]s)), '%[2]s', [])
		CALL apoc.util.validate(exists((%[1]s)-[:CONTAINS_ITEM]->(:Item)), '%[3]s', [])
		`, sys, orderLineContainerMarker, orderLineOccupiedMarker)
}

// mapOrderLineWriteError turns the in-tx guard failures into OrderLinePlacementConflict.
func mapOrderLineWriteError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case strings.Contains(err.Error(), orderLineContainerMarker):
		return &OrderLinePlacementConflict{Code: "CONTAINER", Msg: "order line cannot be placed into a stock/trash container"}
	case strings.Contains(err.Error(), orderLineOccupiedMarker):
		return &OrderLinePlacementConflict{Code: "DESTINATION_OCCUPIED", Msg: "order line target system already holds an item"}
	}
	return err
}

type orderLineTargetState struct {
	HoldsItem   bool `json:"holdsItem"`
	IsContainer bool `json:"isContainer"`
}

func orderLineTargetQuery(systemUID string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `MATCH (s:System{uid: $uid})
			RETURN {holdsItem: exists((s)-[:CONTAINS_ITEM]->(:Item)),
				isContainer: exists((:Facility)-[:HAS_DEFAULT_SYSTEM]->(s))} AS result`,
		ReturnAlias: "result",
		Parameters:  map[string]interface{}{"uid": systemUID},
	}
}

// validateNewOrderLinePlacements pre-checks the direct system targets of NEW order lines: each
// target must be empty, not a container, and used by at most one line.
func validateNewOrderLinePlacements(session neo4j.Session, lines []models.OrderLine) error {
	seen := map[string]struct{}{}
	for _, line := range lines {
		if line.UID != "" || line.System == nil || line.System.UID == "" {
			continue
		}
		uid := line.System.UID
		if _, dup := seen[uid]; dup {
			return &OrderLinePlacementConflict{Code: "DESTINATION_OCCUPIED", Msg: "two order lines target system " + uid}
		}
		seen[uid] = struct{}{}
		state, err := helpers.GetNeo4jSingleRecordAndMapToStruct[orderLineTargetState](session, orderLineTargetQuery(uid))
		if err != nil {
			return err
		}
		if state.IsContainer {
			return &OrderLinePlacementConflict{Code: "CONTAINER", Msg: "system " + uid + " is a stock/trash container"}
		}
		if state.HoldsItem {
			return &OrderLinePlacementConflict{Code: "DESTINATION_OCCUPIED", Msg: "system " + uid + " already holds an item"}
		}
	}
	return nil
}
