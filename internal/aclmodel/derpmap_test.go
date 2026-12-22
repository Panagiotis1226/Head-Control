package aclmodel

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const derpFixture = `{
  "acls": [
    // everyone to everything
    {"action": "accept", "src": ["*"], "dst": ["*:*"]},
  ],
  // our own relays
  "derpMap": {
    "Regions": {
      // New York is far away
      "1": null,
      // the rack in Frankfurt
      "900": {"RegionID": 900, "RegionCode": "fra", "RegionName": "Frankfurt", "Nodes": [{"Name": "900a", "RegionID": 900, "HostName": "derp-fra.example.com"}]},
    },
  },
}
`

func region(t *testing.T, id int, code, host string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"RegionID": id, "RegionCode": code, "RegionName": strings.ToUpper(code),
		"Nodes": []map[string]any{{"Name": code + "a", "RegionID": id, "HostName": host}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// derpInput returns an input that touches only derpMap, starting from what
// the document holds.
func derpInput(m Model) *Input {
	in := &Input{DerpMap: &DerpMapInput{OmitDefaultRegions: m.DerpMap.OmitDefaultRegions, Regions: map[string]json.RawMessage{}}}
	for id, r := range m.DerpMap.Regions {
		in.DerpMap.Regions[id] = json.RawMessage(r)
	}
	return in
}

func TestDerpMapParse(t *testing.T) {
	d := mustParse(t, derpFixture)
	m := d.Model
	if !m.HasDerpMap || m.DerpMap.OmitDefaultRegions || len(m.DerpMap.Regions) != 2 {
		t.Fatalf("derpMap: %+v", m.DerpMap)
	}
	if m.DerpMap.Regions["1"] != "null" {
		t.Errorf(`region 1: got %q, want "null"`, m.DerpMap.Regions["1"])
	}
	if !strings.Contains(m.DerpMap.Regions["900"], `"HostName":"derp-fra.example.com"`) {
		t.Errorf("region 900: %s", m.DerpMap.Regions["900"])
	}
	// derpMap is a section of this editor now, not one it leaves alone.
	for _, o := range d.Other {
		if strings.EqualFold(o, "derpMap") {
			t.Errorf("derpMap listed among the sections this editor does not manage")
		}
	}
	// A policy without derpMap has an empty one.
	if m2 := mustParse(t, fixture).Model; m2.HasDerpMap || len(m2.DerpMap.Regions) != 0 {
		t.Errorf("no derpMap: %+v", m2.DerpMap)
	}
}

func TestDerpMapNoOp(t *testing.T) {
	d := mustParse(t, derpFixture)
	patch, err := d.Plan(derpInput(d.Model))
	if err != nil {
		t.Fatal(err)
	}
	if patch.Ops != 0 {
		t.Fatalf("unchanged derpMap planned %d operations: %s", patch.Ops, patch.bytes)
	}
}

func TestDerpMapEditKeepsComments(t *testing.T) {
	d := mustParse(t, derpFixture)
	in := derpInput(d.Model)
	in.DerpMap.Regions["901"] = region(t, 901, "ams", "derp-ams.example.com")
	in.DerpMap.Regions["2"] = json.RawMessage("null")
	out, nd := roundTrip(t, derpFixture, in)

	for _, kept := range []string{
		"// everyone to everything", "// our own relays", "// New York is far away", "// the rack in Frankfurt",
		`"900": {"RegionID": 900, "RegionCode": "fra", "RegionName": "Frankfurt", "Nodes": [{"Name": "900a", "RegionID": 900, "HostName": "derp-fra.example.com"}]},`,
	} {
		if !strings.Contains(out, kept) {
			t.Errorf("lost %q:\n%s", kept, out)
		}
	}
	// New regions are written one per line, members in tailcfg's order.
	for _, want := range []string{
		`      "2": null,`,
		`      "901": {"RegionID": 901, "RegionCode": "ams", "RegionName": "AMS", "Nodes": [{"Name": "amsa", "RegionID": 901, "HostName": "derp-ams.example.com"}]},`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing line %q:\n%s", want, out)
		}
	}
	if len(nd.Model.DerpMap.Regions) != 4 {
		t.Fatalf("regions after the edit: %+v", nd.Model.DerpMap.Regions)
	}

	// Changing one region replaces only that region.
	in2 := derpInput(nd.Model)
	in2.DerpMap.Regions["900"] = region(t, 900, "fra", "derp2-fra.example.com")
	out2, _ := roundTrip(t, out, in2)
	if !strings.Contains(out2, "derp2-fra.example.com") || strings.Contains(out2, `"derp-fra.example.com"`) ||
		!strings.Contains(out2, "// New York is far away") || !strings.Contains(out2, "derp-ams.example.com") {
		t.Errorf("after replacing region 900:\n%s", out2)
	}

	// Removing a region removes its line; the others stay.
	in3 := derpInput(nd.Model)
	delete(in3.DerpMap.Regions, "1")
	out3, nd3 := roundTrip(t, out, in3)
	if strings.Contains(out3, `"1": null`) || !strings.Contains(out3, "// the rack in Frankfurt") || len(nd3.Model.DerpMap.Regions) != 3 {
		t.Errorf("after dropping region 1:\n%s", out3)
	}
}

func TestDerpMapFromScratch(t *testing.T) {
	raw := `{
  "acls": [],
}
`
	d := mustParse(t, raw)
	in := derpInput(d.Model)
	in.DerpMap.OmitDefaultRegions = true
	in.DerpMap.Regions["900"] = region(t, 900, "fra", "derp-fra.example.com")
	in.DerpMap.Regions["10"] = json.RawMessage("null")
	in.DerpMap.Regions["9"] = json.RawMessage("null")
	out, nd := roundTrip(t, raw, in)
	want := `  "derpMap": {
    "OmitDefaultRegions": true,
    "Regions": {
      "9": null,
      "10": null,
      "900": {"RegionID": 900, "RegionCode": "fra", "RegionName": "FRA", "Nodes": [{"Name": "fraa", "RegionID": 900, "HostName": "derp-fra.example.com"}]}
    }
  }`
	if !strings.Contains(out, want) || !nd.Model.DerpMap.OmitDefaultRegions {
		t.Fatalf("layout wrong:\n%s", out)
	}

	// An input that asks for nothing adds nothing.
	d2 := mustParse(t, raw)
	patch, err := d2.Plan(derpInput(d2.Model))
	if err != nil || patch.Ops != 0 {
		t.Fatalf("empty derpMap on a policy without one: %d ops, %v", patch.Ops, err)
	}
}

func TestDerpMapOmitAndRemoval(t *testing.T) {
	d := mustParse(t, derpFixture)

	// Turning OmitDefaultRegions on adds the key; off again removes it.
	on := derpInput(d.Model)
	on.DerpMap.OmitDefaultRegions = true
	out, nd := roundTrip(t, derpFixture, on)
	if !strings.Contains(out, `"OmitDefaultRegions": true`) || !strings.Contains(out, "// the rack in Frankfurt") {
		t.Fatalf("omit on:\n%s", out)
	}
	off := derpInput(nd.Model)
	off.DerpMap.OmitDefaultRegions = false
	out2, _ := roundTrip(t, out, off)
	if strings.Contains(out2, "OmitDefaultRegions") {
		t.Fatalf("omit off left the key:\n%s", out2)
	}

	// Emptying the section removes it, and nothing else.
	none := &Input{DerpMap: &DerpMapInput{Regions: map[string]json.RawMessage{}}}
	out3, nd3 := roundTrip(t, derpFixture, none)
	if strings.Contains(out3, "derpMap") || nd3.Model.HasDerpMap || !strings.Contains(out3, "// everyone to everything") {
		t.Fatalf("emptied derpMap:\n%s", out3)
	}
}

func TestDerpMapOtherSpellingsAndMembers(t *testing.T) {
	// Headscale reads the keys without regard to case, and accepts
	// HomeParams (which it ignores). Both are kept as written.
	raw := `{
  "derpmap": {
    "omitdefaultregions": false,
    "HomeParams": {"RegionScore": {"900": 0.5}},
    "regions": {
      "900": {"regionid": 900, "nodes": [{"name": "a", "regionid": 900, "hostname": "d.example.com"}]},
    },
  },
}
`
	d := mustParse(t, raw)
	if !d.Model.HasDerpMap || len(d.Model.DerpMap.Regions) != 1 || d.KeyName("derpMap") != "derpmap" {
		t.Fatalf("parse: %+v, key %q", d.Model.DerpMap, d.KeyName("derpMap"))
	}
	in := derpInput(d.Model)
	in.DerpMap.OmitDefaultRegions = true
	in.DerpMap.Regions["901"] = region(t, 901, "ams", "derp-ams.example.com")
	out, _ := roundTrip(t, raw, in)
	if strings.Contains(out, `"derpMap"`) || strings.Contains(out, `"Regions"`) || strings.Contains(out, `"OmitDefaultRegions"`) {
		t.Errorf("a second spelling of a key was added:\n%s", out)
	}
	if !strings.Contains(out, `"omitdefaultregions": true`) || !strings.Contains(out, `"HomeParams": {"RegionScore": {"900": 0.5}}`) ||
		!strings.Contains(out, `"regionid": 900, "nodes": [{"name": "a"`) {
		t.Errorf("existing members changed:\n%s", out)
	}

	// With another member left in it, an emptied derpMap stays, without regions.
	none := &Input{DerpMap: &DerpMapInput{Regions: map[string]json.RawMessage{}}}
	out2, nd2 := roundTrip(t, raw, none)
	if !strings.Contains(out2, "HomeParams") || len(nd2.Model.DerpMap.Regions) != 0 {
		t.Errorf("emptied derpMap with HomeParams:\n%s", out2)
	}

	// "Regions": null takes regions like an absent key.
	raw3 := `{"derpMap": {"Regions": null}}`
	d3 := mustParse(t, raw3)
	in3 := derpInput(d3.Model)
	in3.DerpMap.Regions["900"] = region(t, 900, "fra", "derp-fra.example.com")
	_, nd3 := roundTrip(t, raw3, in3)
	if len(nd3.Model.DerpMap.Regions) != 1 {
		t.Errorf("regions after replacing null: %+v", nd3.Model.DerpMap)
	}
}

func TestDerpMapUnsupportedAndValidation(t *testing.T) {
	for name, raw := range map[string]string{
		"not an object":    `{"derpMap": []}`,
		"regions a list":   `{"derpMap": {"Regions": []}}`,
		"region a string":  `{"derpMap": {"Regions": {"900": "x"}}}`,
		"region id a word": `{"derpMap": {"Regions": {"fra": null}}}`,
		"omit not a bool":  `{"derpMap": {"OmitDefaultRegions": "yes"}}`,
		"regions twice":    `{"derpMap": {"Regions": {}, "regions": {}}}`,
		"leading zero":     `{"derpMap": {"Regions": {"0900": null}}}`,
	} {
		var ue *UnsupportedError
		if _, err := ParseDocument(raw); !errors.As(err, &ue) {
			t.Errorf("%s: want UnsupportedError, got %v", name, err)
		}
	}
	// "derpMap": null is an absent section.
	if d := mustParse(t, `{"derpMap": null}`); d.Model.HasDerpMap {
		t.Error("derpMap: null read as a section")
	}

	for name, regions := range map[string]map[string]json.RawMessage{
		"id a word":       {"fra": json.RawMessage("null")},
		"id zero":         {"0": json.RawMessage("null")},
		"region a list":   {"900": json.RawMessage("[]")},
		"region a number": {"900": json.RawMessage("7")},
	} {
		var ve *ValidationError
		err := Validate(&Input{DerpMap: &DerpMapInput{Regions: regions}})
		if !errors.As(err, &ve) || !strings.HasPrefix(ve.Path, "derpMap.regions.") {
			t.Errorf("%s: want a ValidationError under derpMap.regions, got %v", name, err)
		}
	}
	if err := Validate(&Input{DerpMap: &DerpMapInput{Regions: map[string]json.RawMessage{"1": json.RawMessage("null"), "900": region(t, 900, "fra", "d.example.com")}}}); err != nil {
		t.Errorf("a valid derpMap: %v", err)
	}
}
