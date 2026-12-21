package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/toolset"
)

// Toolset "catalogue" (Jira BSD-28): the equipment catalogue. Images, who
// last changed an item, and the catalogue-number uniqueness check aren't
// exposed; service types need another role and come later.

// catalogueRoles mirror the roles the API accepts for reading the catalogue.
var catalogueRoles = []string{"catalogue-view", "catalogue-edit", "catalogue-category-edit"}

const (
	defaultCategoryLimit = 100
	maxCategoryLimit     = 500
)

func catalogueTools(d Deps) []toolset.Tool {
	c := catalogue{d}
	tool := func(name, title, description string) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: description, Annotations: toolset.ReadOnlyAnnotations(title)}
	}

	return []toolset.Tool{
		toolset.New(toolset.Catalogue, catalogueRoles, tool("catalogue_items_search", "Search catalogue",
			"Find items in the equipment catalogue (the types of equipment PANDA knows, not individual pieces). "+
				"query matches name, description, catalogue number and supplier. "+
				"Paged: ask for next_page while it is set."),
			c.search),
		toolset.New(toolset.Catalogue, catalogueRoles, tool("catalogue_item_get", "Get catalogue item",
			"One catalogue item with its category, supplier, manufacturer link and all technical properties."),
			c.get),
		toolset.New(toolset.Catalogue, []string{"catalogue-view"}, tool("catalogue_item_statistics", "Catalogue item usage",
			"How many pieces of a catalogue item exist, per facility: installed in systems, kept as spare parts, "+
				"in stock, in test and measurement, in the experimental loan pool, and other."),
			c.statistics),
		toolset.New(toolset.Catalogue, catalogueRoles, tool("catalogue_categories", "Catalogue categories",
			"Catalogue categories with their full path (e.g. Vacuum > Vacuum gauges) and the UID to use as "+
				"category_uid in catalogue_items_search; a category includes its subcategories."),
			c.categories),
	}
}

type catalogue struct{ Deps }

// ---- catalogue_items_search ---------------------------------------------------------

type catalogueSearchInput struct {
	Query       string `json:"query,omitempty" jsonschema:"Text to look for in name, description, catalogue number and supplier."`
	CategoryUID string `json:"category_uid,omitempty" jsonschema:"Only items of this category or its subcategories (UID from catalogue_categories)."`
	Supplier    string `json:"supplier,omitempty" jsonschema:"Only items whose supplier name contains this text."`
	Page        int    `json:"page,omitempty" jsonschema:"Page number, starting at 1."`
	PageSize    int    `json:"page_size,omitempty" jsonschema:"Results per page, 1 to 100. Default 20."`
}

type property struct {
	Group string `json:"group,omitempty"`
	Name  string `json:"name"`
	Value any    `json:"value"`
	Unit  string `json:"unit,omitempty"`
}

type catalogueItemSummary struct {
	UID             string     `json:"uid"`
	Name            string     `json:"name"`
	CatalogueNumber string     `json:"catalogue_number,omitempty"`
	Description     string     `json:"description,omitempty"`
	Category        string     `json:"category,omitempty"`
	Supplier        string     `json:"supplier,omitempty"`
	Properties      []property `json:"properties,omitempty"`
	URL             string     `json:"url,omitempty"`
}

type catalogueSearchOutput struct {
	Items    []catalogueItemSummary `json:"items"`
	Total    int                    `json:"total"`
	Page     int                    `json:"page"`
	PageSize int                    `json:"page_size"`
	NextPage int                    `json:"next_page,omitempty"`
}

func (c catalogue) search(ctx context.Context, _ *mcp.CallToolRequest, in catalogueSearchInput) (*mcp.CallToolResult, catalogueSearchOutput, error) {
	var out catalogueSearchOutput
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	page := max(in.Page, 1)
	pageSize := in.PageSize
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	pageSize = min(pageSize, maxPageSize)

	found, err := c.API.SearchCatalogueItems(ctx, token, pandaapi.CatalogueQuery{
		Text:        strings.TrimSpace(in.Query),
		CategoryUID: in.CategoryUID,
		Supplier:    strings.TrimSpace(in.Supplier),
		Page:        page,
		PageSize:    pageSize,
	})
	if err != nil {
		return nil, out, c.apiError(err, "catalogue_items_search", "no catalogue items found")
	}

	out = catalogueSearchOutput{Items: []catalogueItemSummary{}, Total: found.TotalCount, Page: page, PageSize: pageSize}
	for _, item := range found.Items {
		out.Items = append(out.Items, catalogueItemSummary{
			UID:             item.UID,
			Name:            item.Name,
			CatalogueNumber: item.CatalogueNumber,
			Description:     item.Description,
			Category:        refName(item.Category),
			Supplier:        refName(item.Supplier),
			Properties:      properties(item.Properties),
			URL:             c.link("catalogue/item/" + item.UID),
		})
	}
	if page*pageSize < found.TotalCount {
		out.NextPage = page + 1
	}

	summary := "No catalogue items found."
	if out.Total > 0 {
		summary = "Found " + plural(out.Total, "catalogue item", "catalogue items") + "." +
			pageNote(len(out.Items), out.Total, page, pageSize, out.NextPage)
	}
	return result(summary, out), out, nil
}

