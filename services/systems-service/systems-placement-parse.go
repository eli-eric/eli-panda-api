package systemsService

import (
	"encoding/json"
	"fmt"

	"panda/apigateway/services/systems-service/models"
)

var (
	placementAllowedKeys   = map[string]struct{}{"source": {}, "destination": {}, "item": {}, "displaced": {}}
	sourceAllowedKeys      = map[string]struct{}{"systemUid": {}, "lastUpdateTime": {}, "afterMove": {}}
	destinationAllowedKeys = map[string]struct{}{"systemUid": {}, "lastUpdateTime": {}, "newSystem": {}, "container": {}}
	newSystemAllowedKeys   = map[string]struct{}{"parentUid": {}, "name": {}, "systemLevel": {}, "location": {}}
	itemFieldsAllowedKeys  = map[string]struct{}{"itemUsage": {}, "conditionStatus": {}}
	displacedAllowedKeys   = map[string]struct{}{"expectedItemUid": {}, "to": {}, "systemUid": {}, "lastUpdateTime": {}, "item": {}}
)

// parseObject decodes key as a JSON object with the allowed keys (nil when absent or null).
func parseObject(raw map[string]json.RawMessage, key string, allowed map[string]struct{}) (map[string]json.RawMessage, error) {
	r, ok := raw[key]
	if !ok || rawIsNull(r) {
		return nil, nil
	}
	obj := map[string]json.RawMessage{}
	if err := json.Unmarshal(r, &obj); err != nil {
		return nil, fmt.Errorf("invalid %s", key)
	}
	if err := rejectUnknownKeys(obj, allowed); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return obj, nil
}

// parseString decodes an optional non-null string key (nil when absent or null).
func parseString(raw map[string]json.RawMessage, key string) (*string, error) {
	r, ok := raw[key]
	if !ok || rawIsNull(r) {
		return nil, nil
	}
	var v string
	if err := json.Unmarshal(r, &v); err != nil {
		return nil, fmt.Errorf("invalid %s", key)
	}
	return &v, nil
}

func parsePlacementItemFields(raw map[string]json.RawMessage, key string) (*models.PlacementItemFields, error) {
	obj, err := parseObject(raw, key, itemFieldsAllowedKeys)
	if err != nil || obj == nil {
		return nil, err
	}
	f := &models.PlacementItemFields{}
	if f.ItemUsage, err = parseOptionalRef(obj, "itemUsage"); err != nil {
		return nil, err
	}
	if f.ConditionStatus, err = parseOptionalRef(obj, "conditionStatus"); err != nil {
		return nil, err
	}
	return f, nil
}

func parsePlacementSource(raw map[string]json.RawMessage) (*models.PlacementSource, error) {
	obj, err := parseObject(raw, "source", sourceAllowedKeys)
	if err != nil || obj == nil {
		return nil, err
	}
	src := &models.PlacementSource{AfterMove: models.AfterMoveKeep}
	uid, err := parseString(obj, "systemUid")
	if err != nil {
		return nil, err
	}
	if uid != nil {
		src.SystemUID = *uid
	}
	if src.Token, err = parsePatchToken(obj); err != nil {
		return nil, err
	}
	if after, err := parseString(obj, "afterMove"); err != nil {
		return nil, err
	} else if after != nil {
		src.AfterMove = *after
	}
	return src, nil
}

func parsePlacementNewSystem(obj map[string]json.RawMessage) (*models.PlacementNewSystem, error) {
	ns, err := parseObject(obj, "newSystem", newSystemAllowedKeys)
	if err != nil || ns == nil {
		return nil, err
	}
	out := &models.PlacementNewSystem{}
	parent, err := parseString(ns, "parentUid")
	if err != nil {
		return nil, err
	}
	if parent != nil {
		out.ParentUID = *parent
	}
	if out.Name, err = parseString(ns, "name"); err != nil {
		return nil, err
	}
	if out.SystemLevel, err = parseString(ns, "systemLevel"); err != nil {
		return nil, err
	}
	if out.Location, err = parseOptionalRef(ns, "location"); err != nil {
		return nil, err
	}
	return out, nil
}

func parsePlacementDestination(raw map[string]json.RawMessage) (models.PlacementDestination, error) {
	dest := models.PlacementDestination{}
	obj, err := parseObject(raw, "destination", destinationAllowedKeys)
	if err != nil {
		return dest, err
	}
	if obj == nil {
		return dest, fmt.Errorf("destination is required")
	}
	if dest.SystemUID, err = parseString(obj, "systemUid"); err != nil {
		return dest, err
	}
	if dest.Token, err = parsePatchToken(obj); err != nil {
		return dest, err
	}
	if dest.Token.Present && dest.SystemUID == nil {
		return dest, fmt.Errorf("destination.lastUpdateTime only applies to systemUid")
	}
	if dest.NewSystem, err = parsePlacementNewSystem(obj); err != nil {
		return dest, err
	}
	dest.Container, err = parseString(obj, "container")
	return dest, err
}

func parsePlacementDisplaced(raw map[string]json.RawMessage) (*models.PlacementDisplaced, error) {
	obj, err := parseObject(raw, "displaced", displacedAllowedKeys)
	if err != nil || obj == nil {
		return nil, err
	}
	d := &models.PlacementDisplaced{}
	for key, dst := range map[string]*string{"expectedItemUid": &d.ExpectedItemUID, "to": &d.To} {
		v, err := parseString(obj, key)
		if err != nil {
			return nil, err
		}
		if v != nil {
			*dst = *v
		}
	}
	if d.SystemUID, err = parseString(obj, "systemUid"); err != nil {
		return nil, err
	}
	if d.Token, err = parsePatchToken(obj); err != nil {
		return nil, err
	}
	if d.Item, err = parsePlacementItemFields(obj, "item"); err != nil {
		return nil, err
	}
	return d, nil
}

// parsePlacementPayload decodes POST /v1/physical-item/{uid}/placement (unknown keys rejected).
func parsePlacementPayload(raw map[string]json.RawMessage) (*models.PlacementRequest, error) {
	if err := rejectUnknownKeys(raw, placementAllowedKeys); err != nil {
		return nil, err
	}
	req := &models.PlacementRequest{}
	var err error
	if req.Source, err = parsePlacementSource(raw); err != nil {
		return nil, err
	}
	if req.Destination, err = parsePlacementDestination(raw); err != nil {
		return nil, err
	}
	if req.Item, err = parsePlacementItemFields(raw, "item"); err != nil {
		return nil, err
	}
	if req.Displaced, err = parsePlacementDisplaced(raw); err != nil {
		return nil, err
	}
	return req, nil
}
