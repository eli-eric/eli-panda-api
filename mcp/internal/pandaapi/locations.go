package pandaapi

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
)

// Zone is a zone of the facility.
type Zone struct {
	UID                 string `json:"uid"`
	Name                string `json:"name"`
	Code                string `json:"code"`
	Notes               string `json:"notes"`
	ParentZone          *Ref   `json:"parentZone"`
	DefaultParentSystem *Ref   `json:"defaultParentSystem"`
}

// ZonesPage is one page of zones.
type ZonesPage struct {
	Zones      []Zone `json:"data"`
	TotalCount int    `json:"totalCount"`
}

// ListZones returns one page of the zones of the user's facility, ordered by
// code within their parent zone. A non-empty search keeps zones whose name
// or code, or their parent zone's, contains it, ignoring case. Without a
// page size the API answers 50 zones.
func (c *Client) ListZones(ctx context.Context, token, search string, page, pageSize int) (ZonesPage, error) {
	pagination, err := json.Marshal(map[string]int{"page": page, "pageSize": pageSize})
	if err != nil {
		return ZonesPage{}, err
	}
	query := url.Values{"pagination": {string(pagination)}}
	if search != "" {
		query.Set("search", search)
	}
	var zones ZonesPage
	err = c.getJSON(ctx, "/v1/zones", query, token, &zones)
	return zones, err
}

// Place is a codebook value with a code, such as a location.
type Place struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
	Code string `json:"code"`
}

// RoomCard is the state of a room as shown on its room card.
type RoomCard struct {
	Name             string `json:"name"`
	Status           string `json:"status"`
	PurityClass      string `json:"purityClass"`
	OperationalState *Ref   `json:"operationalState"`
	Location         *Place `json:"location"`
}

// GetRoomCard returns the room card of the location with the given code,
// e.g. LB.1.40.
func (c *Client) GetRoomCard(ctx context.Context, token, locationCode string) (RoomCard, error) {
	var card RoomCard
	err := c.getJSON(ctx, "/v1/room-card/layout/location/"+url.PathEscape(locationCode), nil, token, &card)
	return card, err
}

// CodebookValue is one value of a codebook.
type CodebookValue struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
}

// Codebook holds values of a codebook.
type Codebook struct {
	// Searched means the API applied the search itself: it does so for
	// large ("autocomplete") codebooks, some ignoring case, diacritics and
	// punctuation. Other codebooks come whole.
	Searched bool
	Values   []CodebookValue
}

// GetCodebook returns the values of a codebook, at most limit of them for a
// searched codebook.
func (c *Client) GetCodebook(ctx context.Context, token, code, search string, limit int) (Codebook, error) {
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if search != "" {
		query.Set("searchText", search)
	}
	var result struct {
		Metadata struct {
			Type string `json:"type"`
		} `json:"metadata"`
		Data []CodebookValue `json:"data"`
	}
	err := c.getJSON(ctx, "/v1/codebook/"+url.PathEscape(code), query, token, &result)
	return Codebook{Searched: result.Metadata.Type == "AUTOCOMPLETE", Values: result.Data}, err
}
