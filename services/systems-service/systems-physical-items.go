package systemsService

import (
	"strings"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"
)

// itemContainerCypher renders the container purpose an item holder sits in: the holder is a
// container subsystem (its parent is a container) or, for legacy data, the container itself.
func itemContainerCypher(holder string) string {
	return `coalesce(head([(` + holder + `)<-[:HAS_SUBSYSTEM]-(:System)<-[cd:HAS_DEFAULT_SYSTEM]-(:Facility) | cd.purpose]), ` +
		containerPurposeCypher(holder) + `)`
}

// undeliveredCypher is true when the item has an order line whose isDelivered is not true.
func undeliveredCypher(item string) string {
	return `any(ol IN [(:Order)-[x:HAS_ORDER_LINE]->(` + item + `) | x] WHERE coalesce(ol.isDelivered, false) = false)`
}

// SearchPhysicalItemsQuery is the facility-scoped item search of GET /v1/physical-items. An item
// belongs to the facility through its live holder; a legacy unplaced item through its order.
func SearchPhysicalItemsQuery(facilityCode string, filter models.PhysicalItemSearch, pagination *helpers.Pagination) helpers.DatabaseQuery {
	params := map[string]interface{}{
		"facilityCode":       facilityCode,
		"search":             strings.ToLower(strings.TrimSpace(filter.Search)),
		"spareFor":           filter.SpareFor,
		"container":          filter.Container,
		"includeUndelivered": filter.IncludeUndelivered,
		"skip":               (pagination.Page - 1) * pagination.PageSize,
		"limit":              pagination.PageSize,
	}
	query := `
	MATCH (f:Facility{code: $facilityCode})
	MATCH (itm:Item) WHERE coalesce(itm.deleted, false) = false
	OPTIONAL MATCH (h:System{deleted: false})-[:CONTAINS_ITEM]->(itm)
	WITH f, itm, head(collect(h)) AS holder
	WHERE CASE WHEN holder IS NULL
		THEN exists((f)<-[:BELONGS_TO_FACILITY]-(:Order)-[:HAS_ORDER_LINE]->(itm))
		ELSE exists((holder)-[:BELONGS_TO_FACILITY]->(f)) END
	OPTIONAL MATCH (itm)-[:IS_BASED_ON]->(ci:CatalogueItem)
	WITH itm, holder, ci,
		CASE WHEN holder IS NULL THEN null ELSE ` + itemContainerCypher("holder") + ` END AS inContainer,
		NOT (` + undeliveredCypher("itm") + `) AS isDelivered
	WHERE ($includeUndelivered OR isDelivered)
		AND ($container IS NULL OR inContainer = $container)
		AND ($spareFor IS NULL OR (holder IS NOT NULL AND exists((holder)-[:IS_SPARE_FOR]->(:System{uid: $spareFor}))))
		AND ($search = ''
			OR toLower(coalesce(itm.eun, '')) CONTAINS $search
			OR toLower(coalesce(itm.serialNumber, itm.serialNUmber, '')) CONTAINS $search
			OR toLower(coalesce(ci.catalogueNumber, '')) CONTAINS $search
			OR toLower(coalesce(ci.name, '')) CONTAINS $search
			OR toLower(coalesce(itm.name, '')) CONTAINS $search)
	WITH itm, holder, ci, inContainer, isDelivered
	ORDER BY coalesce(itm.eun, ''), itm.uid
	WITH collect({itm: itm, holder: holder, ci: ci, inContainer: inContainer, isDelivered: isDelivered}) AS rows
	WITH size(rows) AS totalCount, rows[$skip..($skip + $limit)] AS pageRows
	CALL {
		WITH pageRows
		UNWIND pageRows AS r
		WITH r.itm AS itm, r.holder AS holder, r.ci AS ci, r.inContainer AS inContainer, r.isDelivered AS isDelivered
		RETURN collect({
			uid: itm.uid,
			name: coalesce(itm.name, ci.name, ""),
			eun: itm.eun,
			serialNumber: coalesce(itm.serialNumber, itm.serialNUmber),
			catalogueItem: CASE WHEN ci IS NULL THEN null ELSE {uid: ci.uid, name: coalesce(ci.name, ""), catalogueNumber: ci.catalogueNumber} END,
			itemUsage: head([(itm)-[:HAS_ITEM_USAGE]->(x) | {uid: x.uid, name: x.name, code: x.code}]),
			conditionStatus: head([(itm)-[:HAS_CONDITION_STATUS]->(x) | {uid: x.uid, name: x.name, code: x.code}]),
			isDelivered: isDelivered,
			inContainer: inContainer,
			holder: CASE WHEN holder IS NULL THEN null ELSE {
				uid: holder.uid,
				name: coalesce(holder.name, ""),
				systemCode: holder.systemCode,
				parentPath: coalesce(head([p = (root:System{deleted: false})-[:HAS_SUBSYSTEM*1..50]->(holder) WHERE NOT (root)<-[:HAS_SUBSYSTEM]-() |
					[n IN nodes(p)[..-1] | {uid: n.uid, name: n.name}]]), [])
			} END
		}) AS data
	}
	RETURN {totalCount: totalCount, data: data
	} AS result`
	return helpers.DatabaseQuery{Query: query, ReturnAlias: "result", Parameters: params}
}

// SearchPhysicalItems is the item-centric picker search (GET /v1/physical-items).
func (svc *SystemsService) SearchPhysicalItems(facilityCode string, filter models.PhysicalItemSearch, pagination *helpers.Pagination) (helpers.PaginationResult[models.PhysicalItemSearchRow], error) {
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close()
	result, err := helpers.GetNeo4jSingleRecordAndMapToStruct[helpers.PaginationResult[models.PhysicalItemSearchRow]](session, SearchPhysicalItemsQuery(facilityCode, filter, pagination))
	if result.Data == nil {
		result.Data = []models.PhysicalItemSearchRow{}
	}
	for i := range result.Data {
		if h := result.Data[i].Holder; h != nil && h.ParentPath == nil {
			h.ParentPath = []models.SystemSimpleResponse{}
		}
	}
	return result, err
}
