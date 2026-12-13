package jsonschema_test

import (
	"encoding/json"
	"testing"

	"github.com/sashabaranov/go-openai/jsonschema"
)

type ColorInfo struct {
	Name string `json:"name"`
	Hex  string `json:"hex"`
}

type PaletteWithDescription struct {
	Primary ColorInfo `json:"primary" description:"The primary color"`
}

type PaletteWithSharedRef struct {
	Primary   ColorInfo `json:"primary" description:"The primary color"`
	Secondary ColorInfo `json:"secondary"`
}

type PaletteWithNullable struct {
	Primary ColorInfo `json:"primary" nullable:"true"`
}

type TreeNode struct {
	Name  string    `json:"name"`
	Child *TreeNode `json:"child" description:"child node"`
}

func schemaAsMap(t *testing.T, v any) map[string]any {
	t.Helper()
	schema, err := jsonschema.GenerateSchemaForType(v)
	if err != nil {
		t.Fatalf("Failed to generate schema: %v", err)
	}
	schemaBytes, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("Failed to marshal schema: %v", err)
	}
	var result map[string]any
	if unmarshalErr := json.Unmarshal(schemaBytes, &result); unmarshalErr != nil {
		t.Fatalf("Failed to unmarshal schema JSON: %v", unmarshalErr)
	}
	return result
}

func property(t *testing.T, schema map[string]any, name string) map[string]any {
	t.Helper()
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema has no properties: %v", schema)
	}
	result, ok := properties[name].(map[string]any)
	if !ok {
		t.Fatalf("schema has no property %q: %v", name, properties)
	}
	return result
}

func TestGenerateSchema_RefShouldNotAppearAlongsideDescription(t *testing.T) {
	schema := schemaAsMap(t, PaletteWithDescription{})
	primary := property(t, schema, "primary")

	if _, hasRef := primary["$ref"]; hasRef {
		t.Fatalf("Property 'primary' must not retain $ref alongside description; got: %v", schema)
	}
	if primary["description"] != "The primary color" {
		t.Errorf("Expected 'primary.description' = %q, got %v", "The primary color", primary["description"])
	}
	if primary["type"] != "object" {
		t.Errorf("Expected resolved 'primary' property to have type 'object', got %v", primary["type"])
	}
	if _, hasPrimaryProps := primary["properties"].(map[string]any); !hasPrimaryProps {
		t.Errorf("Expected resolved 'primary' property to contain 'properties' from ColorInfo")
	}
}

func TestGenerateSchema_SharedDefinitionStaysForFieldsWithoutSiblings(t *testing.T) {
	schema := schemaAsMap(t, PaletteWithSharedRef{})

	if ref, hasRef := property(t, schema, "primary")["$ref"]; hasRef {
		t.Fatalf("Property 'primary' must not retain $ref; got %v", ref)
	}
	if ref := property(t, schema, "secondary")["$ref"]; ref != "#/$defs/ColorInfo" {
		t.Errorf("Expected secondary to keep the shared $ref, got %v", ref)
	}
	defs, ok := schema["$defs"].(map[string]any)
	if !ok {
		t.Fatalf("Expected $defs to keep the shared definition; got %v", schema["$defs"])
	}
	if _, hasColorInfo := defs["ColorInfo"]; !hasColorInfo {
		t.Errorf("Expected $defs/ColorInfo for the secondary reference; got %v", defs)
	}
}

func TestGenerateSchema_RefShouldNotAppearAlongsideNullable(t *testing.T) {
	schema := schemaAsMap(t, PaletteWithNullable{})
	primary := property(t, schema, "primary")

	if _, hasRef := primary["$ref"]; hasRef {
		t.Fatalf("Property 'primary' must not retain $ref alongside nullable; got: %v", schema)
	}
	if primary["nullable"] != true {
		t.Errorf("Expected 'primary.nullable' = true, got %v", primary["nullable"])
	}
	if primary["type"] != "object" {
		t.Errorf("Expected resolved 'primary' property to have type 'object', got %v", primary["type"])
	}
}

func TestGenerateSchema_RecursiveFieldKeepsRefWithDescription(t *testing.T) {
	schema := schemaAsMap(t, TreeNode{})
	child := property(t, schema, "child")

	if ref := child["$ref"]; ref != "#/$defs/TreeNode" {
		t.Fatalf("Recursive child must keep its $ref while its definition is still being built; got %v", child)
	}
	if child["description"] != "child node" {
		t.Errorf("Expected recursive child description to be preserved, got %v", child["description"])
	}
	defs, ok := schema["$defs"].(map[string]any)
	if !ok {
		t.Fatalf("Expected $defs to keep the recursive definition; got %v", schema["$defs"])
	}
	node, ok := defs["TreeNode"].(map[string]any)
	if !ok {
		t.Fatalf("Expected $defs/TreeNode, got %v", defs)
	}
	properties, ok := node["properties"].(map[string]any)
	if !ok {
		t.Fatalf("Expected $defs/TreeNode/properties, got %v", node)
	}
	defChild, ok := properties["child"].(map[string]any)
	if !ok {
		t.Fatalf("Expected $defs/TreeNode/properties/child, got %v", properties)
	}
	if ref := defChild["$ref"]; ref != "#/$defs/TreeNode" {
		t.Errorf("Expected the definition's recursive child to keep its $ref, got %v", defChild)
	}
}
