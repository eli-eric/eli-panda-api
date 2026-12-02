package pandaapi

import (
	"context"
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

// ListZones returns all zones of the user's facility.
func (c *Client) ListZones(ctx context.Context, token string) ([]Zone, error) {
	var page struct {
		Data []Zone `json:"data"`
	}
	err := c.getJSON(ctx, "/v1/zones", nil, token, &page)
	return page.Data, err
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

// GetCodebook returns the values of a codebook. The API uses search and
// limit only for large ("autocomplete") codebooks; small ones come whole.
func (c *Client) GetCodebook(ctx context.Context, token, code, search string, limit int) ([]CodebookValue, error) {
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if search != "" {
		query.Set("searchText", search)
	}
	var result struct {
		Data []CodebookValue `json:"data"`
	}
	err := c.getJSON(ctx, "/v1/codebook/"+url.PathEscape(code), query, token, &result)
	return result.Data, err
}
