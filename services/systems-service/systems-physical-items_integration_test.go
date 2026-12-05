//go:build neo4jintegration

// Integration tests for GET /v1/physical-items and the shared placement fixture (see the header
// of systems-patch_integration_test.go for the disposable Neo4j).
package systemsService

import (
	"testing"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/neo4j/neo4j-go-driver/v4/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// placementFixture extends integrationFixture + containersFixture:
//
//	s-root (resp. Olga) > s-tu > s-ks [i-1 EUN1]       > s-empty (empty)
//	                           > s-spare [i-2 EUN2]      IS_SPARE_FOR s-ks, s-ks2
//	                           > s-ks2 (empty, minimalSpareParstCount 1)
//	                           > s-holder3 [i-3 EUN3, undelivered]
//	                           > s-busy [i-6 EUN6] > s-busy-child
//	       > s-stock (STOCK) > s-stock-1 [i-4 EUN4]
//	       > s-trash (TRASH) > s-trash-1 [i-5 EUN5]
//	facility A: s-foreign [i-9 EUN9]
const placementFixture = `
MATCH (f:Facility{code: 'B'})
MATCH (fa:Facility{code: 'A'})
MATCH (tu:System{uid: 's-tu'}), (ks:System{uid: 's-ks'}), (spare:System{uid: 's-spare'})
MATCH (stock:System{uid: 's-stock'}), (trash:System{uid: 's-trash'}), (foreign:System{uid: 's-foreign'})
MATCH (ci1:CatalogueItem{uid: 'ci-1'}), (usage:ItemUsage{uid: 'iu-1'}), (usage2:ItemUsage{uid: 'iu-2'})
CREATE (f)-[:HAS_DEFAULT_SYSTEM{purpose: 'STOCK'}]->(stock)
CREATE (f)-[:HAS_DEFAULT_SYSTEM{purpose: 'TRASH'}]->(trash)
CREATE (:ItemCondition{uid: 'ic-2', name: 'Damaged'})
CREATE (ci2:CatalogueItem{uid: 'ci-2', name: 'Valve V', catalogueNumber: 'VV-2'})
SET spare.lastUpdateTime = datetime('2026-02-01T10:00:00Z')
CREATE (empty:System{uid: 's-empty', name: 'Empty slot', systemLevel: 'SUBSYSTEMS_AND_PARTS', deleted: false, lastUpdateTime: datetime('2026-02-02T10:00:00Z')})-[:BELONGS_TO_FACILITY]->(f)
CREATE (ks)-[:HAS_SUBSYSTEM]->(empty)
CREATE (ks2:System{uid: 's-ks2', name: 'Key 2', systemLevel: 'KEY_SYSTEMS', deleted: false, minimalSpareParstCount: 1})-[:BELONGS_TO_FACILITY]->(f)
CREATE (tu)-[:HAS_SUBSYSTEM]->(ks2)
CREATE (spare)-[:IS_SPARE_FOR{coverage: 0.5}]->(ks2)
CREATE (h3:System{uid: 's-holder3', name: 'Holder 3', systemCode: 'H-3', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
CREATE (tu)-[:HAS_SUBSYSTEM]->(h3)
CREATE (busy:System{uid: 's-busy', name: 'Busy', deleted: false, isTreeNode: true})-[:BELONGS_TO_FACILITY]->(f)
CREATE (busyChild:System{uid: 's-busy-child', name: 'Busy child', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
CREATE (tu)-[:HAS_SUBSYSTEM]->(busy)
CREATE (busy)-[:HAS_SUBSYSTEM]->(busyChild)
CREATE (st1:System{uid: 's-stock-1', name: 'Valve V · EUN EUN4', systemLevel: 'SUBSYSTEMS_AND_PARTS', deleted: false, containerHolder: true})-[:BELONGS_TO_FACILITY]->(f)
CREATE (stock)-[:HAS_SUBSYSTEM]->(st1)
CREATE (tr1:System{uid: 's-trash-1', name: 'Pump X · EUN EUN5', systemLevel: 'TRASH', deleted: false, containerHolder: true})-[:BELONGS_TO_FACILITY]->(f)
CREATE (trash)-[:HAS_SUBSYSTEM]->(tr1)
CREATE (i2:Item{uid: 'i-2', name: 'Pump X #2', eun: 'EUN2', serialNumber: 'SN2'})-[:IS_BASED_ON]->(ci1)
CREATE (i2)-[:HAS_ITEM_USAGE]->(usage2)
CREATE (spare)-[:CONTAINS_ITEM]->(i2)
CREATE (i3:Item{uid: 'i-3', name: 'Valve #3', eun: 'EUN3'})-[:IS_BASED_ON]->(ci2)
CREATE (h3)-[:CONTAINS_ITEM]->(i3)
CREATE (o2:Order{uid: 'o-2', name: 'PO-2'})-[:BELONGS_TO_FACILITY]->(f)
CREATE (o2)-[:HAS_ORDER_LINE{isDelivered: false}]->(i3)
CREATE (i4:Item{uid: 'i-4', name: 'Valve #4', eun: 'EUN4'})-[:IS_BASED_ON]->(ci2)
CREATE (st1)-[:CONTAINS_ITEM]->(i4)
CREATE (i5:Item{uid: 'i-5', name: 'Pump X #5', eun: 'EUN5'})-[:IS_BASED_ON]->(ci1)
CREATE (tr1)-[:CONTAINS_ITEM]->(i5)
CREATE (i6:Item{uid: 'i-6', name: 'Pump X #6', eun: 'EUN6'})-[:IS_BASED_ON]->(ci1)
CREATE (i6)-[:HAS_ITEM_USAGE]->(usage)
CREATE (busy)-[:CONTAINS_ITEM]->(i6)
CREATE (i9:Item{uid: 'i-9', name: 'Foreign', eun: 'EUN9'})-[:IS_BASED_ON]->(ci1)
CREATE (foreign)-[:CONTAINS_ITEM]->(i9)
`

func placementService(t *testing.T) (*SystemsService, neo4j.Driver) {
	svc, driver := containersService(t)
	seed(t, driver, placementFixture)
	return svc, driver
}

func searchUIDs(rows []models.PhysicalItemSearchRow) []string {
	uids := make([]string, 0, len(rows))
	for _, r := range rows {
		uids = append(uids, r.UID)
	}
	return uids
}

func page(n, size int) *helpers.Pagination { return &helpers.Pagination{Page: n, PageSize: size} }

func TestIntegration_SearchPhysicalItemsDefaultHidesUndelivered(t *testing.T) {
	svc, _ := placementService(t)

	res, err := svc.SearchPhysicalItems("B", models.PhysicalItemSearch{}, page(1, 50))
	require.NoError(t, err)
	assert.Equal(t, []string{"i-1", "i-2", "i-4", "i-5", "i-6"}, searchUIDs(res.Data), "sorted by EUN, facility-scoped, undelivered hidden")
	assert.Equal(t, int64(5), res.TotalCount)

	row := res.Data[0]
	assert.Equal(t, "EUN1", *row.EUN)
	assert.Equal(t, "SN1", *row.SerialNumber)
	assert.True(t, row.IsDelivered)
	require.NotNil(t, row.CatalogueItem)
	assert.Equal(t, "Pump X", row.CatalogueItem.Name)
	assert.Equal(t, "PX-1", *row.CatalogueItem.CatalogueNumber)
	assert.Equal(t, "iu-1", row.ItemUsage.UID)
	assert.Nil(t, row.ConditionStatus)
	require.NotNil(t, row.Holder)
	assert.Equal(t, "s-ks", row.Holder.UID)
	assert.Equal(t, []models.SystemSimpleResponse{{UID: "s-root", Name: "Root"}, {UID: "s-tu", Name: "TU"}}, row.Holder.ParentPath)
	assert.Nil(t, row.InContainer)

	all, err := svc.SearchPhysicalItems("B", models.PhysicalItemSearch{IncludeUndelivered: true}, page(1, 50))
	require.NoError(t, err)
	assert.Equal(t, int64(6), all.TotalCount)
	assert.Equal(t, "i-3", all.Data[2].UID)
	assert.False(t, all.Data[2].IsDelivered)
	assert.Equal(t, "H-3", *all.Data[2].Holder.SystemCode)
}

func TestIntegration_SearchPhysicalItemsFilters(t *testing.T) {
	svc, _ := placementService(t)
	str := func(s string) *string { return &s }

	cases := map[string]struct {
		filter models.PhysicalItemSearch
		want   []string
	}{
		"eun":                {models.PhysicalItemSearch{Search: "eun3", IncludeUndelivered: true}, []string{"i-3"}},
		"serial":             {models.PhysicalItemSearch{Search: "sn2"}, []string{"i-2"}},
		"catalogue number":   {models.PhysicalItemSearch{Search: "vv-2", IncludeUndelivered: true}, []string{"i-3", "i-4"}},
		"catalogue name":     {models.PhysicalItemSearch{Search: "VALVE"}, []string{"i-4"}},
		"spareFor":           {models.PhysicalItemSearch{SpareFor: str("s-ks")}, []string{"i-2"}},
		"stock":              {models.PhysicalItemSearch{Container: str("STOCK")}, []string{"i-4"}},
		"trash":              {models.PhysicalItemSearch{Container: str("TRASH")}, []string{"i-5"}},
		"other facility eun": {models.PhysicalItemSearch{Search: "EUN9"}, []string{}},
	}
	for name, tc := range cases {
		res, err := svc.SearchPhysicalItems("B", tc.filter, page(1, 50))
		require.NoError(t, err, name)
		assert.Equal(t, tc.want, searchUIDs(res.Data), name)
	}

	stock, err := svc.SearchPhysicalItems("B", models.PhysicalItemSearch{Container: str("STOCK")}, page(1, 50))
	require.NoError(t, err)
	assert.Equal(t, "STOCK", *stock.Data[0].InContainer)
	assert.Equal(t, []models.SystemSimpleResponse{{UID: "s-root", Name: "Root"}, {UID: "s-stock", Name: "Stock"}}, stock.Data[0].Holder.ParentPath)
}

func TestIntegration_SearchPhysicalItemsPagination(t *testing.T) {
	svc, _ := placementService(t)
	res, err := svc.SearchPhysicalItems("B", models.PhysicalItemSearch{}, page(2, 2))
	require.NoError(t, err)
	assert.Equal(t, int64(5), res.TotalCount)
	assert.Equal(t, []string{"i-4", "i-5"}, searchUIDs(res.Data))
}

func TestIntegration_SearchPhysicalItemsUnplacedAndCombinedFilters(t *testing.T) {
	svc, driver := placementService(t)
	seed(t, driver, `MATCH (o:Order{uid: 'o-2'}) CREATE (o)-[:HAS_ORDER_LINE{isDelivered: true}]->(:Item{uid: 'i-7', eun: 'EUN7'})`)
	res, err := svc.SearchPhysicalItems("B", models.PhysicalItemSearch{Search: "eun7"}, page(1, 50))
	require.NoError(t, err)
	require.Equal(t, []string{"i-7"}, searchUIDs(res.Data), "legacy unplaced item found through its order")
	assert.Nil(t, res.Data[0].Holder)
	assert.Nil(t, res.Data[0].InContainer)

	spare, stock := "s-ks", "STOCK"
	res, err = svc.SearchPhysicalItems("B", models.PhysicalItemSearch{SpareFor: &spare, Container: &stock}, page(1, 50))
	require.NoError(t, err)
	assert.Empty(t, res.Data, "spare holder is not in Stock")
	assert.Equal(t, int64(0), res.TotalCount)
}
