package aclmodel

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// DerpMap is the derpMap section: changes to the DERP map headscale builds
// from its configuration. A region mapped to "null" is removed; any other
// region is added (or replaces a configured region with the same ID) and is
// held as the canonical JSON of its object. Headscale checks the content
// (region IDs 900-999, at least one node, matching IDs, no tailscale.com
// hosts); this package only diffs it.
type DerpMap struct {
	OmitDefaultRegions bool
	Regions            map[string]string
}

// DerpMapInput is the derpMap section as the editor submits it. A region
// whose value is null is removed from the DERP map.
type DerpMapInput struct {
	OmitDefaultRegions bool                       `json:"omitDefaultRegions"`
	Regions            map[string]json.RawMessage `json:"regions"`
}

// regionNull is how a removed region is held in DerpMap.Regions.
const regionNull = "null"

var regionIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)

func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// canonical returns the submitted regions in the form DerpMap holds them.
func (in *DerpMapInput) canonical() (map[string]string, error) {
	out := make(map[string]string, len(in.Regions))
	for id, raw := range in.Regions {
		if isNull(raw) {
			out[id] = regionNull
			continue
		}
		c, err := Canonical(raw)
		if err != nil {
			return nil, verr("derpMap.regions."+id, "must be an object, or null to remove the region")
		}
		out[id] = c
	}
	return out, nil
}

func validateDerpMap(in *DerpMapInput) error {
	for _, id := range sortedKeys(in.Regions) {
		if !regionIDPattern.MatchString(id) {
			return verr("derpMap.regions."+id, "a region ID is a number")
		}
	}
	_, err := in.canonical()
	return err
}

func (d *Document) decodeDerpMap(raw json.RawMessage) error {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return &UnsupportedError{Path: "derpMap", Msg: `must be an object with "Regions" and/or "OmitDefaultRegions"`}
	}
	d.Model.DerpMap.Regions = map[string]string{}
	for _, k := range sortedKeys(members) {
		v := members[k]
		switch {
		case isMetadata(k):
		case strings.EqualFold(k, "OmitDefaultRegions"):
			if _, dup := d.dmKeys["omitDefaultRegions"]; dup {
				return &UnsupportedError{Path: "derpMap.OmitDefaultRegions", Msg: "appears twice"}
			}
			d.dmKeys["omitDefaultRegions"] = k
			if !isNull(v) {
				if err := json.Unmarshal(v, &d.Model.DerpMap.OmitDefaultRegions); err != nil {
					return &UnsupportedError{Path: "derpMap.OmitDefaultRegions", Msg: "must be true or false"}
				}
			}
		case strings.EqualFold(k, "Regions"):
			if _, dup := d.dmKeys["regions"]; dup {
				return &UnsupportedError{Path: "derpMap.Regions", Msg: "appears twice"}
			}
			d.dmKeys["regions"] = k
			if isNull(v) {
				d.dmRegionsNull = true
				continue
			}
			var regions map[string]json.RawMessage
			if err := json.Unmarshal(v, &regions); err != nil {
				return &UnsupportedError{Path: "derpMap.Regions", Msg: `must be an object of "region ID": region`}
			}
			for id, region := range regions {
				if !regionIDPattern.MatchString(id) {
					return &UnsupportedError{Path: "derpMap.Regions." + id, Msg: "a region ID is a number"}
				}
				if isNull(region) {
					d.Model.DerpMap.Regions[id] = regionNull
					continue
				}
				c, err := Canonical(region)
				if err != nil {
					return &UnsupportedError{Path: "derpMap.Regions." + id, Msg: "must be an object, or null to remove the region"}
				}
				d.Model.DerpMap.Regions[id] = c
			}
		default:
			// Other members (HomeParams) are kept as they are.
			d.dmOther++
		}
	}
	d.Model.HasDerpMap = true
	return nil
}

// dmKeyName returns the document's spelling of a derpMap member.
func (d *Document) dmKeyName(member, canonical string) string {
	if k, ok := d.dmKeys[member]; ok {
		return k
	}
	return canonical
}

