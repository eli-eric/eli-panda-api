package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"panda/mcp/internal/toolset"
)

// Toolset "locations" (Jira BSD-29): zones and room cards. Lists of
// locations come from codebook_values with the LOCATION codebook, which
// includes building and floor.

func locationsTools(d Deps) []toolset.Tool {
	l := locations{d}
	return []toolset.Tool{
		toolset.New(toolset.Locations, []string{"zones-view"}, &mcp.Tool{
			Name: "zones_list",
			Description: "Zones of the user's facility with their code, parent zone and the system tree the zone's systems " +
				"belong to (system_tree). Paged: ask for next_page while it is set. " +
				"To list a zone's systems, use systems_search with zone_uid. " +
				"Zones are not linked to rooms; systems carry both a zone and a location.",
			Annotations: toolset.ReadOnlyAnnotations("List zones"),
		}, l.zones),
		toolset.New(toolset.Locations, []string{"room-cards-view"}, &mcp.Tool{
			Name: "room_card_get",
			Description: "The room card of a room by its location code (e.g. LB.1.40): status, operational state and " +
				"cleanroom purity class. Location codes come from codebook_values with the LOCATION codebook.",
			Annotations: toolset.ReadOnlyAnnotations("Get room card"),
		}, l.roomCard),
	}
}

type locations struct{ Deps }

// ---- zones_list ---------------------------------------------------------------

type zonesListInput struct {
	Search   string `json:"search,omitempty" jsonschema:"Only zones whose name or code, or their parent zone's, contains this text."`
	Page     int    `json:"page,omitempty" jsonschema:"Page number, starting at 1."`
	PageSize int    `json:"page_size,omitempty" jsonschema:"Zones per page, 1 to 100. Default 50."`
}

type zone struct {
	UID        string `json:"uid"`
	Name       string `json:"name"`
	Code       string `json:"code,omitempty"`
	Notes      string `json:"notes,omitempty"`
	ParentZone *ref   `json:"parent_zone,omitempty"`
	SystemTree *ref   `json:"system_tree,omitempty"`
}

type zonesListOutput struct {
	Zones    []zone `json:"zones"`
	Total    int    `json:"total"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
	// NextPage is set when more zones exist.
	NextPage int `json:"next_page,omitempty"`
}

const defaultZonesPageSize = 50

func (l locations) zones(ctx context.Context, _ *mcp.CallToolRequest, in zonesListInput) (*mcp.CallToolResult, zonesListOutput, error) {
	out := zonesListOutput{Zones: []zone{}}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	out.Page = max(in.Page, 1)
	out.PageSize = in.PageSize
	if out.PageSize <= 0 {
		out.PageSize = defaultZonesPageSize
	}
	out.PageSize = min(out.PageSize, maxPageSize)

	found, err := l.API.ListZones(ctx, token, strings.TrimSpace(in.Search), out.Page, out.PageSize)
	if err != nil {
		return nil, out, l.apiError(err, "zones_list", "no zones found")
	}

	for _, z := range found.Zones {
		out.Zones = append(out.Zones, zone{
			UID:        z.UID,
			Name:       z.Name,
			Code:       z.Code,
			Notes:      z.Notes,
			ParentZone: toRef(z.ParentZone),
			SystemTree: toRef(z.DefaultParentSystem),
		})
	}
	out.Total = found.TotalCount
	if out.Page*out.PageSize < out.Total {
		out.NextPage = out.Page + 1
	}

	summary := "No zones found."
	if out.Total > 0 {
		summary = "Found " + plural(out.Total, "zone", "zones") + "." +
			pageNote(len(out.Zones), out.Total, out.Page, out.PageSize, out.NextPage)
	}
	return result(summary, out), out, nil
}

// ---- room_card_get --------------------------------------------------------------

type roomCardInput struct {
	LocationCode string `json:"location_code" jsonschema:"Location code of the room, e.g. LB.1.40."`
}

type roomCardOutput struct {
	LocationCode     string `json:"location_code"`
	LocationName     string `json:"location_name,omitempty"`
	Name             string `json:"name,omitempty"`
	Status           string `json:"status,omitempty"`
	OperationalState string `json:"operational_state,omitempty"`
	PurityClass      string `json:"purity_class,omitempty"`
}

func (l locations) roomCard(ctx context.Context, _ *mcp.CallToolRequest, in roomCardInput) (*mcp.CallToolResult, roomCardOutput, error) {
	code := strings.TrimSpace(in.LocationCode)
	out := roomCardOutput{LocationCode: code}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}
	if code == "" {
		return nil, out, fmt.Errorf("location_code is required, e.g. LB.1.40")
	}

	card, err := l.API.GetRoomCard(ctx, token, code)
	if err != nil {
		return nil, out, l.apiError(err, "room_card_get", fmt.Sprintf("no room card for location %q", code))
	}

	out.Name = card.Name
	out.Status = card.Status
	out.PurityClass = card.PurityClass
	out.OperationalState = refName(card.OperationalState)
	if card.Location != nil {
		out.LocationName = card.Location.Name
	}
	return result(roomCardSentence(out), out), out, nil
}

// roomCardSentence summarizes a room card in one sentence.
func roomCardSentence(card roomCardOutput) string {
	parts := []string{}
	for _, p := range [][2]string{
		{"status", card.Status}, {"operational state", card.OperationalState}, {"purity class", card.PurityClass},
	} {
		if p[1] != "" {
			parts = append(parts, p[0]+" "+p[1])
		}
	}
	summary := "Room card of " + card.LocationCode
	if card.Name != "" {
		summary += " (" + card.Name + ")"
	}
	if len(parts) == 0 {
		return oneLine(summary + ".")
	}
	return oneLine(summary + ": " + strings.Join(parts, ", ") + ".")
}
