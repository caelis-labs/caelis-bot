package elicitation

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestTitledFieldsKeepOriginalTypedValues(t *testing.T) {
	schema, questions := Parse(json.RawMessage(`{"type":"object","properties":{
		"color":{"type":"string","oneOf":[{"const":"r","title":"Red"}]},
		"count":{"type":"integer","minimum":1,"maximum":3},
		"flag":{"type":"boolean"},
		"tags":{"type":"array","items":{"anyOf":[{"const":"a","title":"Alpha"},{"const":"b","title":"Beta"}]},"minItems":1,"maxItems":2},
		"version":{"type":"string","enum":["v1"],"enumNames":["First"]}
	},"required":["color","count","flag","tags","version"]}`), "")
	if schema == nil || len(questions) != 5 || questions[0].Options[0].ID != "r" || questions[0].Options[0].Label != "Red" || !questions[3].Multiple || questions[3].Options[1].Label != "Beta" || questions[4].Options[0].ID != "v1" {
		t.Fatal(questions)
	}
	a := map[string][]string{"color": {"r"}, "count": {"2"}, "flag": {"false"}, "tags": {"b", "a"}, "version": {"v1"}}
	got, err := schema.Answers(a)
	if err != nil || got["flag"] != false || got["count"] != json.Number("2") || got["color"] != "r" || !slices.Equal(got["tags"].([]string), []string{"b", "a"}) {
		t.Fatal(got, err)
	}
	for key, invalid := range map[string][]string{"color": {"Red"}, "count": {"4"}, "flag": {"yes"}, "tags": {"a", "a"}, "version": {"v1", "extra"}, "extra": {"x"}} {
		old := a[key]
		a[key] = invalid
		if _, err := schema.Answers(a); err == nil {
			t.Fatal("admitted invalid value", key)
		}
		a[key] = old
	}
}

func TestFormBoundaries(t *testing.T) {
	for _, raw := range []string{
		`{"type":"string","writeOnly":true,"writeOnly":false}`,
		`{"type":"string","WriteOnly":false}`,
		`{"type":"string","extension":"unknown"}`,
		`{"type":"string","oneOf":[{"const":"v","title":"Value","extra":true}]}`,
		`{"type":"string","enum":["v"],"oneOf":[{"const":"a","title":"A"}]}`,
		`{"type":"string","enum":["v"],"enumNames":["A","B"]}`,
		`{"type":"string","pattern":"["}`,
		`{"type":"array","items":{"type":"string","enum":["a","a"]}}`,
		`{"type":"boolean","enum":["true"]}`,
	} {
		if s, q := Parse(json.RawMessage(`{"type":"object","properties":{"valid":{"type":"boolean"},"x":`+raw+`}}`), ""); s != nil || len(q) > 0 {
			t.Fatal("partial schema admitted", raw)
		}
	}
	omitted := json.RawMessage(`{"properties":{"code":{"type":"string","writeOnly":true,"pattern":"^[a-z]{2}$"}}}`)
	if form, _ := Parse(omitted, ""); form != nil {
		t.Fatal("missing MCP type")
	}
	form, q := Parse(omitted, "object")
	if form == nil || !q[0].Secret {
		t.Fatal("lost ACP default object or secret")
	}
	if _, err := form.Answers(map[string][]string{"code": {"abc"}}); err == nil {
		t.Fatal("ignored pattern")
	}
}