// ---- catalogue_item_get ---------------------------------------------------------------

type catalogueItemInput struct {
	UID string `json:"uid" jsonschema:"Catalogue item UID."`
}

type catalogueItemOutput struct {
	UID                string     `json:"uid"`
	Name               string     `json:"name"`
	CatalogueNumber    string     `json:"catalogue_number,omitempty"`
	Description        string     `json:"description,omitempty"`
	Category           *ref       `json:"category,omitempty"`
	Supplier           *ref       `json:"supplier,omitempty"`
	ManufacturerNumber string     `json:"manufacturer_number,omitempty"`
	ManufacturerURL    string     `json:"manufacturer_url,omitempty"`
	Properties         []property `json:"properties"`
	LastUpdated        string     `json:"last_updated,omitempty"`
	URL                string     `json:"url,omitempty"`
}

func (c catalogue) get(ctx context.Context, _ *mcp.CallToolRequest, in catalogueItemInput) (*mcp.CallToolResult, catalogueItemOutput, error) {
	var out catalogueItemOutput
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	item, err := c.item(ctx, token, in.UID, "catalogue_item_get")
	if err != nil {
		return nil, out, err
	}

	out = catalogueItemOutput{
		UID:                item.UID,
		Name:               item.Name,
		CatalogueNumber:    item.CatalogueNumber,
		Description:        item.Description,
		Category:           toRef(item.Category),
		Supplier:           toRef(item.Supplier),
		ManufacturerNumber: item.ManufacturerNumber,
		ManufacturerURL:    item.ManufacturerURL,
		Properties:         properties(item.Properties),
		LastUpdated:        updateTime(item.LastUpdateTime),
		URL:                c.link("catalogue/item/" + item.UID),
	}
	if out.Properties == nil {
		out.Properties = []property{}
	}

	summary := item.Name
	if out.CatalogueNumber != "" {
		summary += " (" + out.CatalogueNumber + ")"
	}
	if out.Category != nil {
		summary += ", category " + out.Category.Name
	}
	if out.Supplier != nil {
		summary += ", supplier " + out.Supplier.Name
	}
	summary += ", " + plural(len(out.Properties), "property", "properties") + "."
	return result(oneLine(summary), out), out, nil
}

// item returns a catalogue item. The API answers an unknown UID with a
// server error, as it does when it fails, so after a server error a list
// request tells the two apart: if the API can list items, the item doesn't
// exist.
func (c catalogue) item(ctx context.Context, token, uid, tool string) (pandaapi.CatalogueItem, error) {
	notFound := fmt.Sprintf("no catalogue item with UID %q", uid)
	if strings.TrimSpace(uid) == "" {
		return pandaapi.CatalogueItem{}, errors.New("uid is required")
	}
	item, err := c.API.GetCatalogueItem(ctx, token, uid)
	if errors.Is(err, pandaapi.ErrServerError) {
		if _, listErr := c.API.SearchCatalogueItems(ctx, token, pandaapi.CatalogueQuery{Page: 1, PageSize: 1}); listErr == nil {
			return item, errors.New(notFound)
		}
	}
	if err != nil {
		return item, c.apiError(err, tool, notFound)
	}
	return item, nil
}

// updateTime passes on an update time, or "" for the zero time the API
// gives an item never changed.
func updateTime(raw string) string {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil && t.Year() <= 1 {
		return ""
	}
	return raw
}

func properties(list []pandaapi.CatalogueProperty) []property {
	if len(list) == 0 {
		return nil
	}
	result := make([]property, 0, len(list))
	for _, p := range list {
		result = append(result, property{Group: p.Group, Name: p.Property.Name, Value: p.Value, Unit: refName(p.Property.Unit)})
	}
	return result
}

// ---- catalogue_item_statistics ----------------------------------------------------------

