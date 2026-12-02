package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZonesList(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/zones": {200, `{"totalCount": 3, "data": [
			{"uid": "z-1", "name": "L3 laser", "code": "03", "notes": "", "defaultParentSystem": {"uid": "s-3", "name": "03 - L3 laser"}},
			{"uid": "z-2", "name": "L3 compressor", "code": "03.1", "parentZone": {"uid": "z-1", "name": "L3 laser"}},
			{"uid": "z-3", "name": "E1 experiments", "code": "06"}
		]}`},
	}, "")
	l := locations(s)

	_, out, err := l.zones(signedIn(), nil, zonesListInput{Search: "l3"})
	require.NoError(t, err)

	assert.Equal(t, 2, out.Total)
	assert.Equal(t, zone{UID: "z-1", Name: "L3 laser", Code: "03", SystemTree: &ref{UID: "s-3", Name: "03 - L3 laser"}}, out.Zones[0])
	assert.Equal(t, &ref{UID: "z-1", Name: "L3 laser"}, out.Zones[1].ParentZone)

	_, byCode, err := l.zones(signedIn(), nil, zonesListInput{Search: "06"})
	require.NoError(t, err)
	assert.Equal(t, "E1 experiments", byCode.Zones[0].Name, "search matches codes too")
}

func TestRoomCardGet(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/room-card/layout/location/LB.1.40": {200, `{"uid": "rc-1", "name": "Clean room LB.1.40", "status": "OK",
			"statusColor": "#00ff00", "purityClass": "ISO 7",
			"operationalState": {"uid": "os-1", "name": "In operation"},
			"location": {"uid": "l-1", "name": "LB.1.40 - clean room", "code": "LB.1.40"}}`},
	}, "")
	l := locations(s)

	_, out, err := l.roomCard(signedIn(), nil, roomCardInput{LocationCode: " LB.1.40 "})
	require.NoError(t, err)
	assert.Equal(t, roomCardOutput{
		LocationCode: "LB.1.40", LocationName: "LB.1.40 - clean room", Name: "Clean room LB.1.40",
		Status: "OK", OperationalState: "In operation", PurityClass: "ISO 7",
	}, out)

	_, _, err = l.roomCard(signedIn(), nil, roomCardInput{LocationCode: "X.9.99"})
	assert.ErrorContains(t, err, `no room card for location "X.9.99"`)

	_, _, err = l.roomCard(signedIn(), nil, roomCardInput{})
	assert.ErrorContains(t, err, "location_code is required")
}

func TestCodebookValues(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		// A small codebook: the API ignores the search and returns everything.
		"/v1/codebook/SYSTEM_TYPE": {200, `{"metadata": {"code": "SYSTEM_TYPE", "type": "SIMPLE"}, "data": [
			{"uid": "t-1", "name": "Active vacuum devices > Turbomolecular pump"},
			{"uid": "t-2", "name": "Optics > Mirror"},
			{"uid": "t-3", "name": "Active vacuum devices > Pirani vacuum gauge"}
		]}`},
		"/v1/codebook/LOCATION": {200, `{"data": [{"uid": "", "name": "A.00.01 - main entrance hall - Atrium"}]}`},
	}, "")
	s.Codebooks = []string{"LOCATION", "SYSTEM_TYPE"}
	c := codebooks(s)

	_, out, err := c.values(signedIn(), nil, codebookValuesInput{Codebook: "SYSTEM_TYPE", Search: "VACUUM", Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, 2, out.Total, "filtered here because the API ignores search for small codebooks")
	assert.Equal(t, []codebookValue{{UID: "t-1", Name: "Active vacuum devices > Turbomolecular pump"}}, out.Values)
	assert.True(t, out.Truncated)
	assert.Equal(t, "VACUUM", fake.lastQuery().Get("searchText"), "the search still goes to the API for large codebooks")

	_, loc, err := c.values(signedIn(), nil, codebookValuesInput{Codebook: "LOCATION"})
	require.NoError(t, err)
	assert.False(t, loc.Truncated)
	assert.NotContains(t, asJSON(t, loc), `"uid"`, "empty UIDs are left out")
}

func TestCodebookValues_AllowlistInTheHandler(t *testing.T) {
	s, fake, _ := newSystems(t, nil, "")
	s.Codebooks = []string{"SYSTEM_TYPE"}

	_, _, err := codebooks(s).values(signedIn(), nil, codebookValuesInput{Codebook: "EMPLOYEE"})
	assert.ErrorContains(t, err, `codebook "EMPLOYEE" isn't available; use one of SYSTEM_TYPE`)
	assert.Empty(t, fake.requests, "the API is never asked")
}

// TestCodebookValues_SchemaRejectsOtherCodebooks calls the tool through an
// MCP server: the SDK rejects a codebook outside the allowlist before the
// handler runs, because the schema lists the allowed ones.
func TestCodebookValues_SchemaRejectsOtherCodebooks(t *testing.T) {
	tools := codebooksTools(Deps{Codebooks: []string{"SYSTEM_TYPE", "ZONE"}})
	require.Len(t, tools, 1)

	schema, err := json.Marshal(tools[0].Spec.InputSchema)
	require.NoError(t, err)
	assert.Contains(t, string(schema), `"enum":["SYSTEM_TYPE","ZONE"]`)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	tools[0].AddTo(server)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx := context.Background()
	_, err = server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "codebook_values", Arguments: map[string]any{"codebook": "EMPLOYEE"}})
	rejected := err != nil || (result != nil && result.IsError)
	require.True(t, rejected, "EMPLOYEE must be rejected")
	message := fmt.Sprint(err)
	if result != nil && len(result.Content) > 0 {
		message += result.Content[0].(*mcp.TextContent).Text
	}
	assert.NotContains(t, message, "not signed in", "rejected by the schema, before the handler")
}

func TestCodebookValues_NotOfferedWithoutAllowedCodebooks(t *testing.T) {
	assert.Empty(t, codebooksTools(Deps{}))
}

func TestCatalog_AllToolsRegister(t *testing.T) {
	catalog := Catalog(Deps{Codebooks: []string{"SYSTEM_TYPE"}})

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	names := []string{}
	for _, tool := range catalog {
		require.NotPanics(t, func() { tool.AddTo(server) }, tool.Name())
		assert.True(t, strings.HasSuffix(strings.TrimSpace(tool.Spec.Description), "."), "%s: description is a sentence", tool.Name())
		names = append(names, tool.Name())
	}
	assert.ElementsMatch(t, []string{
		"search", "fetch",
		"systems_search", "system_get", "system_children", "system_history", "system_relationships", "system_spare_parts",
		"catalogue_items_search", "catalogue_item_get", "catalogue_item_statistics", "catalogue_categories",
		"zones_list", "room_card_get", "codebook_values",
	}, names)
}
