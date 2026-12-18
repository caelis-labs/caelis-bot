// Package elicitation projects the shared, fully representable subset of
// ACP and MCP forms. Each adapter owns native routing, choices and receipts.
package elicitation

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/protocoljson"
)

type Schema struct {
	Type        string           `json:"type"`
	Schema      string           `json:"$schema"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Required    []string         `json:"required"`
	Properties  map[string]Field `json:"properties"`
}
type Field struct {
	Type        string          `json:"type"`
	Format      string          `json:"format"`
	WriteOnly   bool            `json:"writeOnly"`
	Items       *items          `json:"items"`
	MinItems    *int            `json:"minItems"`
	MaxItems    *int            `json:"maxItems"`
	Default     json.RawMessage `json:"default"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	EnumNames   []string        `json:"enumNames"`
	OneOf       []option        `json:"oneOf"`
	Pattern     *string         `json:"pattern"`
	Enum        []string        `json:"enum"`
	MinLength   *int            `json:"minLength"`
	MaxLength   *int            `json:"maxLength"`
	Minimum     *float64        `json:"minimum"`
	Maximum     *float64        `json:"maximum"`
}
type option struct {
	Const string `json:"const"`
	Title string `json:"title"`
}
type items struct {
	AnyOf []option `json:"anyOf"`
	Type  string   `json:"type"`
	Enum  []string `json:"enum"`
}

func (schema *Schema) Answers(answers map[string][]string) (map[string]any, error) {
	content := map[string]any{}
	for key, values := range answers {
		if f, ok := schema.Properties[key]; !ok || f.Type != "array" && len(values) > 1 {
			return nil, errors.New("表单字段无效")
		}
	}
	for key, f := range schema.Properties {
		a := answers[key]
		if len(a) > 0 && a[0] == "" && f.Type != "string" {
			return nil, errors.New("表单字段无效")
		}
		if len(a) == 0 || a[0] == "" {
			if slices.Contains(schema.Required, key) {
				return nil, errors.New("请填写必填项")
			}
			continue
		}
		v := a[0]
		if f.Type == "array" {
			if f.Items == nil || f.Items.Type != "string" || len(f.Items.Enum) == 0 || f.MinItems != nil && len(a) < *f.MinItems || f.MaxItems != nil && len(a) > *f.MaxItems {
				return nil, errors.New("多选数量不符合要求")
			}
			seen := map[string]bool{}
			for _, choice := range a {
				if !slices.Contains(f.Items.Enum, choice) || seen[choice] {
					return nil, errors.New("多选选项无效或重复")
				}
				seen[choice] = true
			}
			content[key] = a
			continue
		}
		if len(f.Enum) > 0 && !slices.Contains(f.Enum, v) {
			return nil, errors.New("选项无效")
		}
		switch f.Type {
		case "string":
			if f.Pattern != nil {
				if match, err := regexp.MatchString(*f.Pattern, v); err != nil || !match {
					return nil, errors.New("文本格式不符合要求")
				}
			}
			if (f.MinLength != nil && len([]rune(v)) < *f.MinLength) || (f.MaxLength != nil && len([]rune(v)) > *f.MaxLength) {
				return nil, errors.New("文本长度不符合要求")
			}
			content[key] = v
		case "boolean":
			if v != "true" && v != "false" {
				return nil, errors.New("请选择是或否")
			}
			content[key] = v == "true"
		case "number", "integer":
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || !json.Valid([]byte(v)) || math.IsNaN(n) || math.IsInf(n, 0) || (f.Type == "integer" && (n != math.Trunc(n) || math.Abs(n) > 1<<53-1)) || (f.Minimum != nil && n < *f.Minimum) || (f.Maximum != nil && n > *f.Maximum) {
				return nil, errors.New("数字不符合要求")
			}
			content[key] = json.Number(v)
		}
	}
	return content, nil
}