type facilityCounts struct {
	Facility             string `json:"facility"`
	Total                int    `json:"total"`
	InSystems            int    `json:"in_systems"`
	SpareParts           int    `json:"spare_parts"`
	InStock              int    `json:"in_stock"`
	TestAndMeasurement   int    `json:"test_and_measurement"`
	ExperimentalLoanPool int    `json:"experimental_loan_pool"`
	Other                int    `json:"other"`
}

type catalogueStatisticsOutput struct {
	UID         string           `json:"uid"`
	ByFacility  []facilityCounts `json:"by_facility"`
	TotalPieces int              `json:"total_pieces"`
}

func (c catalogue) statistics(ctx context.Context, _ *mcp.CallToolRequest, in catalogueItemInput) (*mcp.CallToolResult, catalogueStatisticsOutput, error) {
	out := catalogueStatisticsOutput{UID: in.UID, ByFacility: []facilityCounts{}}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	// The statistics of an unknown item are an empty list, so check that
	// the item exists first.
	item, err := c.item(ctx, token, in.UID, "catalogue_item_statistics")
	if err != nil {
		return nil, out, err
	}
	stats, err := c.API.GetCatalogueItemStatistics(ctx, token, in.UID)
	if err != nil {
		return nil, out, c.apiError(err, "catalogue_item_statistics", fmt.Sprintf("no catalogue item with UID %q", in.UID))
	}
	for _, s := range stats {
		out.ByFacility = append(out.ByFacility, facilityCounts{
			Facility:             s.Facility,
			Total:                s.Total,
			InSystems:            s.InSystems,
			SpareParts:           s.SpareParts,
			InStock:              s.InStock,
			TestAndMeasurement:   s.TestAndMeasurement,
			ExperimentalLoanPool: s.ExperimentalLoanPool,
			Other:                s.Others,
		})
		out.TotalPieces += s.Total
	}

	summary := fmt.Sprintf("%s: %s", item.Name, plural(out.TotalPieces, "piece", "pieces"))
	if len(out.ByFacility) > 0 {
		perFacility := make([]string, 0, len(out.ByFacility))
		for _, f := range out.ByFacility {
			perFacility = append(perFacility, fmt.Sprintf("%d at %s (%d in systems, %d spare, %d in stock)",
				f.Total, f.Facility, f.InSystems, f.SpareParts, f.InStock))
		}
		summary += ", " + strings.Join(perFacility, "; ")
	}
	return result(oneLine(summary+"."), out), out, nil
}

// ---- catalogue_categories -------------------------------------------------------------

type catalogueCategoriesInput struct {
	Search string `json:"search,omitempty" jsonschema:"Only categories whose path contains this text."`
	Limit  int    `json:"limit,omitempty" jsonschema:"Most categories to return, 1 to 500. Default 100."`
}

type category struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
	Path string `json:"path"`
}

type catalogueCategoriesOutput struct {
	Categories []category `json:"categories"`
	// Total counts matching categories before the limit.
	Total     int  `json:"total"`
	Truncated bool `json:"truncated,omitempty"`
}

func (c catalogue) categories(ctx context.Context, _ *mcp.CallToolRequest, in catalogueCategoriesInput) (*mcp.CallToolResult, catalogueCategoriesOutput, error) {
	out := catalogueCategoriesOutput{Categories: []category{}}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	limit := in.Limit
	if limit <= 0 {
		limit = defaultCategoryLimit
	}
	limit = min(limit, maxCategoryLimit)

	tree, err := c.API.GetCatalogueCategoryTree(ctx, token)
	if err != nil {
		return nil, out, c.apiError(err, "catalogue_categories", "no catalogue categories found")
	}

	needle := strings.ToLower(strings.TrimSpace(in.Search))
	var walk func(nodes []pandaapi.CategoryNode, parent string)
	walk = func(nodes []pandaapi.CategoryNode, parent string) {
		for _, n := range nodes {
			path := n.Name
			if parent != "" {
				path = parent + " > " + n.Name
			}
			if needle == "" || strings.Contains(strings.ToLower(path), needle) {
				out.Total++
				if len(out.Categories) < limit {
					out.Categories = append(out.Categories, category{UID: n.UID, Name: n.Name, Path: path})
				}
			}
			walk(n.Children, path)
		}
	}
	walk(tree, "")
	out.Truncated = out.Total > limit

	summary := "Found " + plural(out.Total, "catalogue category", "catalogue categories")
	if needle != "" {
		summary += fmt.Sprintf(" matching %q", oneLine(in.Search))
	}
	summary += "." + cappedNote(len(out.Categories), out.Total, "Narrow the search or raise the limit (up to 500).")
	return result(summary, out), out, nil
}
