package catalogueService

import (
	"encoding/json"
	"fmt"
	"panda/apigateway/helpers"
	"panda/apigateway/services/catalogue-service/models"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

func CatalogueItemsFiltersPrepareQuery(search string, categoryUid string, filering *[]helpers.ColumnFilter, skip, limit int) (result helpers.DatabaseQuery) {

	result.Parameters = make(map[string]interface{})
	result.Parameters["searchText"] = strings.TrimSpace(strings.ToLower(search))
	result.Parameters["skip"] = skip
	result.Parameters["limit"] = limit
	result.Parameters["categoryUid"] = categoryUid

	// category filter
	filterCategory := helpers.GetFilterValueCodebook(filering, "category")
	if filterCategory != nil {
		categoryUid = filterCategory.UID
		result.Parameters["categoryUid"] = categoryUid
	}

	// Start optimized query with CALL subquery
	result.Query = `CALL {
		WITH toLower($searchText) AS q`

	if categoryUid == "" {
		result.Query += `
		// Start from items & category for all categories
		MATCH (cat:CatalogueCategory)<-[:BELONGS_TO_CATEGORY]-(itm)`
	} else {
		result.Query += `
		// Start from specific category and its subcategories
		MATCH(category:CatalogueCategory)
		WHERE $categoryUid = '' OR category.uid = $categoryUid
		OPTIONAL MATCH(category)-[:HAS_SUBCATEGORY*1..15]->(subs)
		WITH category, q, collect(subs.uid) AS subCategoryUids
		WITH subCategoryUids + category.uid AS categoryUids, q
		MATCH (itm:CatalogueItem)-[:BELONGS_TO_CATEGORY]->(cat)
		WHERE cat.uid IN categoryUids`
	}

	result.Query += `
		OPTIONAL MATCH (itm)-[:HAS_SUPPLIER]->(supp)
		OPTIONAL MATCH (itm)-[pv:HAS_CATALOGUE_PROPERTY]->(:CatalogueProperty)

		WITH DISTINCT itm, cat, q,
			 coalesce(toLower(itm.name), '') AS iname,
			 coalesce(toLower(itm.description), '') AS idesc,
			 coalesce(toLower(itm.catalogueNumber), '') AS icn,
			 coalesce(toLower(supp.name), '') AS sname,
			 coalesce(toLower(toString(pv.value)), '') AS pval

		WHERE q = '' OR iname CONTAINS q OR idesc CONTAINS q OR icn CONTAINS q OR sname CONTAINS q OR pval CONTAINS q `

	if filering != nil && len(*filering) > 0 {

		//catalogue name
		if filterVal := helpers.GetFilterValueString(filering, "name"); filterVal != nil {

			result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval  `
			result.Query += ` WHERE iname CONTAINS $filterName `
			result.Parameters["filterName"] = strings.ToLower(*filterVal)
		}

		//catalogue number
		if filterVal := helpers.GetFilterValueString(filering, "catalogueNumber"); filterVal != nil {

			result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval  `
			result.Query += ` WHERE icn CONTAINS $filterCatalogueNumber `
			result.Parameters["filterCatalogueNumber"] = strings.ToLower(*filterVal)
		}

		//supplier
		if filterVal := helpers.GetFilterValueString(filering, "supplier"); filterVal != nil {

			result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval  `
			result.Query += ` WHERE sname CONTAINS $filterSupplier `
			result.Parameters["filterSupplier"] = strings.ToLower(*filterVal)
		}

		//manufacturerUrl
		if filterVal := helpers.GetFilterValueString(filering, "manufacturerUrl"); filterVal != nil {

			result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval  `
			result.Query += ` WHERE toLower(itm.manufacturerUrl) CONTAINS $filterManufacturerUrl `
			result.Parameters["filterManufacturerUrl"] = strings.ToLower(*filterVal)
		}

		//description
		if filterVal := helpers.GetFilterValueString(filering, "description"); filterVal != nil {

			result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval  `
			result.Query += ` WHERE idesc CONTAINS $filterDescription `
			result.Parameters["filterDescription"] = strings.ToLower(*filterVal)
		}

		//itemUID
		if filterVal := helpers.GetFilterValueString(filering, "itemUID"); filterVal != nil {

			result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval  `
			result.Query += ` WHERE itm.uid = $filterItemUID `
			result.Parameters["filterItemUID"] = *filterVal
		}

		for i, filter := range *filering {
			if filter.Type == "" {
				continue
			}

			if filter.Type == "text" {
				if filterPropvalue := helpers.GetFilterValueString(filering, filter.Id); filterPropvalue != nil {
					result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval `
					result.Query += fmt.Sprintf(` MATCH(itm)-[pv%v:HAS_CATALOGUE_PROPERTY]->(prop%v{uid: $propUID%v}) WHERE toLower(pv%v.value) CONTAINS $propFilterVal%v `, i, i, i, i, i)

					result.Parameters[fmt.Sprintf("propUID%v", i)] = filter.Id
					result.Parameters[fmt.Sprintf("propFilterVal%v", i)] = strings.ToLower(*filterPropvalue)
				}
			} else if filter.Type == "list" {
				if filterPropvalue := helpers.GetFilterValueListString(filering, filter.Id); filterPropvalue != nil {
					result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval `
					result.Query += fmt.Sprintf(` MATCH(itm)-[pv%v:HAS_CATALOGUE_PROPERTY]->(prop%v{uid: $propUID%v}) WHERE pv%v.value IN $propFilterVal%v `, i, i, i, i, i)

					result.Parameters[fmt.Sprintf("propUID%v", i)] = filter.Id
					result.Parameters[fmt.Sprintf("propFilterVal%v", i)] = filterPropvalue
				}
			} else if filter.Type == "number" {
				if filterPropvalue := helpers.GetFilterValueRangeFloat64(filering, filter.Id); filterPropvalue != nil {
					result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval `
					result.Query += fmt.Sprintf(` MATCH(itm)-[pv%v:HAS_CATALOGUE_PROPERTY]->(prop%v{uid: $propUID%v}) WHERE ($propFilterValFrom%v IS NULL OR toFloat(pv%v.value) >= $propFilterValFrom%v) AND ($propFilterValTo%v IS NULL OR toFloat(pv%v.value) <= $propFilterValTo%v) `, i, i, i, i, i, i, i, i, i)

					result.Parameters[fmt.Sprintf("propUID%v", i)] = filter.Id
					result.Parameters[fmt.Sprintf("propFilterValFrom%v", i)] = filterPropvalue.Min
					result.Parameters[fmt.Sprintf("propFilterValTo%v", i)] = filterPropvalue.Max
				}
			} else if filter.Type == "range" {
				if filterPropvalue := helpers.GetFilterValueRangeFloat64(filering, filter.Id); filterPropvalue != nil {
					result.Query += ` WITH itm, cat, q, iname, idesc, icn, sname, pval `
					result.Query += fmt.Sprintf(` MATCH(itm)-[pv%v:HAS_CATALOGUE_PROPERTY]->(prop%v{uid: $propUID%v})
					WITH itm, cat, q, iname, idesc, icn, sname, pval, apoc.convert.fromJsonMap(pv%v.value) as jsonValue%v
					WHERE jsonValue%v IS NOT NULL AND ((toFloat(jsonValue%v.min) <= $propFilterValFrom%v - $propFilterValTo%v) 
					AND (toFloat(jsonValue%v.max) >= $propFilterValFrom%v + $propFilterValTo%v)) `, i, i, i, i, i, i, i, i, i, i, i, i)

					result.Parameters[fmt.Sprintf("propUID%v", i)] = filter.Id
					result.Parameters[fmt.Sprintf("propFilterValFrom%v", i)] = filterPropvalue.Min
					if filterPropvalue.Max == nil {
						filterPropvalue.Max = &plusMinusZero
					}
					result.Parameters[fmt.Sprintf("propFilterValTo%v", i)] = filterPropvalue.Max
				}
			}
		}

	}

	return result
}

var plusMinusZero float64 = 0

// Helper function to build filter conditions for catalogue items queries
func buildCatalogueItemsFilterConditions(filering *[]helpers.ColumnFilter) (filterConditions []string, parameters map[string]interface{}) {
	parameters = make(map[string]interface{})
	filterConditions = []string{}

	if filering == nil || len(*filering) == 0 {
		return filterConditions, parameters
	}

	//catalogue name
	if filterVal := helpers.GetFilterValueString(filering, "name"); filterVal != nil {
		filterConditions = append(filterConditions, "iname CONTAINS $filterName")
		parameters["filterName"] = strings.ToLower(*filterVal)
	}

	//catalogue number
	if filterVal := helpers.GetFilterValueString(filering, "catalogueNumber"); filterVal != nil {
		filterConditions = append(filterConditions, "icn CONTAINS $filterCatalogueNumber")
		parameters["filterCatalogueNumber"] = strings.ToLower(*filterVal)
	}

	//supplier
	if filterVal := helpers.GetFilterValueString(filering, "supplier"); filterVal != nil {
		filterConditions = append(filterConditions, "sname CONTAINS $filterSupplier")
		parameters["filterSupplier"] = strings.ToLower(*filterVal)
	}

	//description
	if filterVal := helpers.GetFilterValueString(filering, "description"); filterVal != nil {
		filterConditions = append(filterConditions, "idesc CONTAINS $filterDescription")
		parameters["filterDescription"] = strings.ToLower(*filterVal)
	}

	//itemUID
	if filterVal := helpers.GetFilterValueString(filering, "itemUID"); filterVal != nil {
		filterConditions = append(filterConditions, "itm.uid = $filterItemUID")
		parameters["filterItemUID"] = *filterVal
	}

	return filterConditions, parameters
}

type sortPropertyTypes map[string]string

type sortPropertyTypeRow struct {
	Uid  string `json:"uid"`
	Code string `json:"code"`
}

func resolveSortPropertyTypesQuery(uids []string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `
			MATCH (p:CatalogueCategoryProperty)
			WHERE p.uid IN $uids
			OPTIONAL MATCH (p)-[:IS_PROPERTY_TYPE]->(t)
			RETURN { uid: p.uid, code: coalesce(t.code, '') } AS row`,
		Parameters:  map[string]interface{}{"uids": uids},
		ReturnAlias: "row",
	}
}

var catalogueItemSortWhitelist = map[string]string{
	"name":            "itm.name",
	"catalogueNumber": "itm.catalogueNumber",
	"partNumber":      "itm.catalogueNumber",
	"categoryName":    "cat.name",
	"description":     "itm.description",
	"manufacturerUrl": "itm.manufacturerUrl",
	"supplier":        "sname",
	"lastUpdateTime":  "lastUpdateTime",
	"lastUpdateBy":    "lastUpdateUser",
}

func collectCustomPropertySortUids(sorting *[]helpers.Sorting) []string {
	if sorting == nil {
		return nil
	}
	var uids []string
	for _, s := range *sorting {
		if _, ok := catalogueItemSortWhitelist[s.ID]; ok {
			continue
		}
		if _, err := uuid.Parse(s.ID); err == nil {
			uids = append(uids, s.ID)
		}
	}
	return uids
}

// Items missing the sorted custom property surface at the head in DESC and tail
// in ASC — toggling direction does not just reverse the order. This follows
// Cypher's default NULL ordering and is intentional per design discussion.
func buildCatalogueItemsSortClause(
	sorting *[]helpers.Sorting,
	propTypes sortPropertyTypes,
) (optionalMatchSQL string, extraReturnVars []string, orderByClause string, params map[string]interface{}) {

	params = make(map[string]interface{})

	var (
		matchClauses []string
		withExprs    []string
		orderByParts []string
	)

	if sorting != nil {
		for _, entry := range *sorting {
			id := entry.ID
			direction := helpers.GetSortingDirectionString(entry.DESC)

			if expr, ok := catalogueItemSortWhitelist[id]; ok {
				orderByParts = append(orderByParts, fmt.Sprintf("%s %s", expr, direction))
				continue
			}

			if _, parseErr := uuid.Parse(id); parseErr == nil {
				code, known := propTypes[id]
				if !known {
					log.Warn().Str("sortId", id).Msg("catalogue items sort: property uid not found, skipping")
					continue
				}

				i := len(matchClauses)
				pvAlias := fmt.Sprintf("pvSort%d", i)
				propAlias := fmt.Sprintf("propSort%d", i)
				sortValueAlias := fmt.Sprintf("sortValue%d", i)
				paramKey := fmt.Sprintf("sortPropKey%d", i)

				matchClauses = append(matchClauses, fmt.Sprintf(
					"OPTIONAL MATCH (itm)-[%s:HAS_CATALOGUE_PROPERTY]->(%s:CatalogueCategoryProperty{uid: $%s})",
					pvAlias, propAlias, paramKey,
				))

				var valueExpr string
				switch code {
				case "number":
					valueExpr = fmt.Sprintf("toFloat(%s.value)", pvAlias)
				case "range":
					valueExpr = fmt.Sprintf("toFloat(apoc.convert.fromJsonMap(%s.value).min)", pvAlias)
				default:
					valueExpr = fmt.Sprintf("toLower(toString(%s.value))", pvAlias)
				}

				withExprs = append(withExprs, fmt.Sprintf("%s AS %s", valueExpr, sortValueAlias))
				extraReturnVars = append(extraReturnVars, sortValueAlias)
				orderByParts = append(orderByParts, fmt.Sprintf("%s %s", sortValueAlias, direction))
				params[paramKey] = id
				continue
			}

			log.Warn().Str("sortId", id).Msg("catalogue items sort: unknown id, skipping")
		}
	}

	if len(matchClauses) > 0 {
		var sb strings.Builder
		sb.WriteString("\n")
		for _, m := range matchClauses {
			sb.WriteString(m)
			sb.WriteString("\n")
		}
		sb.WriteString("WITH DISTINCT itm, cat, sname")
		for _, w := range withExprs {
			sb.WriteString(", ")
			sb.WriteString(w)
		}
		sb.WriteString("\n")
		optionalMatchSQL = sb.String()
	}

	if len(orderByParts) == 0 {
		orderByParts = append(orderByParts, "lastUpdateTime DESC")
	}
	orderByParts = append(orderByParts, "itm.uid ASC")

	orderByClause = " ORDER BY " + strings.Join(orderByParts, ", ") + " "
	return
}

// Get catalogue items with pagination and filters
func CatalogueItemsFiltersPaginationQuery(search string, categoryUid string, skip int, limit int, filering *[]helpers.ColumnFilter, sorting *[]helpers.Sorting, propTypes sortPropertyTypes) (result helpers.DatabaseQuery) {

	result = CatalogueItemsFiltersPrepareQuery(search, categoryUid, filering, skip, limit)

	// Add filters if any
	filterConditions, filterParams := buildCatalogueItemsFilterConditions(filering)
	if len(filterConditions) > 0 {
		// Add filter parameters to the result
		for key, value := range filterParams {
			result.Parameters[key] = value
		}
		result.Query += " AND (" + strings.Join(filterConditions, " AND ") + ")"
	}

	sortMatchSQL, sortReturnVars, orderByClause, sortParams := buildCatalogueItemsSortClause(sorting, propTypes)
	for k, v := range sortParams {
		result.Parameters[k] = v
	}

	result.Query += sortMatchSQL

	result.Query += `

		// Latest update per item via ordered subquery
		CALL {
			WITH itm
			OPTIONAL MATCH (itm)-[u:WAS_UPDATED_BY]->(usr)
			RETURN u.at AS lastUpdateTime, usr.lastName + ' ' + usr.firstName AS lastUpdateUser
			ORDER BY lastUpdateTime DESC
			LIMIT 1
		}

		// Page on the reduced set
		RETURN itm, cat, lastUpdateTime, lastUpdateUser, sname`

	for _, v := range sortReturnVars {
		result.Query += ", " + v
	}

	result.Query += orderByClause

	result.Query += `
		SKIP toInteger($skip)
		LIMIT toInteger($limit)
	}

	// Fan out details only for paged items
	OPTIONAL MATCH (itm)-[propVal:HAS_CATALOGUE_PROPERTY]->(prop)
	OPTIONAL MATCH (prop)-[:HAS_UNIT]->(unit)
	OPTIONAL MATCH (prop)-[:IS_PROPERTY_TYPE]->(propType)
	OPTIONAL MATCH (group)-[:CONTAINS_PROPERTY]->(prop)
	OPTIONAL MATCH (itm)-[:HAS_SUPPLIER]->(supp)

	WITH itm, cat, propType, supp, prop, group.name AS groupName,
		 toString(propVal.value) AS value, unit, lastUpdateTime, lastUpdateUser

	// Neo4j 5 rejects aggregations mixed with non-grouped properties, so aggregate first
	WITH itm, cat, supp, lastUpdateTime, lastUpdateUser,
		count(prop) AS propCount,
		collect(DISTINCT {
			property: {
				uid: prop.uid,
				name: prop.name,
				listOfValues: CASE
					WHEN prop.listOfValues IS NOT NULL AND prop.listOfValues <> ''
					THEN apoc.text.split(prop.listOfValues, ';') ELSE NULL END,
				type: CASE WHEN propType IS NOT NULL THEN { uid: propType.uid, name: propType.name, code: propType.code } ELSE NULL END,
				unit: CASE WHEN unit IS NOT NULL THEN { uid: unit.uid, name: unit.name } ELSE NULL END
			},
			propertyGroup: groupName,
			value: value
		}) AS details

	RETURN {
		uid: itm.uid,
		name: itm.name,
		catalogueNumber: itm.catalogueNumber,
		miniImageUrl: split(itm.miniImageUrl, ';'),
		description: itm.description,
		category: { uid: cat.uid, name: cat.name },
		supplier: CASE WHEN supp IS NOT NULL THEN { uid: supp.uid, name: supp.name } ELSE NULL END,
		manufacturerUrl: itm.manufacturerUrl,
		lastUpdateTime: lastUpdateTime,
		lastUpdateBy: lastUpdateUser,
		details: CASE WHEN propCount > 0 THEN details ELSE [] END
	} AS items
	`

	result.ReturnAlias = "items"

	return result
}

func CatalogueItemsFiltersTotalCountQuery(search string, categoryUid string, filering *[]helpers.ColumnFilter) (result helpers.DatabaseQuery) {

	result = CatalogueItemsFiltersPrepareQuery(search, categoryUid, filering, 0, 0)

	// Add filters if any
	filterConditions, filterParams := buildCatalogueItemsFilterConditions(filering)
	if len(filterConditions) > 0 {
		// Add filter parameters to the result
		for key, value := range filterParams {
			result.Parameters[key] = value
		}
		result.Query += " AND (" + strings.Join(filterConditions, " AND ") + ")"
	}

	// Close the CALL subquery and count distinct items
	result.Query += `
		RETURN DISTINCT itm
	}
	RETURN count(itm) as itemsCount`

	result.ReturnAlias = "itemsCount"

	return result
}

func CatalogueCategoriesByParentPathQuery(parentPath string) (result helpers.DatabaseQuery) {

	result.Query = `match(category:CatalogueCategory)
	with category
	optional match(parent)-[:HAS_SUBCATEGORY*1..50]->(category) 
	with category, apoc.text.join(reverse(collect(parent.code)),"/") as parentPath
	where parentPath = $parentPath
	return {uid:category.uid,code:category.code, name:category.name,parentPath: parentPath, miniImageUrl: split(category.miniImageUrl, ";")} as categories order by id(category)`

	result.ReturnAlias = "categories"

	result.Parameters = make(map[string]interface{})
	result.Parameters["parentPath"] = parentPath

	return result
}

func CatalogueCategoryImageByUidQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `match(category:CatalogueCategory{uid: $uid})
	
	return category.image as image`

	result.ReturnAlias = "image"

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid

	return result
}

func CatalogueItemImageByUidQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `match(r:CatalogueItem{uid: $uid})
	
	return r.image as image`

	result.ReturnAlias = "image"

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid

	return result
}

func DeleteCatalogueCategoryByUidQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `MATCH(p:CatalogueCategory) WHERE p.uid = $uid WITH p
	OPTIONAL MATCH (p)-[:HAS_SUBCATEGORY*1..50]->(child)
	WITH p, child, p.uid as uid
	detach delete p, child`

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid

	return result
}

func CatalogueItemWithDetailsByUidQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `match(itm:CatalogueItem{uid: $uid})-[:BELONGS_TO_CATEGORY]->(cat)			
	OPTIONAL MATCH(itm)-[:HAS_SUPPLIER]->(supp)
	OPTIONAL MATCH(itm)-[propVal:HAS_CATALOGUE_PROPERTY]->(prop)
	OPTIONAL MATCH(prop)-[:HAS_UNIT]->(unit)
	OPTIONAL MATCH(prop)-[:IS_PROPERTY_TYPE]->(propType)
	OPTIONAL MATCH(group)-[:CONTAINS_PROPERTY]->(prop)
	WITH itm, cat, prop, propType, supp, unit,  group.name as groupName, toString(propVal.value) as value
	// Neo4j 5 rejects aggregations mixed with non-grouped properties, so aggregate first
	WITH itm, cat, supp,
		count(prop) AS propCount,
		collect(DISTINCT { 
					property:{
						uid: prop.uid,
						name: prop.name, 
						listOfValues: case when prop.listOfValues is not null and prop.listOfValues <> "" then apoc.text.split(prop.listOfValues, ";") else null end,
						type: { uid: propType.uid, name: propType.name, code: propType.code},
						unit: case when unit is not null then { uid: unit.uid, name: unit.name } else null end 
						},
						propertyGroup: groupName, 
						value: value}) AS details
	RETURN {
	uid: itm.uid,
	name: itm.name,
	lastUpdateTime: itm.lastUpdateTime,
	catalogueNumber: itm.catalogueNumber,
	description: itm.description,
	category: {uid: cat.uid, name: cat.name},
	supplier: case when supp is not null then {uid: supp.uid, name: supp.name} else null end,
	manufacturerUrl: itm.manufacturerUrl,	
	miniImageUrl: split(itm.miniImageUrl, ";"),
	details: case when propCount > 0 then details else null end
	} as catalogueItem;`

	result.ReturnAlias = "catalogueItem"

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid

	return result
}

func CatalogueCategoryWithDetailsQuery(uid string) (result helpers.DatabaseQuery) {

	// NOTE: the HAS_GROUP and CONTAINS_PROPERTY matches are SPLIT into two OPTIONAL MATCHes
	// so empty groups (HAS_GROUP but no CONTAINS_PROPERTY edges) still appear in the response
	// with an empty properties array. The previous chained pattern
	// `OPTIONAL MATCH(category)-[:HAS_GROUP]->(group)-[:CONTAINS_PROPERTY]->(property)`
	// treated the path atomically — either the whole chain matched or the group was dropped.
	// The collect() for properties is now wrapped in a CASE so rows with a null property
	// (empty group) produce [] instead of [{uid:null,...}].
	result.Query = `MATCH(category:CatalogueCategory{uid:$uid})
	OPTIONAL MATCH(category)-[:HAS_GROUP]->(group)
	OPTIONAL MATCH(group)-[:CONTAINS_PROPERTY]->(property)
	WITH category, group, property
	OPTIONAL MATCH(category)-[:HAS_SYSTEM_TYPE]->(systemType)
	OPTIONAL MATCH(property)-[:IS_PROPERTY_TYPE]->(propertyType)
	OPTIONAL MATCH(property)-[:HAS_UNIT]->(unit)
	OPTIONAL MATCH(category)-[:CONTAINS_PHYSICAL_ITEM_PROPERTY]->(physicalItemProperty)
	OPTIONAL MATCH(physicalItemProperty)-[:IS_PROPERTY_TYPE]->(propertyTypePhysical)
	OPTIONAL MATCH(physicalItemProperty)-[:HAS_UNIT]->(unitPhysical)
	WITH category,systemType, group, property, propertyType, physicalItemProperty, propertyTypePhysical, unitPhysical, unit order by coalesce(id(property), 2147483647)
	WITH category, group, systemType, CASE WHEN physicalItemProperty IS NULL THEN NULL ELSE {
		uid: physicalItemProperty.uid,
		name: physicalItemProperty.name,
		defaultValue: physicalItemProperty.defaultValue,
		order: physicalItemProperty.order,
		type: { uid: propertyTypePhysical.uid, name: propertyTypePhysical.name, code: propertyTypePhysical.code},
		unit: case when unitPhysical is not null then { uid: unitPhysical.uid, name: unitPhysical.name } else null end,
		listOfValues: apoc.text.split(case when physicalItemProperty.listOfValues = "" then null else  physicalItemProperty.listOfValues END, ";")
	} END as physicalItemProperties,
	collect(CASE WHEN property IS NULL THEN NULL ELSE {
		uid: property.uid,
		name: property.name,
		defaultValue: property.defaultValue,
		order: property.order,
		type: {uid: propertyType.uid, name: propertyType.name, code: propertyType.code},
		unit: case when unit is not null then { uid: unit.uid, name: unit.name } else null end,
		listOfValues: apoc.text.split(case when property.listOfValues = "" then null else  property.listOfValues END, ";")} END) as properties order by id(group)
	WITH category,systemType, CASE WHEN group IS NOT NULL THEN { group: group, properties: properties } ELSE NULL END as groups, physicalItemProperties
	// Neo4j 5 rejects aggregations mixed with non-grouped expressions, so aggregate in separate steps
	WITH category, systemType, physicalItemProperties,
		collect(CASE WHEN groups IS NOT NULL THEN {uid: groups.group.uid, name: groups.group.name, order: groups.group.order, properties: groups.properties } END) AS groupList
	WITH category, systemType, CASE WHEN size(groupList) > 0 THEN groupList ELSE NULL END AS groups, physicalItemProperties
	WITH category, systemType, groups, collect(physicalItemProperties) AS physicalItemPropertyList
	WITH { uid: category.uid, name: category.name, code: category.code, miniImageUrl: split(category.miniImageUrl, ";"), groups: groups, physicalItemProperties: physicalItemPropertyList, systemType: case when systemType is not null then { uid: systemType.uid, name: systemType.name, code: systemType.code } else null end } as category
	return category`

	result.ReturnAlias = "category"

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid

	return result
}

func CatalogueCategoryPropertiesQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `MATCH(category)-[:HAS_SUBCATEGORY*1..50]->(childs:CatalogueCategory{uid:$uid})
	OPTIONAL MATCH(category)-[:HAS_GROUP]->(group)-[:CONTAINS_PROPERTY]->(property)
	WITH category, group,property	
	OPTIONAL MATCH(property)-[:IS_PROPERTY_TYPE]->(propertyType)
	OPTIONAL MATCH(property)-[:HAS_UNIT]->(unit)
	WITH group,property, propertyType, unit order by property.name
	WITH group, property, propertyType, unit, count(property) AS propertyCount
	WITH case when propertyCount > 0 then { property:{
						uid: property.uid,
						name: property.name, 
						defaultValue: property.defaultValue,
						listOfValues: case when property.listOfValues is not null and property.listOfValues <> "" then apoc.text.split(property.listOfValues, ";") else null end,
						type: { uid: propertyType.uid, name: propertyType.name, code: propertyType.code},
						unit: case when unit is not null then { uid: unit.uid, name: unit.name } else null end 
						},
						propertyGroup: group.name, 
						value: null} else null end as properties
						return properties
	UNION	
	MATCH(category:CatalogueCategory{uid:$uid})
	OPTIONAL MATCH(category)-[:HAS_GROUP]->(group)-[:CONTAINS_PROPERTY]->(property)
	WITH category, group,property 
	OPTIONAL MATCH(property)-[:IS_PROPERTY_TYPE]->(propertyType)
	OPTIONAL MATCH(property)-[:HAS_UNIT]->(unit)
	WITH group,property, propertyType, unit order by property.name
	WITH group, property, propertyType, unit, count(property) AS propertyCount
	WITH case when propertyCount > 0 then { 
					property:{
						uid: property.uid,
						name: property.name, 
						defaultValue: property.defaultValue,
						listOfValues: case when property.listOfValues is not null and property.listOfValues <> "" then apoc.text.split(property.listOfValues, ";") else null end,
						type: { uid: propertyType.uid, name: propertyType.name, code: propertyType.code},
						unit: case when unit is not null then { uid: unit.uid, name: unit.name } else null end 
						},
						propertyGroup: group.name, 
						value: null} else null end as properties
						return properties;`

	result.ReturnAlias = "properties"
	result.Parameters = make(map[string]interface{}, 1)
	result.Parameters["uid"] = uid

	return result
}

func CatalogueCategoryPhysicalItemPropertiesQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `
	MATCH(category:CatalogueCategory{uid:$uid})
	OPTIONAL MATCH(category)-[:CONTAINS_PHYSICAL_ITEM_PROPERTY]->(property)
	WITH category, property 
	OPTIONAL MATCH(property)-[:IS_PROPERTY_TYPE]->(propertyType)
	OPTIONAL MATCH(property)-[:HAS_UNIT]->(unit)
	WITH property, propertyType, unit order by property.name
	WITH property, propertyType, unit, count(property) AS propertyCount
	WITH case when propertyCount > 0 then { 
					property:{
						uid: property.uid,
						name: property.name, 
						defaultValue: property.defaultValue,
						listOfValues: case when property.listOfValues is not null and property.listOfValues <> "" then apoc.text.split(property.listOfValues, ";") else null end,
						type: { uid: propertyType.uid, name: propertyType.name, code: propertyType.code},
						unit: case when unit is not null then { uid: unit.uid, name: unit.name } else null end 
						},
						propertyGroup: null, 
						value: null} else null end as properties
						return properties
						UNION	
	MATCH(category)-[:HAS_SUBCATEGORY*1..50]->(childs:CatalogueCategory{uid:$uid})
	OPTIONAL MATCH(category)-[:CONTAINS_PHYSICAL_ITEM_PROPERTY]->(property)
	WITH category, property 
	OPTIONAL MATCH(property)-[:IS_PROPERTY_TYPE]->(propertyType)
	OPTIONAL MATCH(property)-[:HAS_UNIT]->(unit)
	WITH property, propertyType, unit order by property.name
	WITH property, propertyType, unit, count(property) AS propertyCount
	WITH case when propertyCount > 0 then { 
					property:{
						uid: property.uid,
						name: property.name, 
						defaultValue: property.defaultValue,
						listOfValues: case when property.listOfValues is not null and property.listOfValues <> "" then apoc.text.split(property.listOfValues, ";") else null end,
						type: { uid: propertyType.uid, name: propertyType.name, code: propertyType.code},
						unit: case when unit is not null then { uid: unit.uid, name: unit.name } else null end 
						},
						propertyGroup: null, 
						value: null} else null end as properties
						return properties;`

	result.ReturnAlias = "properties"
	result.Parameters = make(map[string]interface{}, 1)
	result.Parameters["uid"] = uid

	return result
}

func CatalogueCategoryWithDetailsForCopyQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `
	MATCH(category:CatalogueCategory{uid:$uid})
	OPTIONAL MATCH(category)-[:HAS_GROUP]->(group)-[:CONTAINS_PROPERTY]->(property)
	WITH category, group,property
	OPTIONAL MATCH(category)-[:HAS_SYSTEM_TYPE]->(systemType)
	OPTIONAL MATCH(property)-[:IS_PROPERTY_TYPE]->(propertyType)
	OPTIONAL MATCH(property)-[:HAS_UNIT]->(unit)
	OPTIONAL MATCH(parent)-[:HAS_SUBCATEGORY]->(category)
	WITH category,systemType, group,property, parent, propertyType, unit order by id(property)
	WITH category,parent,systemType, group, collect({uid: "", name: property.name,defaultValue: property.defaultValue, typeUID: propertyType.uid, unitUID: unit.uid, listOfValues: apoc.text.split(case when property.listOfValues = "" then null else  property.listOfValues END, ";")}) as properties order by id(group)
	WITH category,parent,systemType, CASE WHEN group IS NOT NULL THEN { group: group, properties: properties } ELSE NULL END as groups
	// Neo4j 5 rejects aggregations mixed with non-grouped expressions, so aggregate first
	WITH category, parent, systemType,
		collect(CASE WHEN groups IS NOT NULL THEN {uid: "", name: groups.group.name, properties: groups.properties } END) AS groupList
	WITH category, parent, systemType, CASE WHEN size(groupList) > 0 THEN groupList ELSE NULL END AS groups
	WITH { uid: "", name: category.name, code: category.code,miniImageUrl: split(category.miniImageUrl, ";"), groups: groups, parentUID: parent.uid, image: category.image, systemType: case when systemType is not null then { uid: systemType.uid, name: systemType.name, code: systemType.code } else null end } as category
	return category`

	result.ReturnAlias = "category"

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid

	return result
}

func UpdateCatalogueCategoryQuery(category *models.CatalogueCategory, categoryOld *models.CatalogueCategory) (result helpers.DatabaseQuery) {
	result.Parameters = make(map[string]interface{})

	result.Parameters["name"] = category.Name
	result.Parameters["code"] = category.Code

	result.Query = `
	MERGE(category:CatalogueCategory{uid:$uid})`

	if category.SystemType != nil && category.SystemType.UID != "" {
		result.Parameters["systemTypeUID"] = category.SystemType.UID

		if categoryOld != nil && categoryOld.SystemType != nil {
			result.Parameters["oldSystemTypeUID"] = categoryOld.SystemType.UID
			result.Query += ` WITH category
		MATCH(oldSystemType:SystemType{uid: $oldSystemTypeUID})
		MATCH(category)-[hstOld:HAS_SYSTEM_TYPE]->(oldSystemType)
		DELETE hstOld		
		`
		}

		result.Query += ` WITH category
		MATCH(systemType:SystemType{uid: $systemTypeUID})
		MERGE(category)-[:HAS_SYSTEM_TYPE]->(systemType)
		WITH category `
	} else {
		result.Query += `  WITH category
		OPTIONAL MATCH(category)-[hstOld:HAS_SYSTEM_TYPE]->(oldSystemType)
		DELETE hstOld
		WITH category
		`
	}

	result.Query += `SET category.name = $name, category.code = $code
	`
	if category.Image != "" {
		result.Query += ", category.image = $image "
		if category.Image == "deleted" {
			result.Parameters["image"] = nil
		} else {
			result.Parameters["image"] = category.Image
		}

	}

	// its a new item lets generate new uuid and set parent category
	if category.UID == "" {
		category.UID = uuid.NewString()
		result.Parameters["uid"] = category.UID
		// we could get both parent path or parent uid to identify parent category
		if category.ParentPath != "" {

			if strings.Index(category.ParentPath, "/") == 0 {
				category.ParentPath = strings.Replace(category.ParentPath, "/", "", 1)
			}

			result.Parameters["parentPath"] = category.ParentPath
			result.Query += `WITH category match(parentCategory:CatalogueCategory)	
			optional match(parent)-[:HAS_SUBCATEGORY*1..50]->(parentCategory) 
			with category, parentCategory, apoc.text.join(reverse(collect(parent.code)),"/") as parentPath
			with category, parentCategory, case when parentPath = "" then parentCategory.code else parentPath + "/" + parentCategory.code end as path
			where path = $parentPath
			with parentCategory, category
			MERGE(parentCategory)-[:HAS_SUBCATEGORY]->(category)
			WITH category
			`
		} else if category.ParentUID != "" {
			result.Parameters["parentUID"] = category.ParentUID
			result.Query += `WITH category match(parentCategory:CatalogueCategory{uid: $parentUID})				
			MERGE(parentCategory)-[:HAS_SUBCATEGORY]->(category)
			WITH category
			`
		}
	} else {
		result.Parameters["uid"] = category.UID
	}

	// check if some group exits - then try to merge all the groups
	if category.Groups != nil {
		//merge all groups
		for idg, group := range category.Groups {
			idGroupString := strconv.Itoa(idg)
			result.Parameters["group_name_"+idGroupString] = group.Name

			groupUid := group.UID
			if groupUid == "" {
				groupUid = uuid.NewString()
			}

			result.Query += fmt.Sprintf("MERGE(group%d:CatalogueCategoryPropertyGroup{uid: '%s'}) SET group%d.name=$group_name_%d  MERGE(category)-[:HAS_GROUP]->(group%d) ", idg, groupUid, idg, idg, idg)
			// merge all properties
			if group.Properties != nil {
				for idp, property := range group.Properties {
					propertyUID := property.UID
					if propertyUID == "" {
						propertyUID = uuid.NewString()
					}
					idPropString := idGroupString + "_" + strconv.Itoa(idp)
					result.Parameters["prop_name_"+idPropString] = property.Name
					result.Parameters["prop_defaultValue_"+idPropString] = property.DefaultValue
					result.Parameters["prop_listOfValues_"+idPropString] = strings.Join(property.ListOfValues, ";")

					result.Query += fmt.Sprintf("MERGE(prop_%s:CatalogueCategoryProperty{uid: '%s'}) SET prop_%s.name=$prop_name_%s, prop_%s.defaultValue=$prop_defaultValue_%s, prop_%s.listOfValues=$prop_listOfValues_%s MERGE(group%d)-[:CONTAINS_PROPERTY]->(prop_%s) ", idPropString, propertyUID, idPropString, idPropString, idPropString, idPropString, idPropString, idPropString, idg, idPropString)

					result.Query += fmt.Sprintf("WITH group%[2]d, prop_%[1]v, category OPTIONAL MATCH(prop_%[1]v)-[r_prop_%[1]v:IS_PROPERTY_TYPE]->() DELETE r_prop_%[1]v WITH group%[2]d, prop_%[1]v, category ", idPropString, idg)

					result.Query += fmt.Sprintf("MATCH(type%s:CatalogueCategoryPropertyType{uid:'%s'}) MERGE(prop_%s)-[:IS_PROPERTY_TYPE]->(type%s) ", idPropString, property.Type.UID, idPropString, idPropString)

					result.Query += fmt.Sprintf("WITH group%[2]d, prop_%[1]v, category OPTIONAL MATCH(prop_%[1]v)-[r_prop_%[1]v:HAS_UNIT]->() DELETE r_prop_%[1]v WITH group%[2]d, prop_%[1]v, category ", idPropString, idg)
					if property.Unit != nil && property.Unit.UID != "" {
						result.Query += fmt.Sprintf("MERGE(unit%s:Unit{uid:'%s'}) MERGE(prop_%s)-[:HAS_UNIT]->(unit%s) ", idPropString, property.Unit.UID, idPropString, idPropString)
					}
				}

			}
		}
	}

	// merge all physical item properties
	if category.PhysicalItemProperties != nil {
		for idp, property := range category.PhysicalItemProperties {
			propertyUID := property.UID
			if propertyUID == "" {
				propertyUID = uuid.NewString()
			}
			idPropString := "PIP_" + strconv.Itoa(idp)
			result.Parameters["prop_name_"+idPropString] = property.Name
			result.Parameters["prop_defaultValue_"+idPropString] = property.DefaultValue
			result.Parameters["prop_listOfValues_"+idPropString] = strings.Join(property.ListOfValues, ";")

			result.Query += fmt.Sprintf("MERGE(prop_%s:CatalogueCategoryProperty{uid: '%s'}) SET prop_%s.name=$prop_name_%s, prop_%s.defaultValue=$prop_defaultValue_%s, prop_%s.listOfValues=$prop_listOfValues_%s MERGE(category)-[:CONTAINS_PHYSICAL_ITEM_PROPERTY]->(prop_%s) ", idPropString, propertyUID, idPropString, idPropString, idPropString, idPropString, idPropString, idPropString, idPropString)

			result.Query += fmt.Sprintf("WITH prop_%[1]v, category OPTIONAL MATCH(prop_%[1]v)-[r_prop_%[1]v:IS_PROPERTY_TYPE]->() DELETE r_prop_%[1]v WITH prop_%[1]v, category ", idPropString)

			result.Query += fmt.Sprintf("MATCH(type%s:CatalogueCategoryPropertyType{uid:'%s'}) MERGE(prop_%s)-[:IS_PROPERTY_TYPE]->(type%s) ", idPropString, property.Type.UID, idPropString, idPropString)

			result.Query += fmt.Sprintf("WITH prop_%[1]v, category OPTIONAL MATCH(prop_%[1]v)-[r_prop_%[1]v:HAS_UNIT]->() DELETE r_prop_%[1]v WITH prop_%[1]v, category ", idPropString)
			if property.Unit != nil && property.Unit.UID != "" {
				result.Query += fmt.Sprintf("MERGE(unit%s:Unit{uid:'%s'}) MERGE(prop_%s)-[:HAS_UNIT]->(unit%s) ", idPropString, property.Unit.UID, idPropString, idPropString)
			}
		}

	}

	//only if updating existing item
	if categoryOld != nil {
		result.Query += "WITH category "
		//process deleted items
		deletedGroupsUids, deletedPropsUids := getCatalogueCategoryDeletedItems(category, categoryOld)

		if len(deletedGroupsUids) > 0 {
			result.Parameters["groupsToDelte"] = deletedGroupsUids
			result.Query += "MATCH(groupsToDelete:CatalogueCategoryPropertyGroup) WHERE groupsToDelete.uid IN $groupsToDelte "
		}
		if len(deletedPropsUids) > 0 {
			result.Parameters["propsToDelte"] = deletedPropsUids
			result.Query += "MATCH(propsToDelete:CatalogueCategoryProperty) WHERE propsToDelete.uid IN $propsToDelte "
		}
		if len(deletedGroupsUids) > 0 {
			result.Query += "DETACH DELETE groupsToDelete "
		}
		if len(deletedPropsUids) > 0 {
			result.Query += "DETACH DELETE propsToDelete "
		}
	}
	result.Query += "return category.uid as uid limit 1"

	result.ReturnAlias = "uid"

	return result
}

func GetCatalogueCategoryItemsCountRecursiveQuery(categoryUID string) (result helpers.DatabaseQuery) {
	result.Query = `MATCH (n:CatalogueCategory{uid:$categoryUID})
	WiTH n
	OPTIONAL MATCH(n)-[:HAS_SUBCATEGORY*1..50]->(subs)<-[:BELONGS_TO_CATEGORY*1..20]-(items) 
	with count(items) as subItemsCount, n
	OPTIONAL MATCH (n)<-[:BELONGS_TO_CATEGORY]-(myItems) 
	WITH subItemsCount, count(myItems) as myItemsCount
	return subItemsCount + myItemsCount as result`
	result.ReturnAlias = "result"
	result.Parameters = make(map[string]interface{})
	result.Parameters["categoryUID"] = categoryUID
	return result
}

func getCatalogueCategoryDeletedItems(category *models.CatalogueCategory, categoryOld *models.CatalogueCategory) (deletedGroupsUids []string, deletedPropsUids []string) {

	for _, oldGroup := range categoryOld.Groups {
		existsGroup := existsGroupByUid(category, oldGroup.UID)
		if existsGroup == nil {
			deletedGroupsUids = append(deletedGroupsUids, oldGroup.UID)
			for _, oldProperty := range oldGroup.Properties {
				deletedPropsUids = append(deletedPropsUids, oldProperty.UID)
			}
		} else {
			for _, oldProperty := range oldGroup.Properties {
				existsProperty := existsPropertyByUid(existsGroup, oldProperty.UID)
				if !existsProperty {
					deletedPropsUids = append(deletedPropsUids, oldProperty.UID)
				}
			}
		}
	}

	// check for deleted physical item properties
	for _, oldProperty := range categoryOld.PhysicalItemProperties {
		existsProperty := existsPhysicalItemPropertyByUid(category, oldProperty.UID)
		if !existsProperty {
			deletedPropsUids = append(deletedPropsUids, oldProperty.UID)
		}
	}

	return deletedGroupsUids, deletedPropsUids
}

func existsGroupByUid(category *models.CatalogueCategory, uid string) (result *models.CatalogueCategoryPropertyGroup) {

	for _, group := range category.Groups {
		if group.UID == uid {
			result = &group
			break
		}
	}

	return result
}

func existsPropertyByUid(category *models.CatalogueCategoryPropertyGroup, uid string) (result bool) {

	for _, property := range category.Properties {
		if property.UID == uid {
			result = true
			break
		}
	}

	return result
}

func existsPhysicalItemPropertyByUid(category *models.CatalogueCategory, uid string) (result bool) {

	for _, property := range category.PhysicalItemProperties {
		if property.UID == uid {
			result = true
			break
		}
	}

	return result
}

func GetUnitsCodebookQuery() (result helpers.DatabaseQuery) {
	result.Query = `MATCH(r:Unit) RETURN {uid: r.uid,name:r.name} as units ORDER BY units.name`
	result.ReturnAlias = "units"
	result.Parameters = make(map[string]interface{})
	return result
}

func GetPropertyTypesCodebookQuery() (result helpers.DatabaseQuery) {
	result.Query = `MATCH(r:CatalogueCategoryPropertyType) RETURN {uid: r.uid,name:r.name} as result ORDER BY id(r)`
	result.ReturnAlias = "result"
	result.Parameters = make(map[string]interface{})
	return result
}

func CatalogueSubCategoriesByParentQuery(uid string) (result helpers.DatabaseQuery) {
	result.Query = `MATCH(category:CatalogueCategory{uid:$uid})
OPTIONAL MATCH p = (category)-[:HAS_SUBCATEGORY*1..20]->(childs)
with collect(p) as paths
CALL apoc.convert.toTree(paths, true, { nodes: {CatalogueCategory: ['uid']}, rels:{HAS_SUBCATEGORY: [""]}}) yield value as result
return result`
	result.ReturnAlias = "result"
	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid
	return result
}

func CatalogueCategoriesForAutocompleteQuery(search string, limit int) (result helpers.DatabaseQuery) {

	result.Query = `MATCH (n:CatalogueCategory)
	WHERE NOT (n)-[:HAS_SUBCATEGORY]->()
	WITH n
	WHERE toLower(n.name) CONTAINS toLower($search)
	OPTIONAL MATCH (parent)-[:HAS_SUBCATEGORY*1..50]->(n)
	WITH n, collect(parent.name) AS parentNames
	RETURN {uid: n.uid, name: n.name + " - " + apoc.text.join(reverse(parentNames), " > ")} AS result
	ORDER BY result.name
	LIMIT $limit;`
	result.ReturnAlias = "result"
	result.Parameters = make(map[string]interface{})
	result.Parameters["search"] = search
	result.Parameters["limit"] = limit

	return result
}

func ManufacturersForAutocompletQuery(search string, limit int) (result helpers.DatabaseQuery) {

	result.Query = `MATCH (n:Manufacturer)
	WHERE toLower(n.name) STARTS WITH toLower($search)
	RETURN {uid: n.uid, name: n.name} AS result
	ORDER BY result.name
	LIMIT $limit;`
	result.ReturnAlias = "result"
	result.Parameters = make(map[string]interface{})
	result.Parameters["search"] = search
	result.Parameters["limit"] = limit

	return result
}

// save new catalogue item query
func NewCatalogueItemQuery(item *models.CatalogueItem, userUID string) (result helpers.DatabaseQuery) {

	result.Parameters = make(map[string]interface{})
	result.Parameters["name"] = strings.TrimSpace(item.Name)
	result.Parameters["description"] = item.Description
	result.Parameters["categoryUid"] = item.Category.UID
	result.Parameters["userUID"] = userUID
	result.Parameters["manufacturerUrl"] = item.ManufacturerUrl
	result.Parameters["catalogueNumber"] = strings.TrimSpace(item.CatalogueNumber)

	result.Query = `
	MATCH(u:User{uid: $userUID})
	WITH u
	MATCH(cat:CatalogueCategory{uid: $categoryUid})
	WITH u, cat
	CREATE(item:CatalogueItem{  uid: apoc.create.uuid(),
								name: $name, 
								catalogueNumber: $catalogueNumber,
								description: $description,	
								lastUpdateTime: datetime(),						
								manufacturerUrl: $manufacturerUrl })
	CREATE(item)-[:BELONGS_TO_CATEGORY]->(cat)
	CREATE(item)-[:WAS_UPDATED_BY{ at: datetime(), action: "INSERT" }]->(u)
	`
	if item.Supplier != nil && item.Supplier.UID != "" {
		result.Query += `
		WITH item
		MATCH(s:Supplier{uid: $supplierUid})
		CREATE(item)-[:HAS_SUPPLIER]->(s)
		`
		result.Parameters["supplierUid"] = item.Supplier.UID
	}

	for idxProp, prop := range item.Details {

		propIdx := fmt.Sprintf("prop%d", idxProp)
		propUidIdx := fmt.Sprintf("propUID%d", idxProp)
		propValueIdx := fmt.Sprintf("propValue%d", idxProp)
		propValueRelIdx := fmt.Sprintf("propValueRel%d", idxProp)
		result.Parameters[propUidIdx] = prop.Property.UID

		result.Query += fmt.Sprintf(`
		WITH item
		MATCH(%[4]s:CatalogueCategoryProperty{uid: $%[2]s})
		MERGE(item)-[%[1]s:HAS_CATALOGUE_PROPERTY]->(%[4]s)
		SET %[1]s.value = $%[3]s
		`, propValueRelIdx, propUidIdx, propValueIdx, propIdx)

		if prop.Value != nil && prop.Value != "" {

			// check prop.Value type, if its map[string]interface{} then marshal it to json string
			if prop.Property.Type.Code == "range" {
				jsonValue, err := json.Marshal(prop.Value)
				if err == nil {
					result.Parameters[propValueIdx] = string(jsonValue)
				} else {
					// this will throw error in the query
					result.Parameters[propValueIdx] = prop.Value
				}
			} else {
				result.Parameters[propValueIdx] = prop.Value
			}
		} else {
			result.Parameters[propValueIdx] = ""
		}
	}

	result.Query += `RETURN DISTINCT item.uid as uid;`

	result.ReturnAlias = "uid"

	return result
}

// save existing catalogue item query
func UpdateCatalogueItemQuery(item *models.CatalogueItem, oldItem *models.CatalogueItem, userUID string) (result helpers.DatabaseQuery) {

	result.Parameters = make(map[string]interface{})
	result.Parameters["userUID"] = userUID
	result.Parameters["uid"] = item.Uid

	result.Query = `
	MATCH(u:User{uid: $userUID})
	WITH u	
	MATCH(item:CatalogueItem{uid: $uid})	
	SET item.lastUpdateTime = datetime()
	CREATE(item)-[:WAS_UPDATED_BY{ at: datetime(), action: "UPDATE" }]->(u)
	WITh item
	`

	helpers.AutoResolveObjectToUpdateQuery(&result, *item, *oldItem, "item")

	for idxProp, prop := range item.Details {

		propIdx := fmt.Sprintf("prop%d", idxProp)
		propUidIdx := fmt.Sprintf("propUID%d", idxProp)
		propValueIdx := fmt.Sprintf("propValue%d", idxProp)
		propValueRelIdx := fmt.Sprintf("propValueRel%d", idxProp)
		result.Parameters[propUidIdx] = prop.Property.UID

		result.Query += fmt.Sprintf(`
		WITH item
		MATCH(%[4]s:CatalogueCategoryProperty{uid: $%[2]s})
		MERGE(item)-[%[1]s:HAS_CATALOGUE_PROPERTY]->(%[4]s)
		SET %[1]s.value = $%[3]s
		`, propValueRelIdx, propUidIdx, propValueIdx, propIdx)

		if prop.Value != nil && prop.Value != "" {

			// check prop.Value type, if its map[string]interface{} then marshal it to json string
			if prop.Property.Type.Code == "range" {
				jsonValue, err := json.Marshal(prop.Value)
				if err == nil {
					result.Parameters[propValueIdx] = string(jsonValue)
				} else {
					// this will throw error in the query
					result.Parameters[propValueIdx] = prop.Value
				}
			} else {
				result.Parameters[propValueIdx] = prop.Value
			}
		} else {
			result.Parameters[propValueIdx] = ""
		}
	}

	//finally delete all properties that are not in the new item
	for _, oldProp := range oldItem.Details {
		delete := true
		for _, newProp := range item.Details {
			if oldProp.Property.UID == newProp.Property.UID {
				delete = false
				break
			}
		}
		if delete {
			result.Query += fmt.Sprintf(`
			WITH item
			MATCH(propToDelete:CatalogueCategoryProperty{uid: "%s"})
			OPTIONAL MATCH(item)-[r_propToDelete:HAS_CATALOGUE_PROPERTY]->(propToDelete)
			DELETE r_propToDelete
			`, oldProp.Property.UID)
		}
	}

	result.Query += `RETURN DISTINCT item.uid as uid;`

	result.ReturnAlias = "uid"

	return result
}

// PatchCatalogueItemQuery builds a partial-update Cypher query for a catalogue item.
// Only fields with non-nil presence markers in `fields` produce SET / MERGE segments.
// A JSON-serialized changes array is attached to the WAS_UPDATED_BY relationship for audit.
//
// Query shape: PHASE 1 matches every referenced node (user, item with lastUpdateTime guard,
// supplier, category, each detail property), PHASE 2 performs all writes, PHASE 3 writes
// the audit relationship and returns. This ordering guarantees that if any reference is
// missing or the timestamp guard fails, the whole query yields zero rows and NO writes
// execute — not even lastUpdateTime advances. (The write transaction also rolls back on
// the ERR_NO_ROWS that results, but structuring the query this way makes partial-write
// safety independent of transaction-scope guarantees.)
//
// The item MATCH includes lastUpdateTime as a precondition: concurrent writes that
// advance the timestamp between service-layer read and this query will make the MATCH
// return zero rows, causing no writes and a missing-record response the service maps to 409.
//
// Detail audit metadata (field name, type) is sourced from originalItem.Details — which
// service.GetCatalogueItemWithDetailsByUid augments with the canonical property set of the
// item's category — so payload-supplied Property.Name/Type.Code cannot spoof the audit log.
// Unknown property UIDs fall back to the payload (and the service layer rejects them).
func PatchCatalogueItemQuery(uid string, fields *models.PatchCatalogueItemFields, originalItem *models.CatalogueItem, userUID string) (result helpers.DatabaseQuery) {

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid
	result.Parameters["userUID"] = userUID
	// Neo4j datetime() has nanosecond precision; epochMillis alone would truncate
	// sub-millisecond differences and let concurrent writes inside the same ms race through.
	// Compare epochSeconds + nanosecond (0-999_999_999 within the second) for full precision.
	result.Parameters["lastUpdateTimeEpochSeconds"] = originalItem.LastUpdateTime.Unix()
	result.Parameters["lastUpdateTimeNanosecond"] = originalItem.LastUpdateTime.Nanosecond()

	var changes []helpers.ChangeEntry

	// Track variables that must be carried through subsequent WITH clauses.
	carry := []string{"u", "item"}

	// =====  PHASE 1 — all MATCHes (validate refs before any write)  =====

	result.Query = `
	MATCH(u:User{uid: $userUID})
	WITH u
	MATCH(item:CatalogueItem{uid: $uid})
	WHERE item.lastUpdateTime.epochSeconds = $lastUpdateTimeEpochSeconds
	  AND item.lastUpdateTime.nanosecond = $lastUpdateTimeNanosecond
	`

	settingSupplier := fields.Supplier != nil && fields.Supplier.Value != nil && fields.Supplier.Value.UID != ""
	if settingSupplier {
		result.Parameters["supplierUid"] = fields.Supplier.Value.UID
		result.Query += ` WITH ` + strings.Join(carry, ", ") + ` MATCH(newSup:Supplier{uid: $supplierUid}) `
		carry = append(carry, "newSup")
	}

	if fields.Category != nil && fields.Category.UID != "" {
		result.Parameters["categoryUid"] = fields.Category.UID
		result.Query += ` WITH ` + strings.Join(carry, ", ") + ` MATCH(newCat:CatalogueCategory{uid: $categoryUid}) `
		carry = append(carry, "newCat")
	}

	if fields.Details != nil {
		for i, detail := range *fields.Details {
			propAlias := fmt.Sprintf("pp%d", i)
			propUIDKey := fmt.Sprintf("propUID%d", i)
			result.Parameters[propUIDKey] = detail.Property.UID
			result.Query += ` WITH ` + strings.Join(carry, ", ") + fmt.Sprintf(` MATCH(%s:CatalogueCategoryProperty{uid: $%s}) `, propAlias, propUIDKey)
			carry = append(carry, propAlias)
		}
	}

	// Consolidating WITH so subsequent clauses see all matched variables.
	result.Query += ` WITH ` + strings.Join(carry, ", ") + ` `

	// =====  PHASE 2 — all writes  =====

	result.Query += ` SET item.lastUpdateTime = datetime() `

	if fields.Name != nil {
		result.Parameters["name"] = *fields.Name
		result.Query += ` SET item.name = $name `
		changes = helpers.AppendIfChanged(changes, "name", helpers.ChangeTypeString, originalItem.Name, *fields.Name)
	}

	if fields.CatalogueNumber != nil {
		result.Parameters["catalogueNumber"] = *fields.CatalogueNumber
		result.Query += ` SET item.catalogueNumber = $catalogueNumber `
		changes = helpers.AppendIfChanged(changes, "catalogueNumber", helpers.ChangeTypeString, originalItem.CatalogueNumber, *fields.CatalogueNumber)
	}

	applyOptionalString := func(opt *models.Optional[string], paramKey, cypherField, changeField string, oldVal *string) {
		if opt == nil {
			return
		}
		if opt.Value != nil {
			result.Parameters[paramKey] = *opt.Value
		} else {
			result.Parameters[paramKey] = nil
		}
		result.Query += fmt.Sprintf(` SET item.%s = $%s `, cypherField, paramKey)
		changes = helpers.AppendIfChanged(changes, changeField, helpers.ChangeTypeString, stringPtrToAny(oldVal), stringPtrToAny(opt.Value))
	}

	applyOptionalString(fields.Description, "description", "description", "description", originalItem.Description)
	applyOptionalString(fields.ManufacturerUrl, "manufacturerUrl", "manufacturerUrl", "manufacturerUrl", originalItem.ManufacturerUrl)
	applyOptionalString(fields.ManufacturerNumber, "manufacturerNumber", "manufacturerNumber", "manufacturerNumber", originalItem.ManufacturerNumber)

	if fields.Supplier != nil {
		result.Query += ` WITH ` + strings.Join(carry, ", ") + ` OPTIONAL MATCH (item)-[oldSup:HAS_SUPPLIER]->() DELETE oldSup `
		if settingSupplier {
			result.Query += ` WITH ` + strings.Join(carry, ", ") + ` MERGE(item)-[:HAS_SUPPLIER]->(newSup) `
		}
		var oldSup, newSup interface{}
		if originalItem.Supplier != nil {
			oldSup = originalItem.Supplier
		}
		if fields.Supplier.Value != nil {
			newSup = fields.Supplier.Value
		}
		changes = helpers.AppendIfChanged(changes, "supplier", helpers.ChangeTypeCodebook, oldSup, newSup)
	}

	if fields.Category != nil && fields.Category.UID != "" {
		result.Query += ` WITH ` + strings.Join(carry, ", ") + ` OPTIONAL MATCH (item)-[oldCat:BELONGS_TO_CATEGORY]->() DELETE oldCat `
		result.Query += ` WITH ` + strings.Join(carry, ", ") + ` MERGE(item)-[:BELONGS_TO_CATEGORY]->(newCat) `
		changes = helpers.AppendIfChanged(changes, "category", helpers.ChangeTypeCodebook, originalItem.Category, *fields.Category)
	}

	if fields.Details != nil {
		for i, detail := range *fields.Details {
			propAlias := fmt.Sprintf("pp%d", i)
			propValKey := fmt.Sprintf("propValue%d", i)

			oldDetail := findDetailByPropUID(originalItem.Details, detail.Property.UID)

			// Source name/type from DB (originalItem) to prevent audit spoofing.
			// Fall back to payload if not found (service layer rejects unknown UIDs upstream).
			typeCode := detail.Property.Type.Code
			propName := detail.Property.Name
			if oldDetail != nil {
				if oldDetail.Property.Type.Code != "" {
					typeCode = oldDetail.Property.Type.Code
				}
				if oldDetail.Property.Name != "" {
					propName = oldDetail.Property.Name
				}
			}

			newStored := encodeDetailValueForStorage(detail.Value, typeCode)
			result.Parameters[propValKey] = newStored

			result.Query += fmt.Sprintf(` MERGE(item)-[r_%[1]s:HAS_CATALOGUE_PROPERTY]->(%[1]s) SET r_%[1]s.value = $%[2]s `, propAlias, propValKey)

			// Normalize both sides through encodeDetailValueForStorage so type mismatches
			// don't register as changes:
			//   - payload int 50 vs stored string "50"
			//   - range re-read as RangeFloat64Nullable struct vs re-marshaled JSON string
			//   - map[string]interface{} from FE vs struct from DB read
			var oldForCompare interface{}
			if oldDetail != nil {
				oldForCompare = encodeDetailValueForStorage(oldDetail.Value, typeCode)
			}
			newForCompare := newStored
			changeType := mapPropertyTypeToChangeType(typeCode)
			changes = helpers.AppendIfChanged(changes, propName, changeType, oldForCompare, newForCompare)
		}
	}

	// =====  PHASE 3 — audit relationship + return  =====

	result.Parameters["changes"] = helpers.MarshalChanges(changes)
	result.Query += `
	CREATE(item)-[:WAS_UPDATED_BY{ at: datetime(), action: "UPDATE", changes: $changes }]->(u)
	RETURN item.uid as uid
	`

	result.ReturnAlias = "uid"
	return result
}

// encodeDetailValueForStorage normalizes a detail value to the string representation
// the DB stores for HAS_CATALOGUE_PROPERTY.value. range → canonical JSON via
// helpers.RangeFloat64Nullable (fixed key order regardless of input shape — map, struct,
// or pre-marshaled string), nil → nil, everything else → fmt.Sprintf("%v", v) which
// matches Neo4j's toString() for numbers/bools.
func encodeDetailValueForStorage(value interface{}, typeCode string) interface{} {
	if value == nil {
		return nil
	}
	if s, ok := value.(string); ok && s == "" {
		return ""
	}
	if typeCode == "range" {
		r := coerceToRange(value)
		if b, err := json.Marshal(r); err == nil {
			return string(b)
		}
		return value
	}
	return fmt.Sprintf("%v", value)
}

// coerceToRange maps heterogeneous inputs into the canonical helpers.RangeFloat64Nullable
// shape so both sides of a change comparison produce byte-identical JSON.
// Handles: already-canonical struct (re-read via GetCatalogueItemWithDetailsByUid),
// JSON string (raw DB storage form), and map[string]interface{} (FE payload).
func coerceToRange(v interface{}) helpers.RangeFloat64Nullable {
	var r helpers.RangeFloat64Nullable
	switch x := v.(type) {
	case helpers.RangeFloat64Nullable:
		return x
	case string:
		_ = json.Unmarshal([]byte(x), &r)
		return r
	default:
		if b, err := json.Marshal(v); err == nil {
			_ = json.Unmarshal(b, &r)
		}
		return r
	}
}

func stringPtrToAny(s *string) interface{} {
	if s == nil {
		return nil
	}
	return *s
}

func mapPropertyTypeToChangeType(code string) helpers.ChangeType {
	switch code {
	case "number":
		return helpers.ChangeTypeNumber
	case "date":
		return helpers.ChangeTypeDate
	case "boolean":
		return helpers.ChangeTypeBoolean
	default:
		return helpers.ChangeTypeString
	}
}

func findDetailByPropUID(details []models.CatalogueItemDetail, propUID string) *models.CatalogueItemDetail {
	for i := range details {
		if details[i].Property.UID == propUID {
			return &details[i]
		}
	}
	return nil
}

// delete catalogue item query
func DeleteCatalogueItemQuery(itemUid string, userUID string) (result helpers.DatabaseQuery) {

	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = itemUid
	result.Parameters["userUID"] = userUID

	result.Query = `
	MATCH(u:User{uid: $userUID})
	OPTIONAL MATCH(ci:CatalogueItem{uid: $uid})<-[:IS_BASED_ON]-(i) 
	WITH count(i) as itemsCount, ci, u
	CALL apoc.do.when(itemsCount = 0, 'MATCH(ci:CatalogueItem{uid: uid}) DETACH DELETE ci CREATE(i:CatalogueItemDeleted{uid: uid})-[:WAS_UPDATED_BY{ at: datetime(), action: "DELETE" }]->(u) return itemsCount', 'return itemsCount', {itemsCount: itemsCount, u:u, uid: $uid})
	YIELD value	
	RETURN value.itemsCount as itemsCount;`

	result.ReturnAlias = "itemsCount"

	return result
}

func CatalogueCategoriesTreeQuery(search string) (result helpers.DatabaseQuery) {

	//get catalogue categories as tree
	result.Query = `
	MATCH (parentCat:CatalogueCategory)
	WHERE NOT (parentCat)<-[:HAS_SUBCATEGORY]-()
	WITH parentCat
	OPTIONAL MATCH path = (parentCat)-[:HAS_SUBCATEGORY*0..50]->(children)
	WHERE toLower(parentCat.name) contains $search or toLower(children.name) contains $search
	WITH collect(path) AS paths
	CALL apoc.convert.toTree(paths, true, {
	  nodes: {CatalogueCategory: ['uid', 'name']}
	})
	YIELD value
	RETURN value as tree;`

	result.ReturnAlias = "tree"
	result.Parameters = make(map[string]interface{})
	result.Parameters["search"] = strings.ToLower(search)

	return result
}

func CatalogueItemStatisticsQuery(uid string) (result helpers.DatabaseQuery) {

	result.Query = `
	MATCH (ci:CatalogueItem{uid: $uid})<-[:IS_BASED_ON]-(itm)<-[:HAS_ORDER_LINE]-(o{deleted: false})-[:BELONGS_TO_FACILITY]->(f)
	OPTIONAL MATCH (itm)-[:HAS_ITEM_USAGE]->(usg)
	WITH
	f.name AS facility,
	COALESCE(COUNT(itm), 0) AS facilityCount,
	SUM(CASE WHEN usg.code = "spare-part" THEN 1 ELSE 0 END) AS sparePartsCount,
	SUM(CASE WHEN usg.code = "in-system-part" THEN 1 ELSE 0 END) AS inSystemPartsCount,
	SUM(CASE WHEN usg.code = "experimental-loan-pool-part" THEN 1 ELSE 0 END) AS experimentalLoanPoolPartsCount,
	SUM(CASE WHEN usg.code = "test-and-measurement-equipment" THEN 1 ELSE 0 END) AS testAndMeasurementPartsCount,
	SUM(CASE WHEN usg.code = "stock-item" THEN 1 ELSE 0 END) AS stockItemsCount,
	SUM(CASE WHEN usg.code = "other" OR usg IS NULL THEN 1 ELSE 0 END) AS othersCount
	RETURN{
		facilityName: facility, 
		total: facilityCount,
		sparePartsCount: sparePartsCount,
		inSystemPartsCount: inSystemPartsCount,
		experimentalLoanPoolPartsCount: experimentalLoanPoolPartsCount,
		testAndMeasurementPartsCount: testAndMeasurementPartsCount, 
		stockItemsCount: stockItemsCount,
		othersCount: othersCount} as result;`

	result.ReturnAlias = "result"
	result.Parameters = make(map[string]interface{})
	result.Parameters["uid"] = uid

	return result
}

func CatalogueItemsOverallStatisticsQuery() (result helpers.DatabaseQuery) {

	result.Query = `
	MATCH (ci)<-[:IS_BASED_ON]-(itm)<-[:HAS_ORDER_LINE]-(o{deleted: false})-[:BELONGS_TO_FACILITY]->(f)
	OPTIONAL MATCH (itm)-[:HAS_ITEM_USAGE]->(usg)
	WITH
	f.name AS facility,
	COALESCE(COUNT(itm), 0) AS facilityCount,
	SUM(CASE WHEN usg.code = "spare-part" THEN 1 ELSE 0 END) AS sparePartsCount,
	SUM(CASE WHEN usg.code = "in-system-part" THEN 1 ELSE 0 END) AS inSystemPartsCount,
	SUM(CASE WHEN usg.code = "experimental-loan-pool-part" THEN 1 ELSE 0 END) AS experimentalLoanPoolPartsCount,
	SUM(CASE WHEN usg.code = "test-and-measurement-equipment" THEN 1 ELSE 0 END) AS testAndMeasurementPartsCount,
	SUM(CASE WHEN usg.code = "stock-item" THEN 1 ELSE 0 END) AS stockItemsCount,
	SUM(CASE WHEN usg.code = "other" OR usg IS NULL THEN 1 ELSE 0 END) AS othersCount
	RETURN{
		facilityName: facility, 
		total: facilityCount,
		sparePartsCount: sparePartsCount,
		inSystemPartsCount: inSystemPartsCount,
		experimentalLoanPoolPartsCount: experimentalLoanPoolPartsCount,
		testAndMeasurementPartsCount: testAndMeasurementPartsCount, 
		stockItemsCount: stockItemsCount,
		othersCount: othersCount} as result;`

	result.ReturnAlias = "result"

	return result
}