// Parse fails as a unit. Dropping one unknown field could turn a required
// decision or secret into an ordinary, apparently complete submission.
func Parse(raw json.RawMessage, defaultType string) (*Schema, []api.Question) {
	fields := protocoljson.Object(raw, "type", "$schema", "title", "description", "required", "properties")
	var schema Schema
	if fields["type"] == nil {
		schema.Type = defaultType
	}
	if fields == nil || json.Unmarshal(raw, &schema) != nil || schema.Type != "object" || schema.Properties == nil {
		return nil, nil
	}
	keys := slices.Sorted(maps.Keys(schema.Properties))
	properties := protocoljson.Object(fields["properties"], keys...)
	if properties == nil {
		return nil, nil
	}
	for _, id := range schema.Required {
		if properties[id] == nil {
			return nil, nil
		}
	}
	var questions []api.Question
	for _, key := range keys {
		f := schema.Properties[key]
		q, ok := f.question(key, properties[key])
		if !ok {
			return nil, nil
		}
		q.Required = slices.Contains(schema.Required, key)
		questions = append(questions, q)
		schema.Properties[key] = f
	}
	return &schema, questions
}

func (s *Schema) DescriptionWithMessage(message string) string {
	return strings.Join(slices.DeleteFunc([]string{message, s.Title, s.Description}, func(text string) bool { return text == "" }), "\n")
}

// Normalize titled enums to the original values used for validation and
// submission. Titles only affect display.
func (f *Field) question(key string, raw json.RawMessage) (api.Question, bool) {
	q := api.Question{ID: key, Title: f.Title, Type: f.Type, Secret: f.WriteOnly || f.Format == "password"}
	if q.Title == "" {
		q.Title = key
	}
	if f.Description != "" {
		q.Title += " — " + f.Description
	}
	if strings.TrimSpace(key) == "" || q.Secret && f.Type != "string" {
		return q, false
	}
	keys := []string{"type", "title", "description", "default", "writeOnly"}
	var limits []string
	switch f.Type {
	case "boolean":
	case "integer", "number":
		limits = []string{"minimum", "maximum"}
	case "array":
		keys = append(keys, "items")
		limits = []string{"minItems", "maxItems"}
		q.Multiple = true
	case "string":
		if f.Format != "" && f.Format != "password" {
			return q, false
		}
		keys = append(keys, "enum", "enumNames", "oneOf", "format")
		limits = []string{"minLength", "maxLength", "pattern"}
		if f.Pattern != nil {
			if _, err := regexp.Compile(*f.Pattern); err != nil {
				return q, false
			}
		}
	default:
		return q, false
	}
	fields := protocoljson.Object(raw, append(keys, limits...)...)
	if fields == nil || string(fields["writeOnly"]) == "null" {
		return q, false
	}
	constraints := map[string]json.RawMessage{}
	for _, name := range limits {
		if value := fields[name]; value != nil && string(value) != "null" {
			constraints[name] = value
		}
	}
	if len(constraints) > 0 {
		b, _ := json.Marshal(constraints)
		q.Constraints = string(b)
	}
	values, labels, titled, original := f.Enum, f.EnumNames, f.OneOf, fields["oneOf"]
	if f.Type == "array" {
		items := protocoljson.Object(fields["items"], "type", "enum", "anyOf")
		if f.Items == nil || items == nil || f.Items.Type != "" && f.Items.Type != "string" {
			return q, false
		}
		values, titled, original = f.Items.Enum, f.Items.AnyOf, items["anyOf"]
		if values != nil && f.Items.Type != "string" || len(values)+len(titled) == 0 {
			return q, false
		}
	}
	if original != nil {
		var options []json.RawMessage
		if values != nil || labels != nil || len(titled) == 0 || json.Unmarshal(original, &options) != nil || len(options) != len(titled) {
			return q, false
		}
		for i, v := range titled {
			if protocoljson.Object(options[i], "const", "title") == nil {
				return q, false
			}
			values = append(values, v.Const)
			labels = append(labels, v.Title)
		}
	}
	if labels != nil && len(labels) != len(values) || fields["enum"] != nil && len(values) == 0 || q.Secret && len(values) > 0 {
		return q, false
	}
	seen := map[string]bool{}
	for i, id := range values {
		label := id
		if labels != nil {
			label = labels[i]
		}
		if id == "" || seen[id] || strings.TrimSpace(label) == "" {
			return q, false
		}
		seen[id] = true
		q.Options = append(q.Options, api.Choice{ID: id, Label: label})
	}
	if len(values) > 0 {
		q.Type = "select"
		if q.Multiple {
			f.Items.Type, f.Items.Enum = "string", values
		} else {
			f.Enum = values
		}
	}
	return q, true
}
