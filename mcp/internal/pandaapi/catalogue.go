package pandaapi

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
)

// CatalogueProperty is one property value of a catalogue item.
type CatalogueProperty struct {
	Group    string `json:"propertyGroup"`
	Property struct {
		Name string `json:"name"`
		Unit *Ref   `json:"unit"`
	} `json:"property"`
	Value any `json:"value"`
}

// CatalogueItem is an item of the equipment catalogue. Images and who last
// changed it are not decoded. The API doesn't return ManufacturerNumber
// yet: its item queries leave it out.
type CatalogueItem struct {
	UID                string              `json:"uid"`
	Name               string              `json:"name"`
	CatalogueNumber    string              `json:"catalogueNumber"`
	Description        string              `json:"description"`
	ManufacturerNumber string              `json:"manufacturerNumber"`
	ManufacturerURL    string              `json:"manufacturerUrl"`
	LastUpdateTime     string              `json:"lastUpdateTime"`
	Category           *Ref                `json:"category"`
	Supplier           *Ref                `json:"supplier"`
	Properties         []CatalogueProperty `json:"details"`
}

// CatalogueItemsPage is one page of catalogue items.
type CatalogueItemsPage struct {
	Items      []CatalogueItem `json:"data"`
	TotalCount int             `json:"totalCount"`
}

// CatalogueQuery selects catalogue items.
type CatalogueQuery struct {
	// Text matches name, description, catalogue number and supplier. The
	// API means to match property values too, but its query looks for the
	// wrong node label, so they never match.
	Text string
	// CategoryUID includes the category's subcategories.
	CategoryUID string
	// Supplier matches part of the supplier's name.
	Supplier string
	// Page is 1-based.
	Page     int
	PageSize int
}

// SearchCatalogueItems lists catalogue items.
func (c *Client) SearchCatalogueItems(ctx context.Context, token string, q CatalogueQuery) (CatalogueItemsPage, error) {
	query := url.Values{
		"page":     {strconv.Itoa(q.Page)},
		"pageSize": {strconv.Itoa(q.PageSize)},
	}
	if q.Text != "" {
		query.Set("search", q.Text)
	}
	if q.CategoryUID != "" {
		query.Set("categoryUID", q.CategoryUID)
	}
	if q.Supplier != "" {
		filter, err := json.Marshal([]columnFilter{{ID: "supplier", Value: q.Supplier}})
		if err != nil {
			return CatalogueItemsPage{}, err
		}
		query.Set("columnFilter", string(filter))
	}

	var page CatalogueItemsPage
	err := c.getJSON(ctx, "/v1/catalogue/items", query, token, &page)
	return page, err
}

// GetCatalogueItem returns one catalogue item with its properties. The API
// answers an unknown UID with ErrServerError, not ErrNotFound.
func (c *Client) GetCatalogueItem(ctx context.Context, token, uid string) (CatalogueItem, error) {
	var item CatalogueItem
	err := c.getJSON(ctx, "/v1/catalogue/item/"+url.PathEscape(uid), nil, token, &item)
	return item, err
}

// CatalogueItemStatistics counts the physical items of a catalogue item in
// one facility, by how they are used.
type CatalogueItemStatistics struct {
	Facility             string `json:"facilityName"`
	Total                int    `json:"total"`
	InSystems            int    `json:"inSystemPartsCount"`
	SpareParts           int    `json:"sparePartsCount"`
	InStock              int    `json:"stockItemsCount"`
	TestAndMeasurement   int    `json:"testAndMeasurementPartsCount"`
	ExperimentalLoanPool int    `json:"experimentalLoanPoolPartsCount"`
	Others               int    `json:"othersCount"`
}

// GetCatalogueItemStatistics returns how many physical items of a catalogue
// item exist, per facility.
func (c *Client) GetCatalogueItemStatistics(ctx context.Context, token, uid string) ([]CatalogueItemStatistics, error) {
	var stats []CatalogueItemStatistics
	err := c.getJSON(ctx, "/v1/catalogue/item/"+url.PathEscape(uid)+"/statistics", nil, token, &stats)
	return stats, err
}

// CategoryNode is a catalogue category with its subcategories.
type CategoryNode struct {
	UID      string         `json:"uid"`
	Name     string         `json:"name"`
	Children []CategoryNode `json:"children"`
}

// GetCatalogueCategoryTree returns the whole catalogue category tree.
func (c *Client) GetCatalogueCategoryTree(ctx context.Context, token string) ([]CategoryNode, error) {
	var tree []CategoryNode
	err := c.getJSON(ctx, "/v1/codebook/CATALOGUE_CATEGORY/tree", nil, token, &tree)
	return tree, err
}