// diffDerpMap patches the derpMap object member by member and region by
// region, so untouched regions keep their comments.
func (d *Document) diffDerpMap(base string, omit bool, regions map[string]string, unit string) []op {
	old := d.Model.DerpMap
	empty := !omit && len(regions) == 0
	if !d.Model.HasDerpMap {
		if empty {
			return nil
		}
		return []op{{Op: "add", Path: base, Value: json.RawMessage(renderDerpMap(omit, regions, unit, unit))}}
	}
	if empty && d.dmOther == 0 {
		if !old.OmitDefaultRegions && len(old.Regions) == 0 {
			return nil // it changed nothing before either: leave it as written
		}
		return []op{{Op: "remove", Path: base}}
	}

	ind := unit + unit // members of a top-level object
	var ops []op
	omitPtr := base + "/" + escapePointer(d.dmKeyName("omitDefaultRegions", "OmitDefaultRegions"))
	_, omitPresent := d.dmKeys["omitDefaultRegions"]
	switch {
	case omit && !omitPresent:
		ops = append(ops, op{Op: "add", Path: omitPtr, Value: json.RawMessage("true")})
	case omit && !old.OmitDefaultRegions:
		ops = append(ops, op{Op: "replace", Path: omitPtr, Value: json.RawMessage("true")})
	case !omit && old.OmitDefaultRegions:
		// false is the default: drop the key instead of writing it.
		ops = append(ops, op{Op: "remove", Path: omitPtr})
	}

	regionsPtr := base + "/" + escapePointer(d.dmKeyName("regions", "Regions"))
	_, regionsPresent := d.dmKeys["regions"]
	switch {
	case regionsPresent && d.dmRegionsNull:
		if len(regions) > 0 {
			ops = append(ops, op{Op: "replace", Path: regionsPtr, Value: json.RawMessage(renderRegionsBlock(regions, ind, unit))})
		}
	case regionsPresent:
		for _, id := range sortedRegionIDs(old.Regions) {
			if _, ok := regions[id]; !ok {
				ops = append(ops, op{Op: "remove", Path: regionsPtr + "/" + escapePointer(id)})
			}
		}
		for _, id := range sortedRegionIDs(regions) {
			ov, ok := old.Regions[id]
			switch {
			case !ok:
				ops = append(ops, op{Op: "add", Path: regionsPtr + "/" + escapePointer(id), Value: json.RawMessage(renderRegion(regions[id]))})
			case ov != regions[id]:
				ops = append(ops, op{Op: "replace", Path: regionsPtr + "/" + escapePointer(id), Value: json.RawMessage(renderRegion(regions[id]))})
			}
		}
	case len(regions) > 0:
		ops = append(ops, op{Op: "add", Path: regionsPtr, Value: json.RawMessage(renderRegionsBlock(regions, ind, unit))})
	}
	return ops
}

// sortedRegionIDs sorts region IDs as numbers: 1, 2, 10, 900.
func sortedRegionIDs(m map[string]string) []string {
	ids := sortedKeys(m)
	sort.SliceStable(ids, func(i, j int) bool {
		if len(ids[i]) != len(ids[j]) {
			return len(ids[i]) < len(ids[j])
		}
		return ids[i] < ids[j]
	})
	return ids
}

// The order in which the members of a region and of its nodes are written,
// as in tailcfg.DERPRegion and tailcfg.DERPNode; others follow sorted.
var (
	regionKeyOrder   = []string{"RegionID", "RegionCode", "RegionName", "Latitude", "Longitude", "Avoid", "NoMeasureNoHome", "Nodes"}
	derpNodeKeyOrder = []string{"Name", "RegionID", "HostName", "CertName", "IPv4", "IPv6", "STUNPort", "STUNOnly", "DERPPort", "InsecureForTests", "STUNTestIP", "CanPort80"}
)

// renderRegion renders a region (canonical JSON, or "null") on one line.
func renderRegion(c string) string {
	if c == regionNull {
		return regionNull
	}
	dec := json.NewDecoder(strings.NewReader(c))
	dec.UseNumber()
	var region map[string]any
	_ = dec.Decode(&region) // c is canonical JSON of an object
	return renderOrdered(region, regionKeyOrder, func(key string, v any) string {
		nodes, ok := v.([]any)
		if !ok || !strings.EqualFold(key, "Nodes") {
			return renderValue(v, false)
		}
		parts := make([]string, len(nodes))
		for i, n := range nodes {
			if node, ok := n.(map[string]any); ok {
				parts[i] = renderOrdered(node, derpNodeKeyOrder, func(_ string, v any) string { return renderValue(v, false) })
			} else {
				parts[i] = renderValue(n, false)
			}
		}
		return "[" + strings.Join(parts, ", ") + "]"
	})
}

// renderOrdered renders an object on one line, the members named in order
// first (matched without regard to case), the others sorted after them.
func renderOrdered(m map[string]any, order []string, value func(key string, v any) string) string {
	keys := make([]string, 0, len(m))
	for _, k := range order {
		for name := range m {
			if strings.EqualFold(name, k) && !containsString(keys, name) {
				keys = append(keys, name)
			}
		}
	}
	rest := make([]string, 0, len(m))
	for name := range m {
		if !containsString(keys, name) {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = quoteRaw(k) + ": " + value(k, m[k])
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// renderRegionsBlock renders {"900": {...}, "1": null} with one region per
// line; ind is the indentation of the object's own key.
func renderRegionsBlock(regions map[string]string, ind, unit string) string {
	var sb strings.Builder
	sb.WriteString("{")
	for i, id := range sortedRegionIDs(regions) {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString("\n" + ind + unit + quote(id) + ": " + renderRegion(regions[id]))
	}
	sb.WriteString("\n" + ind + "}")
	return sb.String()
}

func renderDerpMap(omit bool, regions map[string]string, ind, unit string) string {
	var parts []string
	if omit {
		parts = append(parts, "\n"+ind+unit+`"OmitDefaultRegions": true`)
	}
	if len(regions) > 0 {
		parts = append(parts, "\n"+ind+unit+`"Regions": `+renderRegionsBlock(regions, ind+unit, unit))
	}
	return "{" + strings.Join(parts, ",") + "\n" + ind + "}"
}

func equalDerpMaps(a, b DerpMap) bool {
	if a.OmitDefaultRegions != b.OmitDefaultRegions || len(a.Regions) != len(b.Regions) {
		return false
	}
	for id, v := range a.Regions {
		if w, ok := b.Regions[id]; !ok || v != w {
			return false
		}
	}
	return true
}
