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

// searchSourceCypher yields (f, itm, holder) rows, starting from the narrowest scope: the
// spareFor system, the container, or the facility (live holders + unplaced order items).
func searchSourceCypher(filter models.PhysicalItemSearch) string {
	switch {
	case filter.SpareFor != nil:
		return `MATCH (f:Facility{code: $facilityCode})
	MATCH (:System{uid: $spareFor})<-[:IS_SPARE_FOR]-(holder:System{deleted: false})-[:BELONGS_TO_FACILITY]->(f)
	MATCH (holder)-[:CONTAINS_ITEM]->(itm:Item)
	`
	case filter.Container != nil:
		return `MATCH (f:Facility{code: $facilityCode})-[:HAS_DEFAULT_SYSTEM{purpose: $container}]->(:System)-[:HAS_SUBSYSTEM*0..1]->(holder:System{deleted: false})
	WHERE (holder)-[:BELONGS_TO_FACILITY]->(f)
	MATCH (holder)-[:CONTAINS_ITEM]->(itm:Item)
	`
	}
	return `MATCH (f:Facility{code: $facilityCode})
	CALL {
		WITH f
		MATCH (f)<-[:BELONGS_TO_FACILITY]-(holder:System{deleted: false})-[:CONTAINS_ITEM]->(itm:Item)
		RETURN itm, holder
		UNION
		WITH f
		MATCH (f)<-[:BELONGS_TO_FACILITY]-(:Order)-[:HAS_ORDER_LINE]->(itm:Item)
		WHERE NOT exists((:System{deleted: false})-[:CONTAINS_ITEM]->(itm))
		RETURN itm, null AS holder
	}
	`
}

// searchFilterCypher narrows the source rows with the cheap item predicates first and yields
// one (itm, holder, ci) row per matching item. An item belongs to the facility through a live
// holder; a legacy unplaced item through its order.
func searchFilterCypher(filter models.PhysicalItemSearch) string {
	return searchSourceCypher(filter) + `WITH itm, holder
	WHERE coalesce(itm.deleted, false) = false
	WITH itm, holder, head([(itm)-[:IS_BASED_ON]->(c:CatalogueItem) | c]) AS ci
	WHERE ($search = ''
			OR toLower(coalesce(itm.eun, '')) CONTAINS $search
			OR toLower(coalesce(itm.serialNumber, itm.serialNUmber, '')) CONTAINS $search
			OR toLower(coalesce(ci.catalogueNumber, '')) CONTAINS $search
			OR toLower(coalesce(ci.name, '')) CONTAINS $search
			OR toLower(coalesce(itm.name, '')) CONTAINS $search)
		AND ($includeUndelivered OR NOT (` + undeliveredCypher("itm") + `))
		AND ($container IS NULL OR (holder IS NOT NULL AND ` + itemContainerCypher("holder") + ` = $container))
		AND ($spareFor IS NULL OR (holder IS NOT NULL AND exists((holder)-[:IS_SPARE_FOR]->(:System{uid: $spareFor}))))
	WITH itm, ci, head(collect(holder)) AS holder
	`
}

func searchParams(facilityCode string, filter models.PhysicalItemSearch) map[string]interface{} {
	return map[string]interface{}{
		"facilityCode":       facilityCode,
		"search":             strings.ToLower(strings.TrimSpace(filter.Search)),
		"spareFor":           filter.SpareFor,
		"container":          filter.Container,
		"includeUndelivered": filter.IncludeUndelivered,
	}
}

// SearchPhysicalItemsCountQuery counts the matches of GET /v1/physical-items.
func SearchPhysicalItemsCountQuery(facilityCode string, filter models.PhysicalItemSearch) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query:       searchFilterCypher(filter) + `RETURN count(*) AS total`,
		ReturnAlias: "total",
		Parameters:  searchParams(facilityCode, filter),
	}
}

// SearchPhysicalItemsQuery returns one page of GET /v1/physical-items (sorted by EUN); the
// enrichment (container, delivery, codebooks, parent path) runs on the page rows only.
func SearchPhysicalItemsQuery(facilityCode string, filter models.PhysicalItemSearch, pagination *helpers.Pagination) helpers.DatabaseQuery {
	params := searchParams(facilityCode, filter)
	params["skip"] = (pagination.Page - 1) * pagination.PageSize
	params["limit"] = pagination.PageSize
	query := searchFilterCypher(filter) + `WITH itm, ci, holder
	ORDER BY coalesce(itm.eun, ''), itm.uid
	SKIP $skip LIMIT $limit
	RETURN {
		uid: itm.uid,
		name: coalesce(itm.name, ci.name, ""),
		eun: itm.eun,
		serialNumber: coalesce(itm.serialNumber, itm.serialNUmber),
		catalogueItem: CASE WHEN ci IS NULL THEN null ELSE {uid: ci.uid, name: coalesce(ci.name, ""), catalogueNumber: ci.catalogueNumber} END,
		itemUsage: head([(itm)-[:HAS_ITEM_USAGE]->(x) | {uid: x.uid, name: x.name, code: x.code}]),
		conditionStatus: head([(itm)-[:HAS_CONDITION_STATUS]->(x) | {uid: x.uid, name: x.name, code: x.code}]),
		isDelivered: NOT (` + undeliveredCypher("itm") + `),
		inContainer: CASE WHEN holder IS NULL THEN null ELSE ` + itemContainerCypher("holder") + ` END,
		holder: CASE WHEN holder IS NULL THEN null ELSE {
			uid: holder.uid,
			name: coalesce(holder.name, ""),
			systemCode: holder.systemCode,
			parentPath: coalesce(head([p = (root:System{deleted: false})-[:HAS_SUBSYSTEM*1..50]->(holder) WHERE NOT (root)<-[:HAS_SUBSYSTEM]-() |
				[n IN nodes(p)[..-1] | {uid: n.uid, name: n.name}]]), [])
		} END
	} AS row`
	return helpers.DatabaseQuery{Query: query, ReturnAlias: "row", Parameters: params}
}

// SearchPhysicalItems is the item-centric picker search (GET /v1/physical-items).
func (svc *SystemsService) SearchPhysicalItems(facilityCode string, filter models.PhysicalItemSearch, pagination *helpers.Pagination) (helpers.PaginationResult[models.PhysicalItemSearchRow], error) {
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close()
	total, err := helpers.GetNeo4jSingleRecordSingleValue[int64](session, SearchPhysicalItemsCountQuery(facilityCode, filter))
	if err != nil {
		return helpers.PaginationResult[models.PhysicalItemSearchRow]{Data: []models.PhysicalItemSearchRow{}}, err
	}
	rows, err := helpers.GetNeo4jArrayOfNodes[models.PhysicalItemSearchRow](session, SearchPhysicalItemsQuery(facilityCode, filter, pagination))
	if rows == nil {
		rows = []models.PhysicalItemSearchRow{}
	}
	for i := range rows {
		if h := rows[i].Holder; h != nil && h.ParentPath == nil {
			h.ParentPath = []models.SystemSimpleResponse{}
		}
	}
	return helpers.PaginationResult[models.PhysicalItemSearchRow]{TotalCount: total, Data: rows}, err
}
